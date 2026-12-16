package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestTapnowNativeTimeoutScope(t *testing.T) {
	for _, tc := range []struct {
		action, path, body string
		want               time.Duration
	}{
		{"request", "/responses", `{"model":"gpt-6.3-astra","metadata":{"acu_tapnow":"review_v1"}}`, 335 * time.Second},
		{"request", "/chat/completions", `{"model":"acu-auto"}`, 335 * time.Second},
		{"request", "/responses", `{"model":"acu-auto"}`, 335 * time.Second},
		{"request", "/responses", `{"metadata":{"acu_tapnow":"feedback_v1"}}`, 300 * time.Second},
		{"request", "/responses", `{"stream":true}`, 300 * time.Second},
		{"request", "/private-acu/creative-assist", `{"mode":"review"}`, 300 * time.Second},
		{"request", "/private-acu/tapnow-capabilities", "", 300 * time.Second},
		{"request", "/video-frames", "", 300 * time.Second},
		{"restore", "/responses", `{"model":"acu-auto"}`, 30 * time.Second},
	} {
		msg := tapnowNativeMessage{Action: tc.action, Call: &tapnowCall{Path: tc.path, Body: json.RawMessage(tc.body)}}
		if got := msg.loopbackTimeout(); got != tc.want {
			t.Errorf("%s %s %s timeout = %v, want %v", tc.action, tc.path, tc.body, got, tc.want)
		}
	}
}

func TestTapnowReviewNestedTimeouts(t *testing.T) {
	host, msg := managedRequest(t)
	wallClock := os.Getenv("ACU_TAPNOW_REVIEW_TIMEOUT_SMOKE") == "1"
	if wallClock {
		t.Log("using real 325s and 335s deadline boundaries")
	}
	completeDelay := 15 * time.Millisecond
	if wallClock {
		completeDelay = 320 * time.Second
	}

	providerClosed := make(chan struct{})
	providerStarted := make(chan struct{})
	var calls sync.Map
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Consume the request so net/http can observe a disconnect while we wait.
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			t.Error(err)
			return
		}
		id := r.Header.Get("X-Client-Request-Id")
		if _, repeated := calls.LoadOrStore(id, true); repeated || r.Method != http.MethodPost || r.URL.Path != "/v1/responses" {
			t.Errorf("unexpected provider request %s %s (%s, replay=%t)", r.Method, r.URL.Path, id, repeated)
		}
		switch id {
		case "disconnect":
			close(providerStarted)
			select {
			case <-r.Context().Done():
				close(providerClosed)
			case <-time.After(10 * time.Second):
				t.Error("provider connection remained open after client disconnected")
			}
		case "cloud-deadline":
			io.WriteString(w, `{"ok":`)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "complete":
			io.WriteString(w, `{"ok":`)
			w.(http.Flusher).Flush()
			timer := time.NewTimer(completeDelay)
			defer timer.Stop()
			select {
			case <-timer.C:
				io.WriteString(w, "true}")
			case <-r.Context().Done():
				t.Error("provider canceled before it could finish")
			}
		default:
			io.WriteString(w, `{"ok":true}`)
		}
	}))
	defer provider.Close()
	providerURL, err := url.Parse(provider.URL)
	if err != nil {
		t.Fatal(err)
	}
	providerTransport := &http.Transport{Proxy: nil}
	defer providerTransport.CloseIdleConnections()
	host.cloudTransport = accountTransport(func(r *http.Request) (*http.Response, error) {
		want := 325 * time.Second
		if r.Header.Get("X-Client-Request-Id") == "feedback" {
			want = 300 * time.Second
		}
		deadline, ok := r.Context().Deadline()
		if left := time.Until(deadline); !ok || left > want || left < want-5*time.Second {
			t.Errorf("forward deadline in %v, want %v", left, want)
		}
		req := r.Clone(r.Context())
		req.URL.Scheme, req.URL.Host, req.Host = providerURL.Scheme, providerURL.Host, providerURL.Host
		return providerTransport.RoundTrip(req)
	})

	loopback := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		var incoming tapnowNativeMessage
		if json.Unmarshal(body, &incoming) != nil || incoming.Call == nil {
			t.Error("invalid test loopback request")
			return
		}
		id := incoming.Call.RequestID
		if !strings.HasPrefix(id, "loopback-") {
			r.Body = io.NopCloser(bytes.NewReader(body))
			host.ServeHTTP(w, r)
			return
		}
		delay := 15 * time.Millisecond
		if wallClock {
			delay = 330 * time.Second
		}
		if strings.Contains(id, "body") {
			io.WriteString(w, `{"ok":`)
			w.(http.Flusher).Flush()
		}
		if strings.HasSuffix(id, "expired") {
			<-r.Context().Done()
			return
		}
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
			if strings.Contains(id, "body") {
				io.WriteString(w, "true}")
			} else {
				io.WriteString(w, `{"ok":true}`)
			}
		case <-r.Context().Done():
			t.Errorf("%s was canceled before the fixture returned", id)
		}
	}))
	host.host = loopback.Listener.Addr().String()
	loopback.Start()
	defer loopback.Close()
	root, err := (&tapnowState{}).directory()
	if err != nil {
		t.Fatal(err)
	}
	if err = writeTapnowPrivateJSON(filepath.Join(root, "native-session.json"), tapnowNativeSession{loopback.URL, host.tapnow.nativeToken, time.Now().Add(10 * time.Minute)}); err != nil {
		t.Fatal(err)
	}

	reply := func(id, purpose string) tapnowNativeReply {
		t.Helper()
		message := msg
		message.Call = &tapnowCall{Path: "/responses", RequestID: id, Body: json.RawMessage(`{"model":"gpt-6.3-astra","metadata":{"acu_tapnow":"` + purpose + `"}}`)}
		message.Origin = ""
		var in, out bytes.Buffer
		if err := writeNativeFrame(&in, message); err != nil {
			t.Error(err)
			return tapnowNativeReply{}
		}
		if err := runTapnowNative(msg.Origin, &in, &out); err != nil {
			t.Error(err)
			return tapnowNativeReply{}
		}
		frame, err := readBoundedFrame(&out, tapnowReplyLimit)
		var result tapnowNativeReply
		if err != nil || json.Unmarshal(frame, &result) != nil {
			t.Errorf("%s did not return a native reply", id)
		}
		return result
	}

	// Run the long boundary checks concurrently against separate requests.
	var pending sync.WaitGroup
	for _, id := range []string{"complete", "feedback", "loopback-headers", "loopback-body", "cloud-deadline", "loopback-headers-expired", "loopback-body-expired"} {
		expired := strings.HasSuffix(id, "expired") || id == "cloud-deadline"
		if !wallClock && expired {
			continue
		}
		pending.Go(func() {
			purpose := "review_v1"
			if id == "feedback" {
				purpose = "feedback_v1"
			}
			start := time.Now()
			result := reply(id, purpose)
			elapsed := time.Since(start)
			t.Logf("%s completed after %v", id, elapsed.Round(time.Millisecond))
			if result.OK == expired || (expired && result.Error == "") {
				t.Errorf("%s returned %+v, deadline expected = %t", id, result, expired)
			}
			if !expired && !strings.HasPrefix(id, "loopback-") && (result.Result == nil || result.Result.Body != `{"ok":true}`) {
				t.Errorf("%s lost the provider response: %+v", id, result.Result)
			}
			if expired {
				want := 335 * time.Second
				if id == "cloud-deadline" {
					want = 325 * time.Second
				}
				if elapsed < want || elapsed > want+5*time.Second {
					t.Errorf("%s stopped after %v, want %v", id, elapsed, want)
				}
			}
		})
	}
	defer pending.Wait()

	disconnect := msg
	disconnect.Call = &tapnowCall{Path: "/responses", RequestID: "disconnect", Body: json.RawMessage(`{"model":"gpt-6.3-astra","metadata":{"acu_tapnow":"review_v1"}}`)}
	body, err := json.Marshal(disconnect)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, loopback.URL+"/runtime/tapnow/native", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-ACU-Tapnow-Token", host.tapnow.nativeToken)
	client := loopback.Client()
	loopbackClosed := make(chan error, 1)
	go func() {
		res, err := client.Do(req)
		if res != nil {
			res.Body.Close()
		}
		loopbackClosed <- err
	}()
	select {
	case <-providerStarted:
	case <-ctx.Done():
		t.Fatal("disconnect test never reached provider")
	}
	cancel()
	select {
	case <-providerClosed:
	case <-time.After(5 * time.Second):
		t.Fatal("closing loopback did not cancel the provider request")
	}
	if err = <-loopbackClosed; err == nil {
		t.Fatal("canceled loopback unexpectedly returned a response")
	}
}

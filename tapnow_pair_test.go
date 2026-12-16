package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func pairedHost(t *testing.T) (*server, tapnowNativeMessage) {
	return pairedHostModels(t, `[{"id":"acu-auto","on":true}]`)
}

func pairedHostModels(t *testing.T, models string) (*server, tapnowNativeMessage) {
	t.Helper()
	host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/providers":
			io.WriteString(w, `{"providers":[{"id":"acu-runtime","responses":"https://acu.best/v1","key":{"set":true},"models":`+models+`}]}`)
		case "/api/provider/key":
			io.WriteString(w, `{"key":"fixture-active-key"}`)
		case "/api/provider/models":
			io.WriteString(w, `{}`)
		default:
			t.Error("unexpected kernel call", r.URL.Path)
		}
	}))
	host.desktop = true
	host.tapnow.root = t.TempDir()
	host.tapnow.nativeToken = secret()
	host.account.view = accountView{LoggedIn: true, Site: "https://acu.best", Selected: 7, Keys: []accountKey{{ID: 7, Available: true}}}
	host.account.userID, host.account.bearer, host.account.expires = 1, "test", time.Now().Add(time.Hour).Unix()
	host.cloudTransport = accountTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/token/7/key":
			return cloudFixture(`{"data":{"key":"fixture-active-key"}}`), nil
		case "/v1/responses":
			if r.URL.Host != "acu.best" || r.Header.Get("Authorization") != "Bearer fixture-active-key" || r.Header.Get("X-ACU-Tapnow-Token") != "" {
				t.Error("bad upstream credentials")
			}
			return cloudFixture(`{"ok":true}`), nil
		default:
			t.Error("unexpected cloud request", r.URL.Path)
			return cloudFixture(`{}`), nil
		}
	})
	return host, tapnowNativeMessage{Action: "pair", Origin: "chrome-extension://" + tapnowCompanionID + "/", Version: "0.1.36"}
}

func TestTapnowManagedModelAndTeam(t *testing.T) {
	for _, tc := range []struct{ models, want string }{
		{`[{"id":"gpt-6.1-sol","on":true},{"id":"gpt-6.3-astra","on":true}]`, "gpt-6.3-astra"},
		{`[{"id":"gpt-6.3-astra","on":false},{"id":"gpt-6.1-sol","on":true},{"id":"acu-auto","on":true}]`, "gpt-6.1-sol"},
		{`[{"id":"other","on":true}]`, "other"},
	} {
		host, msg := pairedHostModels(t, tc.models)
		reply := managedReply(t, host, msg, true)
		if reply.Settings.Model != tc.want {
			t.Fatalf("got %s, want %s", reply.Settings.Model, tc.want)
		}
	}
	host, msg := pairedHostModels(t, `[{"id":"gpt-6.1-sol","on":true}]`)
	msg.Grant = managedReply(t, host, msg, true).Grant
	msg.Action = "commit"
	managedReply(t, host, msg, true)
	host.tapnow.grants = nil
	msg.Action = "restore"
	if got := managedReply(t, host, msg, true); got.Grant != msg.Grant || got.Settings.Model != "gpt-6.1-sol" {
		t.Fatal("lost Sol binding")
	}
	transport, calls := host.cloudTransport, 0
	host.cloudTransport = accountTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/v1/responses" {
			calls++
		}
		return transport.RoundTrip(r)
	})
	msg.Action = "request"
	msg.Call = &tapnowCall{Path: "/responses", Body: json.RawMessage(`{"model":"gpt-6.3-astra"}`)}
	managedReply(t, host, msg, false)
	for i, purpose := range []string{"review_v1", "feedback_v1"} {
		msg.Call.Body = json.RawMessage(`{"model":"gpt-6.3-astra","metadata":{"acu_tapnow":"` + purpose + `"}}`)
		managedReply(t, host, msg, true)
		if calls != i+1 {
			t.Fatalf("%s: %d calls", purpose, calls)
		}
		t.Logf("Sol binding, GYZ Astra %s forwarded once", purpose)
	}
}

func TestTapnowManagedRevokedDuringRestart(t *testing.T) {
	host, msg, version := committedCompanion(t)
	*version = "0.1.39"
	configureCompanion(t, host)
	msg.Version = *version
	if e := host.tapnowSnapshot(context.Background()).Editions[0]; e.Connection != "reload" || !e.ReloadRequired {
		t.Fatal(e)
	}
	bad := msg
	bad.Grant = secret()
	managedReply(t, host, bad, false)
	bad.Grant = ""
	managedReply(t, host, bad, false)
	bad = msg
	bad.Action = "request"
	bad.Call = &tapnowCall{Path: "/responses", Body: json.RawMessage(`{"model":"acu-auto"}`)}
	managedReply(t, host, bad, false)
	host.account.userID++
	managedReply(t, host, msg, false)
	if host.tapnowSnapshot(context.Background()).Editions[0].Connection != "unknown" {
		t.Fatal("old profile visible")
	}
	host.account.userID--
	transport := host.cloudTransport
	host.cloudTransport = accountTransport(func(*http.Request) (*http.Response, error) { return cloudFixture(`{"data":{"key":"changed"}}`), nil })
	managedReply(t, host, msg, false)
	host.cloudTransport = accountTransport(func(r *http.Request) (*http.Response, error) {
		w := tapnowRequest(host, "POST", "/runtime/tapnow/cancel", `{"edition":"companion"}`, host.token)
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		return transport.RoundTrip(r)
	})
	managedReply(t, host, msg, false)
	host.cloudTransport = transport
	managedReply(t, host, msg, false)
	if _, err := os.Stat(host.tapnow.pairPath()); !os.IsNotExist(err) {
		t.Fatal("restore recreated revoked receipt")
	}
	configureCompanion(t, host)
	managedReply(t, host, msg, false)
}

func committedCompanion(t *testing.T) (*server, tapnowNativeMessage, *string) {
	t.Helper()
	return committedCompanionVersion(t, "0.1.38")
}

func committedCompanionVersion(t *testing.T, version string) (*server, tapnowNativeMessage, *string) {
	t.Helper()
	fixtureTapnowIDs(t)
	host, msg := pairedHost(t)
	host.videoToolPath = func(context.Context) (string, error) { return "fixture", nil }
	host.tapnow.register = func() error { return nil }
	host.tapnow.openStore = func(context.Context, string) error { return nil }
	configureCatalogFixture(t, host, "companion", &version, new([]string))
	msg.Version, msg.Origin = version, "chrome-extension://"+tapnowCompanionID+"/"
	configureCompanion(t, host)
	msg.Action = "restore"
	msg.Grant = managedReply(t, host, msg, true).Grant
	msg.Action = "commit"
	managedReply(t, host, msg, true)
	msg.Action = "restore"
	return host, msg, &version
}

func TestTapnowManagedLegacyDetectionUpgrade(t *testing.T) {
	host, msg, version := committedCompanionVersion(t, "0.1.37")
	*version = "0.1.38"
	configureCompanion(t, host)
	msg.Version = *version
	empty := msg
	empty.Grant = ""
	managedReply(t, host, empty, false)
	msg.Action = "request"
	msg.Call = &tapnowCall{Path: "/responses", Body: json.RawMessage(`{"model":"acu-auto"}`)}
	bad := msg
	bad.Grant = secret()
	managedReply(t, host, bad, false)
	transport, calls := host.cloudTransport, 0
	host.cloudTransport = accountTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/v1/responses" {
			calls++
		}
		return transport.RoundTrip(r)
	})
	managedReply(t, host, msg, true)
	if calls != 1 {
		t.Fatalf("review forwarded %d times", calls)
	}
	managedReply(t, host, empty, false)
	*version = "0.1.39"
	configureCompanion(t, host)
	msg.Action, msg.Version, msg.Call = "restore", *version, nil
	if got := managedReply(t, host, msg, true); !got.Confirmed || got.Grant != msg.Grant || got.Settings.Model != "acu-auto" {
		t.Fatal("receipt or settings changed")
	}
	host.account.userID++
	configureCompanion(t, host)
	managedReply(t, host, msg, false)
	msg.Grant = ""
	managedReply(t, host, msg, false)
	if calls != 1 {
		t.Fatal("rejected profile reached upstream")
	}
	msg.Action = "pair"
	managedReply(t, host, msg, true)
}

func configureCompanion(t *testing.T, host *server) {
	t.Helper()
	w := tapnowRequest(host, "POST", "/runtime/tapnow/configure", `{"edition":"companion","provider":"acu-runtime","model":"acu-auto"}`, host.token)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestTapnowManagedReopen(t *testing.T) {
	for _, mode := range []string{"reopen", "restart", "configure", "upgrade", "restart-upgrade"} {
		t.Run(mode, func(t *testing.T) {
			host, msg, version := committedCompanion(t)
			if strings.HasPrefix(mode, "restart") {
				host.tapnow.grants = nil
			}
			if strings.HasSuffix(mode, "upgrade") {
				*version = "0.1.39"
				configureCompanion(t, host)
				managedReply(t, host, msg, false)
				msg.Version = *version
			} else if mode == "configure" {
				configureCompanion(t, host)
			}
			got := managedReply(t, host, msg, true)
			if !got.Confirmed || got.Grant != msg.Grant || got.Settings == nil || got.Settings.Model != "acu-auto" {
				t.Fatalf("confirmed=%v same grant=%v", got.Confirmed, got.Grant == msg.Grant)
			}
			host.tapnow.grants = nil
			if !managedReply(t, host, msg, true).Confirmed {
				t.Fatal("receipt did not survive restart")
			}
		})
	}
}

func TestTapnowManagedConcurrentRestart(t *testing.T) {
	host, msg, _ := committedCompanion(t)
	host.tapnow.grants = nil
	transport := host.cloudTransport
	entered, resume := make(chan struct{}, 2), make(chan struct{})
	host.cloudTransport = accountTransport(func(r *http.Request) (*http.Response, error) {
		entered <- struct{}{}
		<-resume
		return transport.RoundTrip(r)
	})
	codes := make(chan int, 2)
	for range 2 {
		go func() { codes <- nativeAPIRequest(host, msg, host.tapnow.nativeToken, "", "").Code }()
	}
	defer func() { host.cloudTransport = transport }()
	for range 2 {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			close(resume)
			t.Fatal("restore did not validate owner")
		}
	}
	close(resume)
	if a, b := <-codes, <-codes; a != 200 || b != 200 {
		t.Fatalf("concurrent restore returned %d and %d", a, b)
	}
}

func managedReply(t *testing.T, host *server, msg tapnowNativeMessage, ok bool) tapnowNativeReply {
	t.Helper()
	w := nativeAPIRequest(host, msg, host.tapnow.nativeToken, "", "")
	var reply tapnowNativeReply
	if json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.OK != ok || (w.Code == 200) != ok || reply.Config != nil || strings.Contains(w.Body.String(), "fixture-active-key") {
		t.Fatalf("unexpected %s response, status %d", msg.Action, w.Code)
	}
	return reply
}

func TestTapnowManagedProfileRestartAndSwitch(t *testing.T) {
	host, msg := pairedHost(t)
	msg.Action = "restore"
	managedReply(t, host, msg, false)
	msg.Action = "pair"
	msg.Grant = managedReply(t, host, msg, true).Grant
	msg.Action = "reject"
	managedReply(t, host, msg, true)
	if host.tapnow.snapshot().Editions[0].Connection != "error" {
		t.Fatal("negative receipt ignored")
	}
	msg.Action = "commit"
	managedReply(t, host, msg, false)
	msg.Action = "pair"
	msg.Grant = ""
	reply := managedReply(t, host, msg, true)
	if reply.Settings == nil || reply.Settings.Model != "acu-auto" || !digestPattern.MatchString(reply.Grant) || host.tapnow.snapshot().Editions[0].Connection != "saving" {
		t.Fatal("missing configuration or premature success")
	}
	msg.Action = "commit"
	msg.Grant = secret()
	managedReply(t, host, msg, false)
	msg.Grant = reply.Grant
	managedReply(t, host, msg, true)
	managedReply(t, host, msg, true)
	data, err := os.ReadFile(host.tapnow.pairPath())
	if err != nil || strings.Contains(string(data), reply.Grant) || strings.Contains(string(data), "fixture-active-key") {
		t.Fatal("unsafe receipt storage")
	}
	host.tapnow.grants = nil
	msg.Action = "restore"
	if !managedReply(t, host, msg, true).Confirmed {
		t.Fatal("restart not recovered")
	}
	msg.Action = "request"
	msg.Call = &tapnowCall{Path: "/responses", Body: json.RawMessage(`{"model":"acu-auto"}`)}
	if managedReply(t, host, msg, true).Result.Status != 200 {
		t.Fatal("review failed")
	}
	host.account.userID = 2
	managedReply(t, host, msg, false)
	msg.Action = "restore"
	msg.Call = nil
	managedReply(t, host, msg, false)
	host.account.userID = 1
	other := msg
	other.Grant = ""
	managedReply(t, host, other, false)
	other.Action = "pair"
	other.Grant = managedReply(t, host, other, true).Grant
	other.Action = "commit"
	managedReply(t, host, other, true)
	managedReply(t, host, msg, false)
	host.forgetAccount()
	if _, err := os.Stat(host.tapnow.pairPath()); !os.IsNotExist(err) {
		t.Fatal("logout retained binding")
	}
	managedReply(t, host, other, false)
}

func TestTapnowManagedRejectsWrongAccountOriginsAndCalls(t *testing.T) {
	host, msg := pairedHost(t)
	for _, origin := range []string{"https://acu.best", "chrome-extension://" + tapnowBackupID + "/"} {
		bad := msg
		bad.Origin = origin
		managedReply(t, host, bad, false)
	}
	for _, token := range []string{"", host.token} {
		if nativeAPIRequest(host, msg, token, "", "").Code != 403 {
			t.Fatal("wrong token accepted")
		}
	}
	if nativeAPIRequest(host, msg, host.tapnow.nativeToken, "http://"+host.host, "").Code != 403 {
		t.Fatal("web request accepted")
	}
	active := host.cloudTransport
	host.cloudTransport = accountTransport(func(*http.Request) (*http.Response, error) { return cloudFixture(`{"data":{"key":"other-user"}}`), nil })
	managedReply(t, host, msg, false)
	host.cloudTransport = active
	msg.Grant = managedReply(t, host, msg, true).Grant
	msg.Action = "commit"
	host.account.userID = 2
	managedReply(t, host, msg, false)
	host.account.userID = 1
	managedReply(t, host, msg, true)
	msg.Action = "request"
	for _, path := range []string{"/responses", "/chat/completions", "/api/token/7/key", "https://acu.best/v1/responses", "/video-frames", "/private-acu/creative-assist"} {
		msg.Call = &tapnowCall{Path: path, Body: json.RawMessage(`{"model":"unselected"}`)}
		managedReply(t, host, msg, false)
	}
	msg.Version = "0.1.35"
	msg.Action = "restore"
	msg.Call = nil
	managedReply(t, host, msg, false)
}

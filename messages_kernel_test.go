package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Models the ACU Messages wire and WorkBuddy's local Chat wire, not its UI.
func TestMessagesToolStreamThroughRuntimeKernel(t *testing.T) {
	binary := os.Getenv("ACU_MESSAGES_KERNEL")
	if binary == "" {
		t.Skip("set ACU_MESSAGES_KERNEL to a verified Magpie CLI binary")
	}
	binary, err := filepath.Abs(binary)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "WORKBUDDY_CONFIG_DIR"} {
		t.Setenv(k, t.TempDir())
	}
	t.Setenv("MAGPIE_NO_ACCOUNTS", "1")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MAGPIE_ADDR", listener.Addr().String())
	listener.Close()
	const model = "claude-fable-5-2"
	const gap = 155 * time.Second
	var calls atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == "/v1/models" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"object":"list","data":[{"object":"model","id":%q}]}`, model)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil || r.URL.Path != "/v1/messages" || r.Method != "POST" || len(body) < 870000 {
			t.Errorf("unexpected supplier request: %s %s, %d bytes, err=%v", r.Method, r.URL.Path, len(body), err)
			w.WriteHeader(400)
			return
		}
		calls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		event := func(name, fields string) {
			fmt.Fprintf(w, "event: %s\ndata: {\"type\":%q%s}\n\n", name, name, fields)
			w.(http.Flusher).Flush()
		}
		event("message_start", `,"message":{"id":"msg_test","type":"message","role":"assistant","model":"claude-fable-5-2","content":[],"stop_reason":null,"usage":{"input_tokens":4,"output_tokens":1}}`)
		event("content_block_start", `,"index":0,"content_block":{"type":"tool_use","id":"toolu_fixture","name":"fixture_tool","input":{}}`)
		event("content_block_delta", `,"index":0,"delta":{"type":"input_json_delta","partial_json":"{\"v\":"}`)
		if bytes.Contains(body, []byte("CUT_FIXTURE")) {
			panic(http.ErrAbortHandler) // close after a delivered fragment, without a terminal
		}
		pings := time.NewTicker(10 * time.Second)
		defer pings.Stop()
		end := time.NewTimer(gap)
		defer end.Stop()
	wait:
		for {
			select {
			case <-r.Context().Done():
				return
			case <-pings.C:
				event("ping", "")
			case <-end.C:
				break wait
			}
		}
		event("content_block_delta", `,"index":0,"delta":{"type":"input_json_delta","partial_json":"42}"}`)
		event("content_block_stop", `,"index":0`)
		event("message_delta", `,"delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":2}`)
		event("message_stop", "")
	}))
	defer up.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	k, err := newKernel("")
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("ACU_MESSAGES_LAUNCH") == "direct" {
		admin, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := admin.Addr().String()
		admin.Close()
		key := secret()
		t.Setenv("ACU_KERNEL_KEY", key)
		t.Setenv("MAGPIE_WEB_KEY", key)
		k, err = newKernel("http://" + addr)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(binary, "web", "--addr", addr, "--no-open", "--gateway")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
		ready, stop := context.WithTimeout(ctx, 30*time.Second)
		defer stop()
		for k.authenticate(ready) != nil {
			if ready.Err() != nil {
				t.Fatal("standalone kernel did not start")
			}
			time.Sleep(100 * time.Millisecond)
		}
	} else {
		k.exe, k.enforceVersion = binary, true
		defer k.shutdown()
		if err := k.start(ctx); err != nil {
			t.Fatal(err)
		}
	}
	p := acuConnectionFields(networkRoute{Base: up.URL, Proxy: "direct"}, "not-a-real-key")
	chat := os.Getenv("ACU_MESSAGES_WIRE") == "chat"
	if chat {
		// Force the observed upstream protocol without mocking the translator.
		delete(p, "chat")
		delete(p, "responses")
	}
	p["models"], p["new"] = []string{model}, true
	if err := k.exchange(ctx, "POST", "/api/provider/save", p, nil); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"CUT_FIXTURE", "HEALTHY_FIXTURE"} {
		t.Run(mode, func(t *testing.T) {
			before := calls.Load()
			payload := map[string]any{
				"model": "acu-runtime/" + model, "max_tokens": 64, "stream": true,
				"messages": []map[string]string{{"role": "user", "content": strings.Repeat("x", 878303)}, {"role": "assistant", "content": "OK"}, {"role": "user", "content": mode}},
				"tools":    []any{map[string]any{"name": "fixture_tool", "input_schema": map[string]any{"type": "object", "properties": map[string]any{"v": map[string]string{"type": "integer"}}}}},
			}
			path := "/v1/messages"
			if chat {
				path = "/v1/chat/completions"
				payload["tools"] = []any{map[string]any{"type": "function", "function": map[string]any{
					"name": "fixture_tool", "parameters": map[string]any{"type": "object", "properties": map[string]any{"v": map[string]string{"type": "integer"}}},
				}}}
			}
			body, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			req, err := http.NewRequestWithContext(ctx, "POST", gatewayBase()+path, bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("User-Agent", "WorkBuddy/5.11.3")
			req.Header.Set("anthropic-version", "2023-06-01")
			if chat {
				req.Header.Set("Authorization", "Bearer magpie-workbuddy")
			}
			client := &http.Client{Transport: &http.Transport{Proxy: nil}}
			defer client.CloseIdleConnections()
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			var args strings.Builder
			var pings, starts, stops, failures int
			var first, last time.Time
			previous, maxGap := time.Now(), time.Duration(0)
			s := bufio.NewScanner(resp.Body)
			for s.Scan() {
				now := time.Now()
				maxGap = max(maxGap, now.Sub(previous))
				previous = now
				if strings.HasPrefix(s.Text(), ":") {
					pings++
				}
				raw, ok := strings.CutPrefix(s.Text(), "data: ")
				if !ok || raw == "[DONE]" {
					continue
				}
				var e struct {
					Type    string
					Error   json.RawMessage
					Choices []struct {
						Finish string `json:"finish_reason"`
						Delta  struct {
							Calls []struct {
								ID       string
								Function struct{ Arguments string }
							} `json:"tool_calls"`
						}
					}
					Delta struct {
						JSON string `json:"partial_json"`
					}
				}
				if err := json.Unmarshal([]byte(raw), &e); err != nil {
					t.Fatal(err)
				}
				if chat {
					if len(e.Error) != 0 && string(e.Error) != "null" {
						failures++
					}
					for _, ch := range e.Choices {
						if ch.Finish == "tool_calls" {
							stops++
						}
						for _, call := range ch.Delta.Calls {
							if call.ID != "" {
								starts++
							}
							if call.Function.Arguments != "" {
								if first.IsZero() {
									first = time.Now()
								}
								last = time.Now()
								args.WriteString(call.Function.Arguments)
							}
						}
					}
					continue
				}
				switch e.Type {
				case "ping":
					pings++
				case "content_block_start":
					starts++
				case "content_block_delta":
					if first.IsZero() {
						first = time.Now()
					}
					last = time.Now()
					args.WriteString(e.Delta.JSON)
				case "message_stop":
					stops++
				case "error":
					failures++
				}
			}
			if err := s.Err(); err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != 200 || calls.Load()-before != 1 || (starts != 1 && !(chat && mode == "CUT_FIXTURE" && starts == 0)) {
				t.Fatalf("HTTP %d; upstream calls=%d starts=%d", resp.StatusCode, calls.Load()-before, starts)
			}
			if mode == "CUT_FIXTURE" {
				if (!chat && args.String() != `{"v":`) || failures != 1 || stops != 0 {
					t.Fatalf("truncation: args=%q failures=%d stops=%d", args.String(), failures, stops)
				}
			} else if args.String() != `{"v":42}` || stops != 1 || failures != 0 || (!chat && (pings < 14 || last.Sub(first) < gap-5*time.Second)) {
				t.Fatalf("long stream: args=%q stops=%d errors=%d pings=%d gap=%v", args.String(), stops, failures, pings, last.Sub(first))
			}
			t.Logf("supplier calls=1 pings/comments=%d max wire-line gap=%v tool delta gap=%v stops=%d errors=%d", pings, maxGap, last.Sub(first), stops, failures)
		})
	}
}

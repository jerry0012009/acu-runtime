package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNativeGPTProxyCandidates(t *testing.T) {
	root := t.TempDir()
	app := filepath.Join(root, "io.github.clash-verge-rev.clash-verge-rev")
	if err := os.Mkdir(app, 0700); err != nil {
		t.Fatal(err)
	}
	data := "verge_mixed_port: 18878\nverge_port: 18879\nverge_http_enabled: false\nenable_system_proxy: false\n"
	if err := os.WriteFile(filepath.Join(app, "verge.yaml"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if got := clashProxyAddresses(root); !reflect.DeepEqual(got, []string{"http://127.0.0.1:18878"}) {
		t.Fatalf("got %v", got)
	}
	for _, raw := range []string{"direct", "http://192.0.2.1:8899", "http://user:password@127.0.0.1:8899", "socks5://127.0.0.1:8899", "127.0.0.1:65536", "http://127.0.0.1:8899/?"} {
		if nativeGPTProxyURL(raw) != nil {
			t.Errorf("unexpected proxy %q", raw)
		}
	}
	if u := nativeGPTProxyURL("localhost:8899"); u == nil || u.String() != "http://127.0.0.1:8899" {
		t.Fatalf("unexpected loopback: %v", u)
	}
}

func TestNativeGPTProxyToggle(t *testing.T) {
	dir := t.TempDir()
	const account = "fixture@example.invalid"
	const address = "http://127.0.0.1:18878"
	path := filepath.Join(dir, "providers.json")
	writeFixture := func(b []byte) {
		t.Helper()
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeFixture([]byte(`{"providers":[{"id":"codex","models":["gpt-fixture"],"accountProxies":{"fixture@example.invalid":"direct","other@example.invalid":"direct"}}]}`))
	saves := 0
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/settings":
			json.NewEncoder(w).Encode(nativeGPTKernel{Version: kernelVersion, Dir: dir, Gateway: "http://127.0.0.1:3425", Proxy: address})
		case "/api/state":
			io.WriteString(w, `{"agents":[{"id":"codex","wired":true}]}`)
		case "/api/providers":
			io.WriteString(w, `{"providers":[{"id":"codex","account":{"agent":"codex","user":"fixture@example.invalid","logins":[{"user":"fixture@example.invalid","active":true}]}}]}`)
		case "/api/provider/save":
			saves++
			var p map[string]json.RawMessage
			if err := json.NewDecoder(r.Body).Decode(&p); err != nil || string(p["models"]) != `["gpt-fixture"]` || !strings.Contains(string(p["accountProxies"]), `"other@example.invalid":"direct"`) {
				t.Errorf("unexpected native save: %v %v", p, err)
			}
			b, _ := json.Marshal(map[string]any{"providers": []any{p}})
			writeFixture(b)
			io.WriteString(w, `{}`)
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	endpoint, _ := url.Parse(api.URL)
	allow := false
	host := &server{kernel: &kernelState{endpoint: endpoint, client: api.Client()}, desktop: true,
		nativeGPTProxyFile:  filepath.Join(dir, "settings", "native-gpt-proxy.json"),
		nativeGPTProxyProbe: func(_ context.Context, u *url.URL) bool { return allow && u.String() == address }}
	toggle := func(enabled string) nativeGPTProxyView {
		t.Helper()
		w := httptest.NewRecorder()
		host.nativeGPTProxySettings(w, httptest.NewRequest(http.MethodPost, "/runtime/native-gpt-proxy", strings.NewReader(`{"enabled":`+enabled+`}`)))
		var v nativeGPTProxyView
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil {
			t.Fatalf("toggle response: %d %s", w.Code, w.Body)
		}
		return v
	}
	if got := toggle("true"); got.Enabled || saves != 0 || !strings.Contains(got.Message, "未找到") {
		t.Fatalf("invalid proxy applied: %+v; saves=%d", got, saves)
	}
	allow = true
	if got := toggle("true"); !got.Enabled || saves != 1 {
		t.Fatalf("not enabled: %+v; saves=%d", got, saves)
	}
	if got := toggle("false"); got.Enabled || saves != 2 {
		t.Fatalf("not disabled: %+v; saves=%d", got, saves)
	}
	if _, proxies, _ := nativeGPTProviderRecord(dir); proxies[account] != "direct" {
		t.Fatalf("not restored: %v", proxies)
	}
	if got := toggle("true"); !got.Enabled || saves != 3 {
		t.Fatalf("not enabled again: %+v; saves=%d", got, saves)
	}
	writeFixture([]byte(`{"providers":[{"id":"codex","models":["gpt-fixture"],"accountProxies":{"fixture@example.invalid":"http://127.0.0.1:18879","other@example.invalid":"direct"}}]}`))
	if got := toggle("false"); got.Enabled || saves != 3 || !strings.Contains(got.Message, "保留") {
		t.Fatalf("manual choice overridden: %+v; saves=%d", got, saves)
	}
}

func TestNativeGPTProxyThroughOfficialKernel(t *testing.T) {
	exe := os.Getenv("ACU_MODEL_SYNC_KERNEL")
	if exe == "" {
		t.Skip("requires packaged official kernel")
	}
	root := t.TempDir()
	for _, name := range []string{"USERPROFILE", "HOME", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "HERMES_HOME", "WORKBUDDY_CONFIG_DIR"} {
		p := filepath.Join(root, name)
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv(name, p)
	}
	t.Setenv("MAGPIE_NO_ACCOUNTS", "")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MAGPIE_ADDR", listener.Addr().String())
	listener.Close()
	const account = "fixture@example.invalid"
	claims := base64.RawURLEncoding.EncodeToString([]byte(`{"email":"fixture@example.invalid","https://api.openai.com/auth":{"chatgpt_plan_type":"plus"}}`))
	fixture, _ := json.Marshal(map[string]any{"auth_mode": "chatgpt", "tokens": map[string]string{"id_token": "fixture." + claims + ".fixture", "access_token": "fixture", "account_id": "fixture"}})
	if err := os.WriteFile(filepath.Join(os.Getenv("CODEX_HOME"), "auth.json"), fixture, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Second)
	defer cancel()
	for _, key := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(key, "")
	}
	var tunnels atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != "chatgpt.com:443" || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected proxy exchange: %s %s", r.Method, r.Host)
		} else {
			tunnels.Add(1)
		}
		// Stop at CONNECT: this fixture must not call or bill a real model.
		http.Error(w, "fixture proxy", http.StatusBadGateway)
	}))
	defer proxy.Close()
	k, err := newKernel("")
	if err != nil {
		t.Fatal(err)
	}
	k.exe, err = filepath.Abs(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer k.shutdown()
	if err = k.start(ctx); err != nil {
		t.Fatal(err)
	}
	err = func() error {
		host := &server{kernel: k}
		s, err := host.nativeGPTKernel(ctx)
		if err != nil {
			return err
		}
		p, err := host.nativeGPTProvider(ctx)
		if err != nil || p.activeAccount() != account {
			t.Fatalf("fixture sign-in not recognized: %q, %v", p.activeAccount(), err)
		}
		if err := k.exchange(ctx, http.MethodPost, "/api/provider/save", map[string]any{"id": "codex", "models": []string{"gpt-6.1-sol"}, "proxy": "direct", "extraBody": map[string]any{"fixture": true}, "accountProxies": map[string]string{"other@example.invalid": "direct"}}, nil); err != nil {
			return err
		}
		before, _, err := nativeGPTProviderRecord(s.Dir)
		if err != nil {
			return err
		}
		change := nativeGPTProxyChange{Dir: s.Dir, Account: account, Applied: proxy.URL}
		for _, pair := range [][2]string{{"", change.Applied}, {change.Applied, ""}} {
			if changed, err := host.setNativeGPTProxy(ctx, change, pair[0], pair[1]); !changed || err != nil {
				t.Fatalf("native write: changed=%v err=%v", changed, err)
			}
			after, proxies, err := nativeGPTProviderRecord(s.Dir)
			if err != nil || proxies[account] != pair[1] || proxies["other@example.invalid"] != "direct" {
				t.Fatalf("proxy readback: %+v %v", proxies, err)
			}
			delete(before, "accountProxies")
			delete(after, "accountProxies")
			// Magpie v0.1.6465 stamps a provider's "edited" time on every user
			// save (internal/provider/edited.go, stampEdits). It is kernel
			// bookkeeping, not a Runtime change. Accept it only as a valid time
			// that did not move backwards; every other field must stay equal.
			// A kernel that does not stamp must leave it absent on both sides.
			beforeEdited, afterEdited := before["edited"], after["edited"]
			delete(before, "edited")
			delete(after, "edited")
			if len(afterEdited) == 0 {
				if len(beforeEdited) != 0 {
					t.Fatalf("native save dropped the edited stamp: %s", beforeEdited)
				}
			} else {
				stamped, parseErr := time.Parse(time.RFC3339Nano, strings.Trim(string(afterEdited), `"`))
				if parseErr != nil {
					t.Fatalf("native save wrote an invalid edited stamp %s: %v", afterEdited, parseErr)
				}
				if len(beforeEdited) != 0 {
					previous, parseErr := time.Parse(time.RFC3339Nano, strings.Trim(string(beforeEdited), `"`))
					if parseErr != nil || stamped.Before(previous) {
						t.Fatalf("native edited stamp moved backwards: %s -> %s (%v)", beforeEdited, afterEdited, parseErr)
					}
				}
			}
			if !reflect.DeepEqual(before, after) {
				for k, field := range before {
					if string(after[k]) != string(field) {
						t.Errorf("unrelated native field changed: %s: %s -> %s", k, field, after[k])
					}
				}
				t.Fatalf("native save changed unrelated fields: length %d -> %d", len(before), len(after))
			}
			if pair[1] == proxy.URL {
				count := tunnels.Load()
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.Gateway+"/backend-api/codex/responses", strings.NewReader(`{"model":"gpt-6.1-sol","input":"fixture","stream":false}`))
				if err != nil {
					return err
				}
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Authorization", "Bearer fixture")
				req.Header.Set("ChatGPT-Account-Id", "fixture")
				res, err := k.client.Do(req)
				if err != nil {
					return err
				}
				io.Copy(io.Discard, res.Body)
				res.Body.Close()
				if res.StatusCode != 502 || tunnels.Load() <= count {
					t.Fatalf("native model did not use the installed proxy: status=%d, tunnels=%d -> %d", res.StatusCode, count, tunnels.Load())
				}
			}
		}
		return nil
	}()
	if err != nil {
		t.Fatal(err)
	}
}

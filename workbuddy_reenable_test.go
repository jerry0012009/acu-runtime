package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const disabledBuddyFixture = `{"models":[
	{"id":"auto/gpt-6.2-astra","name":"GPT-6.2 Astra · routing group","vendor":"magpie","url":"http://127.0.0.1:3425/v1/chat/completions","disabled":true,"apiKey":"fixture-private","contextWindow":{"defaultLength":922000}},
	{"id":"acu-runtime/acu-auto","vendor":"magpie","url":"http://localhost:3425/v1/chat/completions","disabled":true},
	{"id":"elsewhere","vendor":"magpie","url":"http://127.0.0.1:3426/v1/chat/completions","disabled":true},
	{"id":"mine","vendor":"custom","url":"http://127.0.0.1:3425/v1/chat/completions","disabled":true}
],"availableModels":["mine","acu-runtime/acu-auto"],"extra":{"keep":true}}`

func TestClearWorkBuddyDisabled(t *testing.T) {
	gateway, _ := url.Parse("http://127.0.0.1:3425")
	type document struct {
		Models          []map[string]any
		AvailableModels []string
		Extra           map[string]bool
	}
	parse := func(data []byte) document {
		t.Helper()
		var b document
		if err := json.Unmarshal(data, &b); err != nil {
			t.Fatal(err)
		}
		return b
	}
	out, changed, err := clearWorkBuddyDisabled([]byte(disabledBuddyFixture), gateway)
	if err != nil || changed != 2 {
		t.Fatalf("count %d, error %v", changed, err)
	}
	want := parse([]byte(disabledBuddyFixture))
	delete(want.Models[0], "disabled")
	delete(want.Models[1], "disabled")
	a, _ := json.Marshal(parse(out))
	b, _ := json.Marshal(want)
	if string(a) != string(b) {
		t.Fatal("changed fields outside the two local disable markers")
	}
	if next, count, err := clearWorkBuddyDisabled(out, gateway); err != nil || count != 0 || next != nil {
		t.Fatalf("second click not a no-op: %d %v", count, err)
	}
	for _, value := range []string{`null`, `{}`, `{"models":null}`, `[`} {
		if _, _, err := clearWorkBuddyDisabled([]byte(value), gateway); err == nil {
			t.Fatalf("accepted invalid catalog %s", value)
		}
	}
}

func TestWorkBuddyReenableThroughOfficialKernel(t *testing.T) {
	exe := os.Getenv("ACU_MODEL_SYNC_KERNEL")
	if exe == "" {
		t.Skip("requires packaged official kernel")
	}
	root := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "CODEX_HOME", "HERMES_HOME", "CLAUDE_CONFIG_DIR", "WORKBUDDY_CONFIG_DIR"} {
		dir := filepath.Join(root, key)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv(key, dir)
	}
	t.Setenv("MAGPIE_NO_ACCOUNTS", "1")
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	t.Setenv("MAGPIE_ADDR", addr)
	if runtime.GOOS == "darwin" {
		bundle := filepath.Join(os.Getenv("HOME"), "Applications", "WorkBuddy.app", "Contents")
		if err := os.MkdirAll(bundle, 0700); err != nil {
			t.Fatal(err)
		}
		plist := `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>com.tencent.workbuddy.mac</string></dict></plist>`
		if err := os.WriteFile(filepath.Join(bundle, "Info.plist"), []byte(plist), 0600); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(os.Getenv("WORKBUDDY_CONFIG_DIR"), "models.json")
	if err := os.WriteFile(path, []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	supplier := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]string{{"id": "fixture-model", "object": "model"}}})
	}))
	defer supplier.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Second)
	defer cancel()
	err = nativeCatalogManagement(ctx, exe, func(k *kernelState) error {
		provider := map[string]any{"id": "fixture", "name": "Fixture", "new": true, "key": "fixture-only", "chat": supplier.URL + "/v1", "models": []string{"fixture-model"}}
		if err := k.exchange(ctx, http.MethodPost, "/api/provider/save", provider, nil); err != nil {
			return err
		}
		if err := k.exchange(ctx, http.MethodPost, "/api/agents/rescan", map[string]any{}, nil); err != nil {
			return err
		}
		var connected map[string]json.RawMessage
		if err := k.exchange(ctx, http.MethodPost, "/api/agents/connect/workbuddy", map[string]any{}, &connected); err != nil {
			return err
		}
		if !setupAgentFrom(connected, "workbuddy").Wired {
			t.Fatal("Magpie did not establish the fixture's WorkBuddy connection")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	generated, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var models []map[string]any
	if err := json.Unmarshal(generated, &models); err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 || models[0]["vendor"] != "magpie" {
		t.Fatal("expected one model written by Magpie")
	}
	models[0]["disabled"] = true
	models = append(models, map[string]any{"id": "other", "vendor": "Custom", "url": "https://example.invalid/v1/chat/completions", "disabled": true})
	data, err := json.Marshal(models)
	if err != nil {
		t.Fatal(err)
	}
	if _, changed, err := clearWorkBuddyDisabled(data, &url.URL{Scheme: "http", Host: addr}); err != nil || changed != 1 {
		t.Fatalf("expected one disabled Magpie model on the fixture gateway: changed=%d err=%v", changed, err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	err = nativeCatalogManagement(ctx, exe, func(k *kernelState) error {
		host := &server{kernel: k, desktop: true}
		r := httptest.NewRecorder()
		host.reenableWorkBuddyModels(r, httptest.NewRequest(http.MethodPost, "/runtime/agents/workbuddy/reenable-models", nil))
		if r.Code != 200 || !strings.Contains(r.Body.String(), `"changed":1`) {
			t.Fatalf("official kernel repair: %d %s", r.Code, r.Body)
		}
		updated, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var result []map[string]any
		if err := json.Unmarshal(updated, &result); err != nil {
			return err
		}
		delete(models[0], "disabled")
		want, _ := json.Marshal(models)
		got, _ := json.Marshal(result)
		if string(got) != string(want) {
			t.Fatal("repair changed more than the owned disable flag")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestWorkBuddyReenableHTTP(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("WORKBUDDY_CONFIG_DIR", dir)
	path := filepath.Join(dir, "models.json")
	if err := os.WriteFile(path, []byte(disabledBuddyFixture), 0600); err != nil {
		t.Fatal(err)
	}
	host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/state":
			_ = json.NewEncoder(w).Encode(map[string]any{"agents": []setupAgent{{ID: "workbuddy", Path: path, Wired: true}}})
		case "/api/settings":
			_ = json.NewEncoder(w).Encode(map[string]string{"gateway": "http://127.0.0.1:3425"})
		default:
			t.Errorf("unexpected native call %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	host.desktop = true
	for _, testcase := range []struct {
		token string
		code  int
		count string
	}{{"wrong", 403, ""}, {host.token, 200, `"changed":2`}, {host.token, 200, `"changed":0`}} {
		req := httptest.NewRequest(http.MethodPost, "http://"+host.host+"/runtime/agents/workbuddy/reenable-models", nil)
		req.Header.Set("X-ACU-Token", testcase.token)
		res := httptest.NewRecorder()
		host.ServeHTTP(res, req)
		if res.Code != testcase.code || !strings.Contains(res.Body.String(), testcase.count) || strings.Contains(res.Body.String(), "fixture-private") {
			t.Fatalf("repair returned %d %s", res.Code, res.Body)
		}
	}
}

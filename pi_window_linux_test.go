package main

import (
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
)

// Optional real Electron smoke test. Only the cloud provider is simulated.
func TestPiDesktopWindow(t *testing.T) {
	root, exe := os.Getenv("ACU_PI_TEST_DESKTOP"), os.Getenv("ACU_PI_TEST_KERNEL")
	if root == "" || exe == "" {
		t.Skip("requires unpacked Linux PI-Desktop and Magpie CLI")
	}
	home := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(name, home)
	}
	t.Setenv("MAGPIE_NO_ACCOUNTS", "1")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MAGPIE_ADDR", listener.Addr().String())
	listener.Close()
	var reached atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			io.WriteString(w, `{"object":"list","data":[{"id":"acu-auto","object":"model"}]}`)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var input struct{ Model string }
		if json.Unmarshal(body, &input) != nil || r.URL.Path != "/v1/chat/completions" || input.Model != "acu-auto" || r.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Error("wrong PI-Desktop route or key")
		}
		if strings.Contains(string(body), "sample.pptx") {
			reached.Store(true)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"id":"turn","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":"REPLY_OK"},"finish_reason":null}]}`+"\n\n"+`data: {"id":"turn","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
	}))
	defer upstream.Close()
	kernel, err := newKernel("")
	if err != nil {
		t.Fatal(err)
	}
	kernel.exe = exe
	defer kernel.shutdown()
	if err := kernel.start(t.Context()); err != nil {
		t.Fatal(err)
	}
	provider := map[string]any{"id": "acu-runtime", "name": "ACU fixture", "new": true, "chat": upstream.URL + "/v1", "key": "fixture-key", "proxy": "direct", "models": []string{"acu-auto"}}
	if err := kernel.exchange(t.Context(), "POST", "/api/provider/save", provider, nil); err != nil {
		t.Fatal(err)
	}
	// The Runtime only accepts official ACU origins in /api/providers. Fixture
	// that response, while using the actual local Magpie gateway and its port.
	var settings struct{ Gateway string }
	if err := kernel.exchange(t.Context(), "GET", "/api/settings", nil, &settings); err != nil {
		t.Fatal(err)
	}
	host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/settings" {
			json.NewEncoder(w).Encode(settings)
			return
		}
		io.WriteString(w, setupProviders)
	}))
	config, err := host.piConfig(t.Context(), "acu-runtime")
	if err != nil {
		t.Fatal(err)
	}
	app := piApp{core: filepath.Join(root, "resources/bin/pi-desktop-host-core"), plugins: filepath.Join(root, "resources/plugins")}
	if err := withPiCore(t.Context(), app, filepath.Join(home, ".pi-desktop"), func(call piCall) error { return syncPiProvider(call, config) }); err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs("scripts/test-pi-window.cjs")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "node", script)
	cmd.Dir = home
	if output, err := cmd.CombinedOutput(); err != nil || !reached.Load() {
		t.Fatalf("PI-Desktop drop and reply failed: %v %s", err, output)
	}
}

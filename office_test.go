package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestOfficeBoundary(t *testing.T) {
	h, _ := testServer(t, http.NotFoundHandler())
	for _, c := range []struct {
		token, origin, body string
		code                int
	}{
		{"", "", "{}", 403}, {h.token, "http://outside.invalid", "{}", 403}, {h.token, "", `{"action":"exec"}`, 400}, {h.token, "", `{"action":"send","provider":"unavailable"}`, 400},
	} {
		req := httptest.NewRequest("POST", "http://"+h.host+"/runtime/office", strings.NewReader(c.body))
		req.Header.Set("Origin", c.origin)
		req.Header.Set("X-ACU-Token", c.token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != c.code {
			t.Fatal(w.Code, w.Body)
		}
	}
}

func TestOfficeNativeBridge(t *testing.T) {
	if os.Getenv("ACU_OFFICE_NATIVE_FIXTURE") != "1" {
		t.Skip("requires staged Paseo runtime")
	}
	bridge := officeBridge{}
	root := filepath.Join(t.TempDir(), "对话 profile")
	defer bridge.close()
	addresses := make(chan string, 2)
	for range 2 {
		go func() {
			result, err := bridge.call(t.Context(), root, "native-fixture", piConfig{}, 0)
			if err != nil {
				t.Error(err)
				addresses <- ""
				return
			}
			addresses <- result["url"].(string)
		}()
	}
	first, second := <-addresses, <-addresses
	if first == "" || first != second {
		t.Fatal("Concurrent Office launches did not share a single daemon")
	}
	if readOfficeConfig(t, root)["features"].(map[string]any)["dictation"].(map[string]any)["enabled"] != false {
		t.Fatal("Idle launch must not download dictation models by default")
	}
	response, err := http.Get(first + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("Paseo UI status: %d", response.StatusCode)
	}
	data, err := io.ReadAll(response.Body)
	if err != nil || !strings.Contains(string(data), "ACU 对话") || !strings.Contains(string(data), "__ACU_RUNTIME_NATIVE__") {
		t.Fatalf("Paseo UI compatibility layer missing: %v", err)
	}
	bridge.close()
	if _, err := bridge.call(t.Context(), root, "native-fixture", piConfig{}, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("A stale launch survived account switch: %v", err)
	}
}

func TestOfficePaseoConfigRefreshesPort(t *testing.T) {
	if os.Getenv("ACU_OFFICE_NATIVE_FIXTURE") != "1" {
		t.Skip("requires staged Paseo runtime")
	}
	bridge := officeBridge{}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"version":1,"app":{"baseUrl":"https://acu.example.invalid"},"daemon":{"listen":"127.0.0.1:1","relay":{"enabled":true},"mcp":{"enabled":true}},"features":{"webUi":{"enabled":false}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := bridge.start(t.Context(), root, "first"); err != nil {
		t.Fatal(err)
	}
	if got := officeEnvValue(bridge.cmd.Env, "HOME"); got != root {
		t.Fatalf("Paseo HOME is not isolated: %q", got)
	}
	if got := officeEnvValue(bridge.cmd.Env, "USERPROFILE"); got != root {
		t.Fatalf("Paseo USERPROFILE is not isolated: %q", got)
	}
	if got := officeEnvValue(bridge.cmd.Env, "CODEX_HOME"); got != filepath.Join(root, ".codex") {
		t.Fatalf("Codex HOME is not isolated: %q", got)
	}
	if got := officeEnvValue(bridge.cmd.Env, "CLAUDE_CONFIG_DIR"); got != filepath.Join(root, ".claude") {
		t.Fatalf("Claude config dir is not isolated: %q", got)
	}
	first := readOfficeConfig(t, root)
	bridge.stop()
	if err := bridge.start(t.Context(), root, "second"); err != nil {
		t.Fatal(err)
	}
	defer bridge.close()
	second := readOfficeConfig(t, root)
	if first["daemon"].(map[string]any)["listen"] == second["daemon"].(map[string]any)["listen"] {
		t.Fatal("second Paseo start reused the old daemon port")
	}
	if second["app"].(map[string]any)["baseUrl"] != "https://acu.example.invalid" {
		t.Fatal("second Paseo start discarded persisted state")
	}
	if second["daemon"].(map[string]any)["relay"].(map[string]any)["enabled"] != false || second["daemon"].(map[string]any)["mcp"].(map[string]any)["enabled"] != false {
		t.Fatal("Paseo compatibility flags were not refreshed")
	}
	if second["features"].(map[string]any)["webUi"].(map[string]any)["enabled"] != true {
		t.Fatal("Paseo Web UI was not enabled")
	}
}

func TestOfficeNativePlaywright(t *testing.T) {
	if os.Getenv("ACU_OFFICE_NATIVE_PLAYWRIGHT") != "1" {
		t.Skip("requires staged Paseo runtime and Playwright")
	}
	bridge := officeBridge{}
	root := t.TempDir()
	if err := bridge.start(t.Context(), root, "native-playwright"); err != nil {
		t.Fatal(err)
	}
	defer bridge.close()
	module := os.Getenv("PLAYWRIGHT_MODULE")
	if module == "" {
		t.Fatal("PLAYWRIGHT_MODULE is required")
	}
	runNativePlaywright := func() {
		command := exec.Command("node", "scripts/test-native-paseo.cjs")
		command.Env = append(os.Environ(), "PASEO_NATIVE_URL="+bridge.url, "PLAYWRIGHT_MODULE="+module, "PASEO_NATIVE_SCREENSHOT=/tmp/acu-paseo-native-verify.png")
		command.Stdout = os.Stdout
		command.Stderr = os.Stderr
		if err := command.Run(); err != nil {
			t.Fatal(err)
		}
	}
	runNativePlaywright()
	bridge.stop()
	if err := bridge.start(t.Context(), root, "native-playwright"); err != nil {
		t.Fatal(err)
	}
	runNativePlaywright()
}

func TestOfficeMissingExecutablePreservesStartupError(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ACU_OFFICE_DIR", dir)
	var bridge officeBridge
	if _, err := bridge.call(context.Background(), t.TempDir(), "fixture", piConfig{}, 0); !errors.Is(err, os.ErrNotExist) ||
		!strings.Contains(err.Error(), "启动 ACU 对话运行环境失败") || !strings.Contains(err.Error(), dir) {
		t.Fatalf("underlying launch error missing: %v", err)
	}
	if bridge.cmd != nil || bridge.listener != nil {
		t.Fatal("failed launch retained a process or listener")
	}
}

func TestOfficeStartupOutputRetainsCauseAndRedactsPassword(t *testing.T) {
	var output officeStartupOutput
	output.Write([]byte(strings.Repeat("a", 15<<10)))
	output.Write([]byte("Error: open EBADF\nfixture-password"))
	cause := errors.New("Paseo exited")
	err := output.failure(cause, "fixture-password")
	if !errors.Is(err, cause) || !strings.Contains(err.Error(), "Error: open EBADF") ||
		strings.Contains(err.Error(), "fixture-password") || len(err.Error()) > 13<<10 {
		t.Fatalf("unexpected diagnostic contents or size: %d bytes", len(err.Error()))
	}
}

func readOfficeConfig(t *testing.T, root string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func officeEnvValue(env []string, name string) string {
	prefix := name + "="
	result := ""
	for _, value := range env {
		if strings.HasPrefix(value, prefix) {
			result = strings.TrimPrefix(value, prefix)
		}
	}
	return result
}

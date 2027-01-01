package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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

func TestOfficeClaudePathFindsPackagedBinary(t *testing.T) {
	t.Setenv("PATH", "")
	dir := t.TempDir()
	architecture := runtime.GOARCH
	if architecture == "amd64" {
		architecture = "x64"
	}
	name := "claude"
	if runtime.GOOS == "windows" {
		name = "claude.exe"
	}
	platform := runtime.GOOS
	if platform == "windows" {
		platform = "win32"
	}
	path := filepath.Join(dir, "node_modules", "@anthropic-ai", "claude-agent-sdk-"+platform+"-"+architecture, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	if got := officeClaudePath(dir); got != path {
		t.Fatalf("packaged Claude binary = %q, want %q", got, path)
	}
}

func TestOfficeNativeBridge(t *testing.T) {
	if os.Getenv("ACU_OFFICE_NATIVE_FIXTURE") != "1" {
		t.Skip("requires staged Paseo runtime")
	}
	bridge := officeBridge{}
	root := filepath.Join(t.TempDir(), "对话 profile")
	t.Setenv("ACU_DEFAULT_WORKSPACE", t.TempDir())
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
	if bridge.frameToken == "" || strings.Contains(string(data), bridge.frameToken) || officeEnvValue(bridge.cmd.Env, "PASEO_PASSWORD") != "" {
		t.Fatal("local session credential in public HTML or daemon environment")
	}
	for _, tc := range []struct{ origin, protocols string }{
		{first, ""}, {first, "acu, invalid"}, {"https://outside.invalid", "acu, " + bridge.frameToken},
	} {
		req, _ := http.NewRequest("GET", first+"/ws", nil)
		req.Header.Set("Origin", tc.origin)
		req.Header.Set("Connection", "Upgrade")
		req.Header.Set("Upgrade", "websocket")
		req.Header.Set("Sec-WebSocket-Protocol", tc.protocols)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("untrusted local upgrade returned %d", resp.StatusCode)
		}
	}
	for _, base := range []string{first, "http://" + officeEnvValue(bridge.cmd.Env, "PASEO_LISTEN")} {
		resp, err := http.Get(base + "/api/status")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("unauthenticated status returned %d", resp.StatusCode)
		}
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
	t.Setenv("ACU_DEFAULT_WORKSPACE", t.TempDir())
	t.Setenv("PASEO_RELAY_ENABLED", "1")
	t.Setenv("PASEO_RELAY_ENDPOINT", "127.0.0.1:1")
	if err := os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"version":1,"app":{"baseUrl":"https://acu.example.invalid"},"daemon":{"listen":"127.0.0.1:1","relay":{"enabled":true,"requireProtectedSecurity":false},"mcp":{"enabled":true},"mcpServer":{"enabled":true}},"features":{"webUi":{"enabled":false}}}`), 0600); err != nil {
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
	firstToken := bridge.frameToken
	bridge.stop()
	if err := bridge.start(t.Context(), root, "second"); err != nil {
		t.Fatal(err)
	}
	defer bridge.close()
	second := readOfficeConfig(t, root)
	if firstToken == bridge.frameToken || first["daemon"].(map[string]any)["listen"] == second["daemon"].(map[string]any)["listen"] {
		t.Fatal("second Paseo start reused the old frame token or daemon port")
	}
	if second["app"].(map[string]any)["baseUrl"] != "https://acu.example.invalid" {
		t.Fatal("second Paseo start discarded persisted state")
	}
	for _, config := range []map[string]any{first, second} {
		daemon := config["daemon"].(map[string]any)
		relay := daemon["relay"].(map[string]any)
		if relay["enabled"] != false || relay["requireProtectedSecurity"] != true || daemon["mcp"].(map[string]any)["enabled"] != false || daemon["mcpServer"].(map[string]any)["enabled"] != false {
			t.Fatal("Paseo remote access defaults were not refreshed")
		}
	}
	if second["features"].(map[string]any)["webUi"].(map[string]any)["enabled"] != true {
		t.Fatal("Paseo Web UI was not enabled")
	}
}

func TestOfficeNativeAuthorizedAgentRoots(t *testing.T) {
	if os.Getenv("ACU_OFFICE_NATIVE_FIXTURE") != "1" {
		t.Skip("requires staged Paseo runtime")
	}
	profile := filepath.Join(t.TempDir(), "profile")
	root := filepath.Join(t.TempDir(), "authorized")
	if err := os.MkdirAll(profile, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "codex"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "claude"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := officeWriteAuthorization(profile, "codex", filepath.Join(root, "codex")); err != nil {
		t.Fatal(err)
	}
	if err := officeWriteAuthorization(profile, "claude", filepath.Join(root, "claude")); err != nil {
		t.Fatal(err)
	}
	bridge := officeBridge{}
	defer bridge.close()
	if err := bridge.start(t.Context(), profile, "authorized"); err != nil {
		t.Fatal(err)
	}
	if got := officeEnvValue(bridge.cmd.Env, "CODEX_HOME"); got != filepath.Join(root, "codex") {
		t.Fatalf("authorized Codex root: %q", got)
	}
	if got := officeEnvValue(bridge.cmd.Env, "CLAUDE_CONFIG_DIR"); got != filepath.Join(root, "claude") {
		t.Fatalf("authorized Claude root: %q", got)
	}
}

func TestOfficeNativeClaudeImportDiscovery(t *testing.T) {
	if os.Getenv("ACU_OFFICE_NATIVE_PLAYWRIGHT") != "1" {
		t.Skip("requires staged Paseo runtime and Playwright")
	}
	module := os.Getenv("PLAYWRIGHT_MODULE")
	if module == "" {
		t.Fatal("PLAYWRIGHT_MODULE is required")
	}
	project := filepath.Join(t.TempDir(), "中文 project")
	if err := os.MkdirAll(project, 0700); err != nil {
		t.Fatal(err)
	}
	configDir := filepath.Join(t.TempDir(), "claude-home")
	encoded := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return '-'
	}, project)
	claudeProject := filepath.Join(configDir, "projects", encoded)
	if err := os.MkdirAll(claudeProject, 0700); err != nil {
		t.Fatal(err)
	}
	const expected = "隔离 Claude 原生历史 fixture"
	const sessionID = "11111111-1111-4111-8111-111111111111"
	record := fmt.Sprintf(`{"type":"user","sessionId":%q,"cwd":%q,"message":{"role":"user","content":[{"type":"text","text":%q}]}}`, sessionID, project, expected)
	if err := os.WriteFile(filepath.Join(claudeProject, sessionID+".jsonl"), []byte(record+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(t.TempDir(), "profile")
	if err := officeWriteAuthorization(profile, "claude", configDir); err != nil {
		t.Fatal(err)
	}
	bridge := officeBridge{}
	defer bridge.close()
	if err := bridge.start(t.Context(), profile, "native-import"); err != nil {
		t.Fatal(err)
	}
	command := exec.Command("node", "scripts/test-native-paseo-import.cjs")
	command.Env = append(os.Environ(), "PASEO_NATIVE_URL="+bridge.url, "PASEO_NATIVE_FRAME_TOKEN="+bridge.frameToken, "PASEO_NATIVE_EXPECTED_SESSION="+expected, "PASEO_NATIVE_EXPECTED_TEST_ID=import-session-session-claude-"+sessionID, "PLAYWRIGHT_MODULE="+module)
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	if err := command.Run(); err != nil {
		t.Fatal(err)
	}
}

func TestOfficeNativeCodexImportContinuation(t *testing.T) {
	if os.Getenv("ACU_OFFICE_NATIVE_CODEX_CONTINUATION") != "1" {
		t.Skip("requires an isolated real Codex session, local Responses gateway and Playwright")
	}
	module := os.Getenv("PLAYWRIGHT_MODULE")
	if module == "" {
		t.Fatal("PLAYWRIGHT_MODULE is required")
	}
	external := os.Getenv("ACU_CODEX_IMPORT_HOME")
	sessionID := os.Getenv("ACU_CODEX_IMPORT_SESSION")
	project := os.Getenv("ACU_CODEX_IMPORT_CWD")
	firstMarker := os.Getenv("ACU_CODEX_IMPORT_FIRST_MARKER")
	secondMarker := os.Getenv("ACU_CODEX_IMPORT_SECOND_MARKER")
	gateway := os.Getenv("ACU_CODEX_IMPORT_GATEWAY")
	if external == "" || sessionID == "" || project == "" || firstMarker == "" || secondMarker == "" || gateway == "" {
		t.Fatal("Codex continuation fixture environment is incomplete")
	}
	profile := filepath.Join(t.TempDir(), "profile")
	if err := officeWriteAuthorization(profile, "codex", external); err != nil {
		t.Fatal(err)
	}
	bridge := officeBridge{gateway: gateway, models: []string{"fixture-model"}, codexPath: os.Getenv("ACU_CODEX_PATH")}
	if bridge.codexPath == "" {
		bridge.codexPath, _ = officeCodexPath(officeDir())
	}
	defer bridge.close()
	if err := bridge.start(t.Context(), profile, "native-codex-continuation"); err != nil {
		t.Fatal(err)
	}
	command := exec.Command("node", "scripts/test-native-codex-continuation.cjs")
	var output bytes.Buffer
	command.Env = append(os.Environ(),
		"PASEO_NATIVE_URL="+bridge.url,
		"PASEO_NATIVE_FRAME_TOKEN="+bridge.frameToken,
		"PASEO_NATIVE_CODEX_SESSION="+sessionID,
		"PASEO_NATIVE_FIRST_MARKER="+firstMarker,
		"PASEO_NATIVE_SECOND_MARKER="+secondMarker,
		"PASEO_NATIVE_SCREENSHOT="+filepath.Join(t.TempDir(), "codex-continuation.png"),
		"PLAYWRIGHT_MODULE="+module,
	)
	command.Stdout, command.Stderr = &output, os.Stderr
	if err := command.Run(); err != nil {
		if data, readErr := os.ReadFile(filepath.Join(profile, "daemon.log")); readErr == nil {
			t.Logf("Paseo daemon log:\n%s", data)
		}
		t.Fatal(err)
	}
	lines := strings.Split(output.String(), "\n")
	workspacePath := ""
	for _, line := range lines {
		if strings.HasPrefix(line, "FRAME_URL ") {
			workspacePath = line[len("FRAME_URL "):]
			if parsed, parseErr := url.Parse(workspacePath); parseErr == nil {
				workspacePath = parsed.Path
			}
		}
	}
	if workspacePath == "" {
		t.Fatalf("native continuation did not report workspace route: %s", output.String())
	}
	bridge.stop()
	if err := bridge.start(t.Context(), profile, "native-codex-continuation-restarted"); err != nil {
		t.Fatal(err)
	}
	reopen := exec.Command("node", "scripts/test-native-codex-reopen.cjs")
	reopen.Env = append(os.Environ(),
		"PASEO_NATIVE_URL="+bridge.url,
		"PASEO_NATIVE_FRAME_TOKEN="+bridge.frameToken,
		"PASEO_NATIVE_WORKSPACE_PATH="+workspacePath,
		"PASEO_NATIVE_FIRST_MARKER="+firstMarker,
		"PASEO_NATIVE_SECOND_MARKER="+secondMarker,
		"PLAYWRIGHT_MODULE="+module,
	)
	reopen.Stdout, reopen.Stderr = os.Stdout, os.Stderr
	if err := reopen.Run(); err != nil {
		t.Fatal(err)
	}
}

func TestOfficeNativeClaudeImportContinuation(t *testing.T) {
	if os.Getenv("ACU_OFFICE_NATIVE_CLAUDE_CONTINUATION") != "1" {
		t.Skip("requires an isolated real Claude session, local Messages gateway and Playwright")
	}
	module := os.Getenv("PLAYWRIGHT_MODULE")
	if module == "" {
		t.Fatal("PLAYWRIGHT_MODULE is required")
	}
	external := os.Getenv("ACU_CLAUDE_IMPORT_CONFIG")
	sessionID := os.Getenv("ACU_CLAUDE_IMPORT_SESSION")
	firstMarker := os.Getenv("ACU_CLAUDE_IMPORT_FIRST_MARKER")
	secondMarker := os.Getenv("ACU_CLAUDE_IMPORT_SECOND_MARKER")
	gateway := os.Getenv("ACU_CLAUDE_IMPORT_GATEWAY")
	requestLog := os.Getenv("ACU_CLAUDE_IMPORT_LOG")
	if external == "" || sessionID == "" || firstMarker == "" || secondMarker == "" || gateway == "" || requestLog == "" {
		t.Fatal("Claude continuation fixture environment is incomplete")
	}
	if _, err := os.Stat(requestLog); err != nil {
		t.Fatalf("Claude fixture request log is unavailable: %v", err)
	}
	profile := filepath.Join(t.TempDir(), "profile")
	if err := officeWriteAuthorization(profile, "claude", external); err != nil {
		t.Fatal(err)
	}
	bridge := officeBridge{gateway: gateway, models: []string{"claude-opus-5-5"}}
	defer bridge.close()
	if err := bridge.start(t.Context(), profile, "native-claude-continuation"); err != nil {
		t.Fatal(err)
	}
	screenshotDir := os.Getenv("ACU_CLAUDE_IMPORT_SCREENSHOT_DIR")
	if screenshotDir != "" {
		if err := os.MkdirAll(screenshotDir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	run := func(reopen bool) string {
		t.Helper()
		command := exec.Command("node", "scripts/test-native-claude-continuation.cjs")
		screenshotDirForRun := screenshotDir
		if screenshotDirForRun == "" {
			screenshotDirForRun = t.TempDir()
		}
		name := "claude-continuation.png"
		if reopen {
			name = "claude-continuation-restarted.png"
		}
		screenshot := filepath.Join(screenshotDirForRun, name)
		command.Env = append(os.Environ(),
			"PASEO_NATIVE_URL="+bridge.url,
			"PASEO_NATIVE_FRAME_TOKEN="+bridge.frameToken,
			"PASEO_NATIVE_CLAUDE_SESSION="+sessionID,
			"PASEO_NATIVE_FIRST_MARKER="+firstMarker,
			"PASEO_NATIVE_SECOND_MARKER="+secondMarker,
			"PASEO_NATIVE_RESPONSE_TEXT=ACU_LOCAL_TEST_OK "+secondMarker,
			"PASEO_NATIVE_SCREENSHOT="+screenshot,
			"PLAYWRIGHT_MODULE="+module,
		)
		if reopen {
			command.Env = append(command.Env, "PASEO_NATIVE_REOPEN=1")
		}
		var output bytes.Buffer
		command.Stdout, command.Stderr = &output, os.Stderr
		if err := command.Run(); err != nil {
			if data, readErr := os.ReadFile(filepath.Join(profile, "daemon.log")); readErr == nil {
				t.Logf("Paseo daemon log:\n%s", data)
			}
			t.Fatalf("Claude native continuation failed: %v\n%s", err, output.String())
		}
		return output.String()
	}
	firstOutput := run(false)
	if !strings.Contains(firstOutput, "PASS: Paseo imported Claude session") {
		t.Fatalf("Claude continuation output missing success marker: %s", firstOutput)
	}
	data, err := os.ReadFile(requestLog)
	if err != nil {
		t.Fatal(err)
	}
	var requestCount, markerCount int
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" {
			continue
		}
		var request struct {
			Path string          `json:"path"`
			Body json.RawMessage `json:"body"`
		}
		if json.Unmarshal([]byte(line), &request) != nil || !strings.HasSuffix(request.Path, "/messages") {
			continue
		}
		body := string(request.Body)
		if strings.Contains(body, firstMarker) && strings.Contains(body, secondMarker) {
			requestCount++
			markerCount += strings.Count(body, secondMarker)
		}
	}
	if requestCount != 1 || markerCount != 1 {
		t.Fatalf("Claude continuation expected exactly one Messages request and one Runtime marker, got requests=%d markers=%d; log=%s", requestCount, markerCount, string(data))
	}
	bridge.stop()
	if err := bridge.start(t.Context(), profile, "native-claude-continuation-restarted"); err != nil {
		t.Fatal(err)
	}
	reopenOutput := run(true)
	if !strings.Contains(reopenOutput, "PASS: restarted Paseo reopened Claude timeline") {
		t.Fatalf("Claude restart output missing success marker: %s", reopenOutput)
	}
}

func TestOfficeNativePlaywright(t *testing.T) {
	if os.Getenv("ACU_OFFICE_NATIVE_PLAYWRIGHT") != "1" {
		t.Skip("requires staged Paseo runtime and Playwright")
	}
	bridge := officeBridge{}
	root := t.TempDir()
	t.Setenv("ACU_DEFAULT_WORKSPACE", t.TempDir())
	t.Setenv("PASEO_RELAY_ENABLED", "0")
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
		command.Env = append(os.Environ(), "PASEO_NATIVE_URL="+bridge.url, "PASEO_NATIVE_FRAME_TOKEN="+bridge.frameToken, "PLAYWRIGHT_MODULE="+module)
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

func TestOfficeNativeLocalWorkspaceAccountLifecycle(t *testing.T) {
	if os.Getenv("ACU_OFFICE_NATIVE_LOCAL_WORKSPACE") != "1" {
		t.Skip("requires staged Paseo runtime, local Responses fixture and Playwright")
	}
	module := os.Getenv("PLAYWRIGHT_MODULE")
	if module == "" {
		t.Fatal("PLAYWRIGHT_MODULE is required")
	}
	fixture := exec.Command("node", "scripts/office-fixture.cjs")
	fixture.Stdout, fixture.Stderr = os.Stdout, os.Stderr
	if err := fixture.Start(); err != nil {
		t.Fatal(err)
	}
	defer fixture.Process.Kill()
	marker := "ACU_LOCAL_WORKSPACE_LIFECYCLE_7f3a"
	profile := filepath.Join(t.TempDir(), "profile")
	bridge := officeBridge{gateway: "http://127.0.0.1:17678/v1", models: []string{"fixture-model"}}
	defer bridge.close()
	screenshotDir := os.Getenv("ACU_NATIVE_LOCAL_WORKSPACE_SCREENSHOT_DIR")
	if screenshotDir == "" {
		screenshotDir = t.TempDir()
	} else if err := os.MkdirAll(screenshotDir, 0700); err != nil {
		t.Fatal(err)
	}
	run := func(mode, scope, workspaceID string) string {
		t.Helper()
		if err := bridge.start(t.Context(), profile, scope); err != nil {
			t.Fatal(err)
		}
		command := exec.Command("node", "scripts/test-native-local-workspace-lifecycle.cjs")
		command.Env = append(os.Environ(),
			"PASEO_NATIVE_URL="+bridge.url,
			"PASEO_NATIVE_FRAME_TOKEN="+bridge.frameToken,
			"PASEO_NATIVE_WORKSPACE_MARKER="+marker,
			"PASEO_NATIVE_WORKSPACE_MODE="+mode,
			"PASEO_NATIVE_WORKSPACE_ID="+workspaceID,
			"PASEO_NATIVE_WORKSPACE_SCREENSHOT="+filepath.Join(screenshotDir, mode+"-"+scope+".png"),
			"PLAYWRIGHT_MODULE="+module,
			"ACU_FIXTURE_RESPONSE_MARKER="+marker,
		)
		var output bytes.Buffer
		command.Stdout, command.Stderr = &output, os.Stderr
		if err := command.Run(); err != nil {
			t.Fatalf("local workspace %s lifecycle failed: %v\n%s", scope, err, output.String())
		}
		return output.String()
	}
	first := run("create", "account-a-key-1", "")
	firstURL := workspaceFrameURL(t, first)
	workspaceID := workspaceIDFromURL(t, firstURL)
	for _, scope := range []string{"account-a-key-2", "account-b-key-1", "logged-out"} {
		bridge.stop()
		output := run("reopen", scope, workspaceID)
		if got := workspaceFrameURL(t, output); got != firstURL {
			t.Fatalf("local workspace session changed across %s: %q != %q", scope, got, firstURL)
		}
	}
}

func workspaceFrameURL(t *testing.T, output string) string {
	t.Helper()
	for _, line := range strings.Split(output, "\n") {
		if !strings.HasPrefix(line, "WORKSPACE_FRAME_URL=") {
			continue
		}
		parsed, err := url.Parse(strings.TrimPrefix(line, "WORKSPACE_FRAME_URL="))
		if err != nil || parsed.Path == "" {
			t.Fatalf("invalid workspace frame URL: %q", line)
		}
		if parsed.RawQuery == "" {
			return parsed.Path
		}
		return parsed.Path + "?" + parsed.RawQuery
	}
	t.Fatalf("workspace frame URL missing from output: %s", output)
	return ""
}

func workspaceIDFromURL(t *testing.T, frameURL string) string {
	t.Helper()
	parts := strings.Split(strings.TrimSuffix(frameURL, "/"), "/")
	if len(parts) == 0 || !strings.HasPrefix(parts[len(parts)-1], "wks_") {
		t.Fatalf("workspace ID missing from URL: %q", frameURL)
	}
	return parts[len(parts)-1]
}

func TestOfficeNativeFolderPickerUI(t *testing.T) {
	if os.Getenv("ACU_OFFICE_NATIVE_FOLDER_PICKER") != "1" {
		t.Skip("requires staged Paseo runtime and Playwright")
	}
	module := os.Getenv("PLAYWRIGHT_MODULE")
	if module == "" {
		t.Fatal("PLAYWRIGHT_MODULE is required")
	}
	bridge := officeBridge{}
	defer bridge.close()
	profile := filepath.Join(t.TempDir(), "profile")
	if err := bridge.start(t.Context(), profile, "native-folder-picker"); err != nil {
		t.Fatal(err)
	}
	picked := filepath.Join(t.TempDir(), "多盘 中文 folder with spaces")
	screenshot := os.Getenv("ACU_NATIVE_FOLDER_SCREENSHOT")
	if screenshot == "" {
		screenshot = filepath.Join(t.TempDir(), "native-folder-picker.png")
	}
	existingScreenshot := os.Getenv("ACU_NATIVE_FOLDER_EXISTING_SCREENSHOT")
	command := exec.Command("node", "scripts/test-native-folder-picker.cjs")
	command.Env = append(os.Environ(),
		"PASEO_NATIVE_URL="+bridge.url,
		"PASEO_NATIVE_FRAME_TOKEN="+bridge.frameToken,
		"PASEO_NATIVE_PICKED_PATH="+picked,
		"PASEO_NATIVE_SCREENSHOT="+screenshot,
		"PASEO_NATIVE_EXISTING_SCREENSHOT="+existingScreenshot,
		"PLAYWRIGHT_MODULE="+module,
	)
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	if err := command.Run(); err != nil {
		t.Fatal(err)
	}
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

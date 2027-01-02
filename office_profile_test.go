package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestOfficeDefaultWorkspaceUsesDocumentsOrHomeFallback(t *testing.T) {
	for _, name := range []string{"Documents", "文档"} {
		home := t.TempDir()
		if err := os.Mkdir(filepath.Join(home, name), 0700); err != nil {
			t.Fatal(err)
		}
		if got := officeDefaultWorkspace(home); got != filepath.Join(home, name, "ACU对话") {
			t.Fatalf("%s workspace: %q", name, got)
		}
	}
	home := t.TempDir()
	if got := officeDefaultWorkspace(home); got != filepath.Join(home, "ACU") {
		t.Fatalf("fallback workspace: %q", got)
	}
}

func TestOfficeProfileInitializesCodexPiAndKeepsUserFiles(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(t.TempDir(), "office-v1", "profile")
	if err := os.WriteFile(filepath.Join(root, "placeholder"), []byte("x"), 0600); err == nil || !os.IsNotExist(err) {
		t.Fatal("profile should start absent")
	}
	workspace, err := prepareOfficeProfile(root, home, "http://127.0.0.1:4317/v1", []string{"acu-runtime/acu-auto", "acu-runtime/gpt-6.2-astra"})
	if err != nil {
		t.Fatal(err)
	}
	if workspace != filepath.Join(home, "ACU") {
		t.Fatalf("workspace: %q", workspace)
	}
	for _, path := range []string{
		filepath.Join(root, ".codex"), filepath.Join(root, ".codex", "config.toml"), filepath.Join(root, ".codex", "auth.json"),
		filepath.Join(root, ".pi", "models.json"), filepath.Join(root, ".pi", "settings.json"), workspace,
	} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("missing %s: %v", path, err)
		}
	}
	config, err := os.ReadFile(filepath.Join(root, ".codex", "config.toml"))
	if err != nil || !strings.Contains(string(config), "127.0.0.1:4317/v1") || !strings.Contains(string(config), "model_catalog_json") || !strings.Contains(string(config), `model = "acu-auto"`) {
		t.Fatalf("Codex config: %v %s", err, config)
	}
	codexCatalog, err := os.ReadFile(filepath.Join(root, ".codex", "models.json"))
	if err != nil || !strings.Contains(string(codexCatalog), `"slug":"acu-auto"`) || !strings.Contains(string(codexCatalog), `"slug":"gpt-6.2-astra"`) {
		t.Fatalf("Codex model catalog: %v %s", err, codexCatalog)
	}
	models, err := os.ReadFile(filepath.Join(root, ".pi", "models.json"))
	if err != nil || !strings.Contains(string(models), "gpt-6.2-astra") {
		t.Fatalf("Pi model catalog lacks GPT: %v %s", err, models)
	}
	if err := os.WriteFile(filepath.Join(root, ".codex", "config.toml"), []byte("user-config"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareOfficeProfile(root, home, "http://127.0.0.1:9999/v1", []string{"acu-runtime/gpt-new"}); err != nil {
		t.Fatal(err)
	}
	kept, err := os.ReadFile(filepath.Join(root, ".codex", "config.toml"))
	if err != nil || string(kept) != "user-config" {
		t.Fatalf("user Codex config was overwritten: %q", kept)
	}
	var catalog map[string]any
	if err := json.Unmarshal(models, &catalog); err != nil {
		t.Fatal(err)
	}
}

func TestPaseoCompatibilityInjectionKeepsUserThemeAndSkipsOnboarding(t *testing.T) {
	for _, fragment := range []string{"@paseo:app-settings", `if (!stored.theme) stored.theme = "system"`, "@paseo:onboarding", "completedAt", "__ACU_RUNTIME_NATIVE__", "acu:office-folder-picker"} {
		if !strings.Contains(paseoCompatibilityInjection, fragment) {
			t.Fatalf("compatibility injection missing %q", fragment)
		}
	}
	if strings.Contains(paseoCompatibilityInjection, "acu:office-history-") || strings.Contains(paseoCompatibilityInjection, "发现本机历史") {
		t.Fatal("Runtime must leave session import to Paseo")
	}
}

func TestOfficeProfileScopeSurvivesAccountSessionRestore(t *testing.T) {
	before := accountView{Identity: "volatile-before", OfficeIdentity: "stable-account", Selected: 9}
	after := accountView{Identity: "volatile-after", OfficeIdentity: "stable-account", Selected: 9}
	if got, want := officeProfileScope(before, "acu-runtime", "sk-old-mask"), officeProfileScope(after, "acu-runtime", "sk-new-mask"); got != want {
		t.Fatalf("cloud account scope changed across session/key mask refresh: %q != %q", got, want)
	}
	if officeProfileScope(before, "acu-runtime", "sk-mask") == officeProfileScope(accountView{OfficeIdentity: "other-account", Selected: 9}, "acu-runtime", "sk-mask") {
		t.Fatal("different cloud accounts shared an Office scope")
	}
	if officeProfileScope(before, "acu-runtime", "sk-mask") != officeProfileScope(accountView{OfficeIdentity: "stable-account", Selected: 10}, "acu-runtime", "another-mask") {
		t.Fatal("same cloud account changed Office scope when its selected Key changed")
	}
}

func TestManualOfficeProfileScopeKeepsKeyIsolation(t *testing.T) {
	a := accountView{Identity: "", Selected: 0}
	if officeProfileScope(a, "acu-runtime", "sk-a") == officeProfileScope(a, "acu-runtime", "sk-b") {
		t.Fatal("manual API Keys shared an Office scope")
	}
}

func TestOfficeCodexPathPrefersBundledAndExplainsMissingInstall(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	name := "codex"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	bundled := filepath.Join(bin, name)
	if err := os.WriteFile(bundled, []byte("fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	if got, err := officeCodexPath(dir); err != nil || got != bundled {
		t.Fatalf("PATH Codex path: %q, %v", got, err)
	}
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	if _, err := officeCodexPath(t.TempDir()); err == nil {
		// A host-managed Codex installation is valid and must remain reusable.
		return
	} else if !strings.Contains(err.Error(), "Magpie") {
		t.Fatalf("missing Codex error: %v", err)
	}
}

func TestOfficeCodexBridgeWidensThreadListWithoutChangingOtherRequests(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the launcher integration uses a POSIX fixture")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is required for the local Codex bridge integration")
	}
	root := t.TempDir()
	real := filepath.Join(root, "real-codex")
	if err := os.WriteFile(real, []byte("#!/bin/sh\nwhile IFS= read -r line; do printf '%s\\n' \"$line\"; done\n"), 0700); err != nil {
		t.Fatal(err)
	}
	bridge, err := officePrepareCodexBridge(root, real)
	if err != nil {
		t.Fatal(err)
	}
	launcher := filepath.Join(bridge, "codex")
	command := exec.Command(launcher, "app-server")
	command.Env = append(os.Environ(), "ACU_CODEX_REAL_PATH="+real, "ACU_OFFICE_NODE="+node)
	command.Stdin = strings.NewReader(`{"id":1,"method":"thread/list","params":{"cwd":"/tmp/project"}}` + "\n" + `{"id":2,"method":"thread/read","params":{"threadId":"keep"}}` + "\n")
	out, err := command.Output()
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 2 {
		t.Fatalf("bridge output lines = %d: %s", len(lines), out)
	}
	var widened, untouched map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &widened); err != nil {
		t.Fatal(err)
	}
	params, ok := widened["params"].(map[string]any)
	if !ok {
		t.Fatalf("thread/list params missing: %s", lines[0])
	}
	kinds, ok := params["sourceKinds"].([]any)
	if !ok || len(kinds) != 4 {
		t.Fatalf("sourceKinds = %#v", params["sourceKinds"])
	}
	if providers, ok := params["modelProviders"].([]any); !ok || len(providers) != 0 {
		t.Fatalf("modelProviders = %#v", params["modelProviders"])
	}
	if err := json.Unmarshal([]byte(lines[1]), &untouched); err != nil {
		t.Fatal(err)
	}
	if got := untouched["params"].(map[string]any)["threadId"]; got != "keep" {
		t.Fatalf("non-list request changed: %s", lines[1])
	}
}

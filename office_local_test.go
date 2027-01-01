package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOfficeFolderPickerUsesNativeCallbackAndAllowsCancel(t *testing.T) {
	host := &server{host: "127.0.0.1:4317", token: "local-token", desktop: true}
	selected := filepath.Join(t.TempDir(), "中文 文件夹")
	host.pickLocalDirectory = func(_ context.Context, initial string) (string, error) {
		if initial != "" {
			t.Fatalf("relative initial path should not reach native picker: %q", initial)
		}
		return selected, nil
	}
	request := httptest.NewRequest(http.MethodPost, "http://"+host.host+"/runtime/office", strings.NewReader(`{"action":"pick-folder","initial":"relative"}`))
	request.Host = host.host
	request.Header.Set("Origin", "http://"+host.host)
	request.Header.Set("X-ACU-Token", host.token)
	response := httptest.NewRecorder()
	host.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("picker status = %d: %s", response.Code, response.Body)
	}
	var payload map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil || payload["path"] != selected {
		t.Fatalf("picker response = %s (%v)", response.Body, err)
	}
}

func TestOfficeLocalProfileDoesNotChangeAcrossAccountsOrKeys(t *testing.T) {
	config := t.TempDir()
	a := officeLocalProfile(config)
	b := officeLocalProfile(config)
	if a != b || strings.Contains(a, "account") || strings.Contains(a, "key") {
		t.Fatalf("local profile is not stable: %q %q", a, b)
	}
}

func TestOfficePrepareLocalProfileRecoversWorkWithoutCredentials(t *testing.T) {
	base := t.TempDir()
	legacy := filepath.Join(base, "old-scope")
	if err := os.MkdirAll(filepath.Join(legacy, "work", "session-a"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "work", "session-a", "messages.jsonl"), []byte("history"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(legacy, ".codex"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, ".codex", "auth.json"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(base, "local")
	if err := officePrepareLocalProfile(profile, base); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(profile, "work", "session-a", "messages.jsonl")); err != nil {
		t.Fatalf("legacy work was not recovered: %v", err)
	}
	if _, err := os.Stat(filepath.Join(profile, ".codex", "auth.json")); !os.IsNotExist(err) {
		t.Fatalf("legacy credentials were copied: %v", err)
	}
}

func TestOfficePrepareLocalProfileDeduplicatesLegacyWork(t *testing.T) {
	base := t.TempDir()
	legacy := filepath.Join(base, "old-scope")
	if err := os.MkdirAll(filepath.Join(legacy, "work", "same"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "work", "same", "old.jsonl"), []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(base, "local")
	if err := os.MkdirAll(filepath.Join(profile, "work", "same"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, "work", "same", "current.jsonl"), []byte("current"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := officePrepareLocalProfile(profile, base); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(profile, "work", "legacy-old-scope", "same", "old.jsonl")); err != nil {
		t.Fatalf("conflicting legacy work was not preserved: %v", err)
	}
	current, err := os.ReadFile(filepath.Join(profile, "work", "same", "current.jsonl"))
	if err != nil || string(current) != "current" {
		t.Fatalf("current work was overwritten: %q (%v)", current, err)
	}
}

func TestOfficeDiscoverHistoryUsesKnownAgentRootsOnly(t *testing.T) {
	home := t.TempDir()
	config := t.TempDir()
	profile := officeLocalProfile(config)
	if err := os.MkdirAll(filepath.Join(home, ".codex", "sessions"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".codex", "sessions", "one.jsonl"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	view := officeDiscoverHistory(home, config, profile)
	var codex, claude bool
	for _, source := range view.Sources {
		if source.Agent == "codex" {
			codex = source.State == "available" && source.Records == 1 && source.ReadOnly
		}
		if source.Agent == "claude" {
			claude = source.State == "empty" && source.ReadOnly
		}
	}
	if !codex || !claude {
		t.Fatalf("unexpected local history view: %+v", view)
	}
}

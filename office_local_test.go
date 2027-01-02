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

func TestOfficeCopyNoOverwriteFailureLeavesNoPartialDestination(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	destination := filepath.Join(root, "destination")
	if err := os.MkdirAll(source, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "before.json"), []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(source, "before.json"), filepath.Join(source, "broken.json")); err != nil {
		t.Fatal(err)
	}
	if err := officeCopyNoOverwrite(source, destination); err == nil {
		t.Fatal("copy unexpectedly succeeded with an unsupported symlink")
	}
	if _, err := os.Lstat(destination); !os.IsNotExist(err) {
		t.Fatalf("failed copy left a destination that could be mistaken as complete: %v", err)
	}
	if _, err := os.Stat(filepath.Join(source, "before.json")); err != nil {
		t.Fatalf("failed migration damaged old source: %v", err)
	}
	if err := os.Remove(filepath.Join(source, "broken.json")); err != nil {
		t.Fatal(err)
	}
	if err := officeCopyNoOverwrite(source, destination); err != nil {
		t.Fatalf("retry after failed copy did not succeed: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(destination, "before.json")); err != nil || string(got) != "old" {
		t.Fatalf("retry copied wrong data: %q (%v)", got, err)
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

func TestOfficePrepareLocalProfileMigratesSingleLegacyPaseoDatabase(t *testing.T) {
	base := t.TempDir()
	legacy := filepath.Join(base, "old-scope")
	if err := os.MkdirAll(filepath.Join(legacy, "agents", "nested", "projects"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"paseo.db", "paseo.db-wal", "paseo.db-shm"} {
		if err := os.WriteFile(filepath.Join(legacy, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(legacy, "agents", "nested", "record.json"), []byte("agent"), 0600); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(base, "local")
	if err := officePrepareLocalProfile(profile, base); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"paseo.db", "paseo.db-wal", "paseo.db-shm", filepath.Join("agents", "nested", "record.json")} {
		if _, err := os.Stat(filepath.Join(profile, name)); err != nil {
			t.Fatalf("legacy Paseo data was not migrated %s: %v", name, err)
		}
	}
	if err := os.WriteFile(filepath.Join(profile, "paseo.db"), []byte("current"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := officePrepareLocalProfile(profile, base); err != nil {
		t.Fatal(err)
	}
	current, err := os.ReadFile(filepath.Join(profile, "paseo.db"))
	if err != nil || string(current) != "current" {
		t.Fatalf("native database was overwritten: %q (%v)", current, err)
	}
}

func TestOfficePrepareLocalProfileResumesInterruptedPaseoDatabaseMigration(t *testing.T) {
	base := t.TempDir()
	legacy := filepath.Join(base, "old-scope")
	if err := os.MkdirAll(legacy, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"paseo.db", "paseo.db-wal", "paseo.db-shm"} {
		if err := os.WriteFile(filepath.Join(legacy, name), []byte("legacy-"+name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	profile := filepath.Join(base, "local")
	if err := os.MkdirAll(profile, 0700); err != nil {
		t.Fatal(err)
	}
	// Simulate publishing only the main database before an interruption.
	if err := os.WriteFile(filepath.Join(profile, "paseo.db"), []byte("legacy-paseo.db"), 0600); err != nil {
		t.Fatal(err)
	}
	state, _ := json.Marshal(officePaseoMigrationState{Source: legacy})
	if err := os.WriteFile(officePaseoMigrationStatePath(profile), append(state, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	if err := officePrepareLocalProfile(profile, base); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"paseo.db", "paseo.db-wal", "paseo.db-shm"} {
		got, err := os.ReadFile(filepath.Join(profile, name))
		if err != nil || string(got) != "legacy-"+name {
			t.Fatalf("retry did not preserve/copy %s: %q (%v)", name, got, err)
		}
	}
	if _, err := os.Stat(officePaseoMigrationStatePath(profile)); !os.IsNotExist(err) {
		t.Fatalf("successful retry retained migration state: %v", err)
	}
}

func TestOfficePrepareLocalProfileDoesNotGuessAmongLegacyDatabases(t *testing.T) {
	base := t.TempDir()
	for _, scope := range []string{"old-a", "old-b"} {
		if err := os.MkdirAll(filepath.Join(base, scope), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(base, scope, "paseo.db"), []byte(scope), 0600); err != nil {
			t.Fatal(err)
		}
	}
	profile := filepath.Join(base, "local")
	if err := officePrepareLocalProfile(profile, base); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(profile, "paseo.db")); !os.IsNotExist(err) {
		t.Fatalf("ambiguous old database was selected: %v", err)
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

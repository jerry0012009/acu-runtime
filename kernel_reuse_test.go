package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPauseUpdatesUsesNativeCommandsOnly(t *testing.T) {
	var calls [][]string
	if err := pauseKernelUpdatesWith(func(args []string) error { calls = append(calls, args); return nil }); err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"update", "auto", "off", "notify"}, {"settings", "set", "autoRestart", "off"}}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("unexpected native commands: %v", calls)
	}
	if err := pauseKernelUpdatesWith(func([]string) error { return errors.New("private diagnostic") }); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal("policy failure was ignored or leaked command output")
	}
}

func TestPreparedKernelSkipsCommandsOnlyWhileSafetySettingsStillMatch(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	directory := filepath.Join(root, "magpie")
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(root, "not-installed", "kernel")
	for _, tc := range []struct {
		settings string
		safe     bool
	}{
		{`{"noAutoUpdate":true,"noAutoDownload":true}`, true},
		{`{"noAutoUpdate":true,"noAutoDownload":true,"autoRestart":false}`, true},
		{`{"noAutoUpdate":true,"noAutoDownload":true,"autoRestart":true}`, false},
		{`{"noAutoUpdate":false,"noAutoDownload":true}`, false},
		{`{"noAutoUpdate":true}`, false},
		{`broken`, false},
	} {
		if err := os.WriteFile(filepath.Join(directory, "settings.json"), []byte(tc.settings), 0600); err != nil {
			t.Fatal(err)
		}
		err := pauseKernelUpdates(context.Background(), executable)
		if (err == nil) != tc.safe {
			t.Fatalf("settings %s: skipped native validation=%v, want %v", tc.settings, err == nil, tc.safe)
		}
	}
}

func TestExistingManagementIsAuthenticatedAndNeverOwned(t *testing.T) {
	var authenticated bool
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			authenticated = r.URL.Query().Get("k") == "local-secret"
		case "/api/state":
			if !authenticated {
				w.WriteHeader(401)
				return
			}
			fmt.Fprint(w, `{"agents":[]}`)
		}
	}))
	defer remote.Close()
	kernel, _ := newKernel("")
	if !kernel.attachExisting(context.Background(), remote.URL+"/?k=local-secret") || kernel.process != nil {
		t.Fatal("existing management was not reused without a child process")
	}
	kernel.close()
	if _, err := kernel.readState(context.Background()); err != nil {
		t.Fatal("closing Runtime stopped external management")
	}
}

func TestStartReusesCompatibleMagpieWithoutApplyingRuntimeSettings(t *testing.T) {
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			if r.URL.Query().Get("k") == "local-secret" {
				return
			}
			json.NewEncoder(w).Encode(servingKernel{Name: "magpie", Version: kernelVersion, PID: 1})
		case "/api/state":
			fmt.Fprint(w, `{"agents":[]}`)
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer remote.Close()
	t.Setenv("MAGPIE_ADDR", strings.TrimPrefix(remote.URL, "http://"))
	root := t.TempDir()
	directory := filepath.Join(root, "data")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	link := fmt.Sprintf(`{"mode":"local","port":%d,"key":"local-secret"}`, remote.Listener.Addr().(*net.TCPAddr).Port)
	if err := os.WriteFile(filepath.Join(directory, "web-page.json"), []byte(link), 0600); err != nil {
		t.Fatal(err)
	}
	const settings = `{"noAutoUpdate":false,"autoRestart":true}`
	settingsFile := filepath.Join(directory, "settings.json")
	if err := os.WriteFile(settingsFile, []byte(settings), 0600); err != nil {
		t.Fatal(err)
	}
	kernel, _ := newKernel("")
	kernel.enforceVersion = true
	// No CLI exists here, so startup would fail if it tried to run settings commands.
	kernel.exe = filepath.Join(root, "not-installed")
	if err := kernel.start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !kernel.reusedGateway || kernel.process != nil || kernel.endpoint == nil || "http://"+kernel.endpoint.Host != remote.URL {
		t.Fatal("Runtime did not attach to the existing Magpie management endpoint")
	}
	got, err := os.ReadFile(settingsFile)
	if err != nil || string(got) != settings {
		t.Fatalf("existing Magpie settings were not preserved: %v", err)
	}
}

func TestExistingManagementFailureRestoresPreviousConnection(t *testing.T) {
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"unrelated":true}`) }))
	defer remote.Close()
	kernel, _ := newKernel("http://127.0.0.1:4317")
	kernel.key = "previous"
	if kernel.attachExisting(context.Background(), remote.URL+"/?k=test") || kernel.endpoint.String() != "http://127.0.0.1:4317" || kernel.key != "previous" {
		t.Fatal("unrelated service replaced the working connection")
	}
}

func TestBrowserRecordAndRedirectNeverLeaveLoopback(t *testing.T) {
	for _, link := range []string{"http://example.com/?k=x", "https://127.0.0.1:3430/?k=x", "http://127.0.0.1:3430/api?k=x", "http://u@127.0.0.1:3430/?k=x", "http://127.0.0.1:3430/?k=x&other=y", "http://127.0.0.1:3430/"} {
		if _, _, ok := kernelLink(link); ok {
			t.Fatalf("accepted unsafe link %s", link)
		}
	}
	dir := t.TempDir()
	for _, mode := range []string{"", "local", "lan", "invalid"} {
		data, _ := json.Marshal(map[string]any{"mode": mode, "key": "private key"})
		os.WriteFile(filepath.Join(dir, "web-page.json"), data, 0600)
		link := browserKernelLink(dir)
		if mode == "local" || mode == "lan" {
			u, key, ok := kernelLink(link)
			if !ok || u.Host != "127.0.0.1:3430" || key != "private key" {
				t.Fatal("local record was not parsed")
			}
		} else if link != "" {
			t.Fatal("disabled browser access was enabled")
		}
	}
	output := &kernelOutput{}
	output.Write([]byte("existing service \x1b[1mhttp://127.0.0.1:3430/?k=" + url.QueryEscape("a b") + "\x1b[0m\n"))
	if len(output.links()) != 1 {
		t.Fatal("native service redirect was lost")
	}
	output.Write([]byte(strings.Repeat("x", 32768)))
	if len(output.text) > 16384 {
		t.Fatal("unbounded private command output")
	}
}

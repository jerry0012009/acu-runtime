package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestPiPackage(t *testing.T) {
	for _, tc := range []struct{ platform, arch, suffix string }{{"windows", "amd64", "Portable-0.25.2.zip"}, {"darwin", "amd64", "x64-mac.zip"}, {"darwin", "arm64", "arm64-mac.zip"}} {
		pkg, err := piPackage(tc.platform, tc.arch)
		if err != nil || !strings.HasSuffix(pkg.Name, tc.suffix) || !digestPattern.MatchString(pkg.SHA256) || len(updateDownloadSources(pkg.URL)) != 4 {
			t.Fatal(pkg, err)
		}
	}
	data := []byte("verified installation file")
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	target := filepath.Join(t.TempDir(), "installer")
	if err := os.WriteFile(target+".partial", data[:12], 0600); err != nil {
		t.Fatal(err)
	}
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") == "bytes=12-" {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes 12-%d/%d", len(data)-1, len(data)))
			w.WriteHeader(206)
			w.Write(data[12:])
			return
		}
		w.Write(data)
	}))
	defer remote.Close()
	var downloaded int64
	if err := downloadPi(t.Context(), remote.Client(), remote.URL, target, digest, func(done, total int64) { downloaded = done }); err != nil || downloaded != int64(len(data)) {
		t.Fatal(err, downloaded)
	}
	if err := downloadPi(t.Context(), remote.Client(), remote.URL, target, strings.Repeat("0", 64), nil); err == nil || !verifiedAgentPackage(target, digest) {
		t.Fatal("bad digest replaced cache")
	}
}

func TestPiInstallDetection(t *testing.T) {
	for _, tc := range []struct{ os, exe, resources, core string }{{"darwin", "Contents/MacOS/PI-Desktop", "Contents/Resources", "pi-desktop-host-core"}, {"windows", "PI-Desktop.exe", "resources", "pi-desktop-host-core.exe"}} {
		dir := t.TempDir()
		for _, file := range []string{tc.exe, tc.resources + "/app.asar", tc.resources + "/bin/" + tc.core} {
			if findPi(tc.os, dir).core != "" {
				t.Fatal("detected partial installation")
			}
			path := filepath.Join(dir, filepath.FromSlash(file))
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, nil, 0700); err != nil {
				t.Fatal(err)
			}
		}
		if got := findPi(tc.os, t.TempDir(), dir); got.executable != filepath.Join(dir, filepath.FromSlash(tc.exe)) {
			t.Fatal(got)
		}
	}
}

func TestPiStorage(t *testing.T) {
	home, root, custom := t.TempDir(), t.TempDir(), t.TempDir()
	if got, err := piDataDir(home, root); err != nil || got != filepath.Join(home, ".pi-desktop") {
		t.Fatal(got, err)
	}
	file := filepath.Join(root, "PI-Desktop", "storage-location.json")
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	preferences := map[string]any{"version": 1, "roots": map[string]string{"data": custom, "browser": root}, "backups": []string{}}
	for _, pending := range []bool{false, true} {
		if pending {
			preferences["pending"] = map[string]string{"kind": "migrate"}
		}
		b, _ := json.Marshal(preferences)
		if err := os.WriteFile(file, b, 0600); err != nil {
			t.Fatal(err)
		}
		got, err := piDataDir(home, root)
		if pending != (err != nil) || !pending && got != custom {
			t.Fatal(got, err)
		}
	}
}

func TestEnsureDefaultPiWorkspace(t *testing.T) {
	for _, test := range []struct {
		name             string
		documents        bool
		workspacePath    string
		projects         []string
		wantPath         string
		wantSet          bool
		wantProjectCheck bool
	}{
		{name: "documents fallback", documents: true, wantPath: "Documents/ACU对话", wantSet: true, wantProjectCheck: true},
		{name: "home fallback", wantPath: "ACU对话", wantSet: true, wantProjectCheck: true},
		{name: "existing workspace", workspacePath: "/already-selected", wantSet: false, wantProjectCheck: false},
		{name: "existing project", projects: []string{"project"}, wantSet: false, wantProjectCheck: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := t.TempDir()
			if test.documents {
				if err := os.Mkdir(filepath.Join(home, "Documents"), 0755); err != nil {
					t.Fatal(err)
				}
			}
			workspacePath := test.workspacePath
			var calls []string
			call := func(method string, params, result any) error {
				calls = append(calls, method)
				var response any
				switch method {
				case "workspace.get":
					if workspacePath != "" {
						response = map[string]any{"workspace": map[string]string{"path": workspacePath}}
					}
				case "projects.list":
					response = map[string]any{"projects": test.projects}
				case "workspace.set":
					workspacePath = params.(map[string]any)["path"].(string)
				default:
					t.Fatalf("unexpected method: %s", method)
				}
				if result == nil || response == nil {
					return nil
				}
				data, err := json.Marshal(response)
				if err != nil {
					return err
				}
				return json.Unmarshal(data, result)
			}

			if err := ensureDefaultPiWorkspace(call, home); err != nil {
				t.Fatal(err)
			}
			if test.wantSet {
				want := filepath.Join(home, filepath.FromSlash(test.wantPath))
				if workspacePath != want {
					t.Fatalf("workspace path = %q, want %q", workspacePath, want)
				}
				if info, err := os.Stat(want); err != nil || !info.IsDir() {
					t.Fatalf("workspace directory missing: %v", err)
				}
			} else if workspacePath != test.workspacePath {
				t.Fatalf("workspace path changed to %q", workspacePath)
			}
			if slices.Contains(calls, "workspace.set") != test.wantSet {
				t.Fatalf("workspace.set calls = %v", calls)
			}
			if slices.Contains(calls, "projects.list") != test.wantProjectCheck {
				t.Fatalf("projects.list calls = %v", calls)
			}

			if test.wantSet {
				calls = nil
				if err := ensureDefaultPiWorkspace(call, home); err != nil {
					t.Fatal(err)
				}
				if slices.Contains(calls, "workspace.set") {
					t.Fatalf("repeated call reset workspace: %v", calls)
				}
			}
		})
	}
}

func TestPiSessionBoundary(t *testing.T) {
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Error("leaked credentials")
		}
		io.WriteString(w, `{"name":"magpie","version":"1"}`)
	}))
	defer service.Close()
	gateway := service.URL
	host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/settings" {
			json.NewEncoder(w).Encode(map[string]string{"gateway": gateway})
			return
		}
		io.WriteString(w, strings.Replace(setupProviders, `"models":[`, `"models":[{"id":"other","on":true},{"id":"disabled","on":false},`, 1))
	}))
	host.desktop = true
	for _, method := range []string{"GET", "POST"} {
		req := httptest.NewRequest(method, "http://"+host.host+"/runtime/pi/install", nil)
		res := httptest.NewRecorder()
		host.ServeHTTP(res, req)
		if res.Code < 400 {
			t.Fatal("started Pi without a local token")
		}
	}
	config, err := host.piConfig(t.Context(), "acu-runtime")
	if err != nil || config.BaseURL != gateway+"/v1" || !slices.Equal(config.Models, []string{"acu-runtime/acu-auto", "acu-runtime/other"}) || strings.Contains(fmt.Sprint(config), "sk-fixture") {
		t.Fatal(config, err)
	}
	if _, err := host.piConfig(t.Context(), "other"); err == nil {
		t.Fatal("accepted unknown provider")
	}
	host.account.view.KeyRequired = true
	if _, err := host.piConfig(t.Context(), "acu-runtime"); err == nil {
		t.Fatal("accepted missing account key")
	}
	host.account.view.KeyRequired = false
	for _, gateway = range []string{"https://acu.best", "http://example.org:3425", "http://user@127.0.0.1:3425", service.URL + "/other", service.URL + "?test", service.URL + "#test", "http://127.0.0.1:99999"} {
		if _, err := host.piConfig(t.Context(), "acu-runtime"); err == nil {
			t.Fatal("accepted gateway", gateway)
		}
	}
}

func TestPiModelOrderPutsACUAutoFirst(t *testing.T) {
	models := piModelOrder([]string{"gpt-6.2-sol", "acu-auto", "acu-auto", "gpt-6.2-astra"})
	want := []string{"acu-auto", "gpt-6.2-sol", "gpt-6.2-astra"}
	if !slices.Equal(models, want) {
		t.Fatalf("Pi model order = %v, want %v", models, want)
	}
}

func TestPiSyncPreservesUserChoices(t *testing.T) {
	config := piConfig{BaseURL: "http://127.0.0.1:3425/v1", Models: []string{"acu/auto"}}
	current := piProvider{ID: "managed", VendorKey: piVendor, Enabled: true, HasSecret: true, BaseURL: config.BaseURL, APIStyle: "chat_completions", AuthKind: "api_key_and_base_url", Models: []map[string]any{{"id": "acu/auto", "alias": "my alias"}}}
	revisions := 0
	call := func(method string, params, out any) error {
		var data any
		switch method {
		case "providers.list":
			data = map[string]any{"providers": []piProvider{{ID: "private", VendorKey: "custom"}, current}}
		case "providers.getSecret":
			if params.(map[string]string)["id"] != "managed" {
				t.Fatal("read another provider's credential")
			}
			data = map[string]string{"value": piToken}
		case "providers.update":
			revisions++
			p := params.(map[string]any)
			if p["id"] != "managed" || p["secretValue"] != nil {
				t.Fatal(p)
			}
			current.Models = p["models"].([]map[string]any)
			current.BaseURL = p["baseUrl"].(string)
			data = map[string]any{"provider": current}
		case "settings.get":
			data = map[string]string{"defaultProviderId": "private", "defaultModelId": "mine"}
		default:
			t.Fatalf("unexpected write: %s", method)
		}
		b, _ := json.Marshal(data)
		return json.Unmarshal(b, out)
	}
	if err := syncPiProvider(call, config); err != nil || revisions != 0 {
		t.Fatal(err, revisions)
	}
	config.BaseURL = "http://127.0.0.1:4444/v1"
	config.Models = append(config.Models, "acu/new")
	for range 2 {
		if err := syncPiProvider(call, config); err != nil {
			t.Fatal(err)
		}
	}
	if revisions != 1 || current.Models[0]["alias"] != "my alias" {
		t.Fatal(current, revisions)
	}
}

func TestPiOfficialClient(t *testing.T) {
	app := piApp{core: os.Getenv("ACU_PI_TEST_CORE")}
	if os.Getenv("ACU_PI_INSTALL_SMOKE") == "1" {
		if installedPi().core != "" {
			t.Fatal("needs clean runner")
		}
		archive, err := piInstaller(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := installPi(t.Context(), archive); err != nil {
			t.Fatal(err)
		}
		app = installedPi()
		if app.core == "" || installedPi() != app {
			t.Fatalf("%s installation not reusable", runtime.GOOS)
		}
	} else if app.core == "" {
		t.Skip("requires an official PI-Desktop installation or host-core")
	}
	dir, project := t.TempDir(), t.TempDir()
	config := piConfig{BaseURL: "http://127.0.0.1:3425/v1", Models: []string{"acu-runtime/acu-auto", "acu-runtime/other"}}
	var id, sessionID string
	for i := range 3 {
		if i == 2 {
			config = piConfig{BaseURL: "http://127.0.0.1:5000/v1", Models: []string{"another/new"}}
		}
		err := withPiCore(t.Context(), app, dir, func(call piCall) error {
			if i == 0 {
				var created struct{ Session struct{ ID string } }
				if err := call("session.create", map[string]string{"mode": "agent", "projectPath": project}, &created); err != nil {
					return err
				}
				sessionID = created.Session.ID
			}
			if err := syncPiProvider(call, config); err != nil {
				return err
			}
			var list struct{ Providers []piProvider }
			if err := call("providers.list", struct{}{}, &list); err != nil {
				return err
			}
			var managed []piProvider
			for _, p := range list.Providers {
				if p.VendorKey == piVendor {
					managed = append(managed, p)
				}
			}
			if len(managed) != 1 || managed[0].BaseURL != config.BaseURL || managed[0].Models[0]["id"] != config.Models[0] {
				return fmt.Errorf("wrong provider: %+v", managed)
			}
			if i == 0 {
				id = managed[0].ID
			}
			var settings struct{ DefaultProviderID, DefaultModelID string }
			if err := call("settings.get", struct{}{}, &settings); err != nil {
				return err
			}
			if settings.DefaultProviderID != id || settings.DefaultModelID != config.Models[0] {
				return fmt.Errorf("wrong defaults: %+v", settings)
			}
			var secret struct{ Value string }
			if err := call("providers.getSecret", map[string]string{"id": id}, &secret); err != nil || secret.Value != piToken {
				return fmt.Errorf("missing local token: %v", err)
			}
			var sessions struct{ Sessions []struct{ ID string } }
			if err := call("session.list", struct{}{}, &sessions); err != nil {
				return err
			}
			if len(sessions.Sessions) != 1 || sessions.Sessions[0].ID != sessionID {
				return fmt.Errorf("session lost: %+v", sessions)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

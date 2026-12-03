package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNativeCatalogManagementSync(t *testing.T) {
	executable := os.Getenv("ACU_MODEL_SYNC_KERNEL")
	if executable == "" {
		t.Skip("explicit official kernel isolation test")
	}
	root := t.TempDir()
	for _, name := range []string{"USERPROFILE", "HOME", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "HERMES_HOME", "WORKBUDDY_CONFIG_DIR"} {
		p := filepath.Join(root, name)
		_ = os.MkdirAll(p, 0700)
		t.Setenv(name, p)
	}
	t.Setenv("MAGPIE_NO_ACCOUNTS", "1")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	t.Setenv("MAGPIE_ADDR", address)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	models := []string{"acu-auto", "gpt-6.2-sol", "gpt-6.2-astra", "claude-fable-5-1", "claude-fable-5-2", "gemini-4-carbon", "gemini-4-hydrogen", "gemini-4-argon", "gpt-6.1-sol"}
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("configuration sent a model request")
			w.WriteHeader(500)
			return
		}
		var rows []map[string]string
		for _, id := range models {
			rows = append(rows, map[string]string{"id": id, "object": "model"})
		}
		json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": rows})
	}))
	defer remote.Close()
	err = nativeCatalogManagement(ctx, executable, func(k *kernelState) error {
		if err := k.exchange(ctx, "POST", "/api/provider/save", map[string]any{"id": "acu-runtime", "name": "ACU", "new": true, "key": "fixture", "chat": remote.URL + "/v1", "models": []string{"acu-auto"}}, nil); err != nil {
			return err
		}
		if err := k.exchange(ctx, "POST", "/api/provider/models", map[string]string{"id": "acu-runtime"}, nil); err != nil {
			return err
		}
		var providers struct {
			Providers []syncProvider `json:"providers"`
		}
		if err := k.exchange(ctx, "GET", "/api/providers", nil, &providers); err != nil {
			return err
		}
		for _, p := range providers.Providers {
			for _, m := range p.Models {
				if m.ID == "claude-fable-5-2" && m.On {
					t.Error("refresh unexpectedly exposed unpicked model")
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	probe, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatal("temporary gateway reservation leaked", err)
	}
	probe.Close()
	// The temporary controller uses native APIs and does not start a gateway.
	if _, err := readServingKernel(ctx); err == nil {
		t.Fatal("unexpected temporary gateway")
	}
	// Exercise native visibility, then verify its own persisted model catalog.
	err = nativeCatalogManagement(ctx, executable, func(k *kernelState) error {
		if err := runCatalogCLI(ctx, executable, []string{"provider", "models", "acu-runtime", "+gpt-6.2-sol", "+gpt-6.2-astra", "+claude-fable-5-1", "+claude-fable-5-2", "+gemini-4-carbon", "+gemini-4-hydrogen", "+gemini-4-argon", "+gpt-6.1-sol"}); err != nil {
			return err
		}
		var catalog agentCatalog
		if err := k.exchange(ctx, "GET", "/api/agent-models/workbuddy", nil, &catalog); err != nil {
			return err
		}
		if len(catalog.Models) < len(models) {
			t.Fatalf("native catalog missing recommendations: %+v", catalog)
		}
		shown := []string{}
		for _, m := range catalog.Models {
			shown = append(shown, m.ID)
		}
		if err := k.exchange(ctx, "POST", "/api/agents/connect/workbuddy", map[string]any{}, nil); err != nil {
			return err
		}
		if err := k.exchange(ctx, "POST", "/api/agent-models/workbuddy", map[string]any{"shown": shown}, nil); err != nil {
			return err
		}
		host := &server{kernel: k}
		var before agentCatalog
		if err := k.exchange(ctx, "GET", "/api/agent-models/workbuddy", nil, &before); err != nil {
			return err
		}
		body, _ := json.Marshal(map[string]any{"agent": "workbuddy", "expected": before, "operations": []map[string]any{
			{"only": true}, {"shown": []string{"acu-runtime/acu-auto", "acu-runtime/gemini-4-carbon"}},
			{"ownHidden": true}, {"order": []string{"acu-runtime/gemini-4-carbon", "acu-runtime/acu-auto"}},
		}})
		w := httptest.NewRecorder()
		host.syncAgentModels(w, httptest.NewRequest("POST", "/runtime/agents/models", strings.NewReader(string(body))))
		if w.Code != 200 {
			t.Fatalf("native batch: %d %s", w.Code, w.Body)
		}
		var batch agentCatalog
		if err := k.exchange(ctx, "GET", "/api/agent-models/workbuddy", nil, &batch); err != nil {
			return err
		}
		if !batch.Only || !batch.OwnHidden || len(batch.Models) == 0 || batch.Models[0].ID != "acu-runtime/gemini-4-carbon" {
			t.Fatalf("native batch not applied: %+v", batch)
		}
		for _, m := range batch.Models {
			if m.ID == "acu-runtime/claude-fable-5-2" && !m.Hidden {
				t.Fatal("unselected model still shown")
			}
		}
		for _, operation := range []map[string]any{{"only": false}, {"hidden": []string{}}, {"ownHidden": false}, {"order": []string{}}} {
			if err := k.exchange(ctx, "POST", "/api/agent-models/workbuddy", operation, nil); err != nil {
				return err
			}
		}
		// A source hidden by native visibility still appears as kept in the
		// management list. Enabling it must use Magpie's widen contract.
		extras := []string{"gemini-4-carbon", "gemini-4-argon", "gpt-6.2-sol", "gpt-6.2-astra"}
		if err := os.WriteFile(filepath.Join(codexConfigDirectory(), "config.toml"), []byte("# Synthetic catalog fixture\n"), 0600); err != nil {
			return err
		}
		if err := k.exchange(ctx, "POST", "/api/provider/save", map[string]any{"id": "extras", "name": "Extra fixture", "new": true, "key": "fixture-extra", "chat": remote.URL + "/extra/v1", "models": extras}, nil); err != nil {
			t.Fatalf("extra provider save: %v", err)
		}
		if err := runCatalogCLI(ctx, executable, []string{"codex", "acu-runtime/acu-auto"}); err != nil {
			return err
		}
		for _, only := range []bool{false, true} {
			if err := runCatalogCLI(ctx, executable, []string{"visible", "codex", "acu-runtime"}); err != nil {
				return err
			}
			if err := k.exchange(ctx, "POST", "/api/agent-models/codex", map[string]any{"only": only}, nil); err != nil {
				t.Fatalf("native only change: %v", err)
			}
			var before agentCatalog
			if err := k.exchange(ctx, "GET", "/api/agent-models/codex", nil, &before); err != nil {
				return err
			}
			widen, shown, hidden := []string{}, []string{}, []string{}
			for _, m := range before.Models {
				if strings.HasPrefix(m.ID, "extras/") {
					if !m.Kept || !m.Hidden {
						t.Fatalf("missing upstream kept metadata: %+v", m)
					}
					widen = append(widen, m.ID)
					shown = append(shown, m.ID)
				} else if !m.Hidden {
					shown = append(shown, m.ID)
				} else {
					hidden = append(hidden, m.ID)
				}
			}
			if len(widen) != len(extras) {
				t.Fatalf("kept fixture missing: %+v", before)
			}
			op := map[string]any{"hidden": hidden, "widen": widen}
			if only {
				op = map[string]any{"shown": shown, "widen": widen}
			}
			withoutWiden := map[string]any{"hidden": hidden}
			if only {
				withoutWiden = map[string]any{"shown": shown}
			}
			if err := k.exchange(ctx, "POST", "/api/agent-models/codex", withoutWiden, nil); err != nil {
				return err
			}
			if err := k.exchange(ctx, "GET", "/api/agent-models/codex", nil, &before); err != nil {
				return err
			}
			for _, m := range before.Models {
				if strings.HasPrefix(m.ID, "extras/") && (!m.Kept || !m.Hidden) {
					t.Fatalf("control unexpectedly revealed without widen: %+v", m)
				}
			}
			body, _ := json.Marshal(map[string]any{"agent": "codex", "expected": before, "operations": []any{op}})
			w := httptest.NewRecorder()
			host.syncAgentModels(w, httptest.NewRequest("POST", "/runtime/agents/models", strings.NewReader(string(body))))
			if w.Code != 200 {
				t.Fatalf("native widen save: %d %s", w.Code, w.Body)
			}
			var after agentCatalog
			if err := json.Unmarshal(w.Body.Bytes(), &after); err != nil {
				return err
			}
			for _, m := range after.Models {
				if strings.HasPrefix(m.ID, "extras/") && (m.Kept || m.Hidden) {
					t.Fatalf("native widen did not reveal model: %+v", m)
				}
			}
			deadline := time.Now().Add(10 * time.Second)
			for {
				data, err := os.ReadFile(filepath.Join(codexConfigDirectory(), "magpie-models.json"))
				complete := err == nil
				var picker struct {
					Models []struct {
						Slug string `json:"slug"`
						Name string `json:"display_name"`
					} `json:"models"`
				}
				complete = complete && json.Unmarshal(data, &picker) == nil
				acuLabel := false
				for _, model := range picker.Models {
					acuLabel = acuLabel || model.Slug == "acu-runtime/acu-auto" && strings.HasSuffix(model.Name, " · ACU")
				}
				complete = complete && acuLabel
				for _, id := range extras {
					complete = complete && strings.Contains(string(data), `"extras/`+id+`"`)
				}
				if complete {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("saved Codex catalog missing widened models or the ACU source label")
				}
				time.Sleep(100 * time.Millisecond)
			}
		}
		t.Run("Codex drift does not block pruning the native catalog", func(t *testing.T) {
			const prefix = "acu-runtime/"
			config := filepath.Join(codexConfigDirectory(), "config.toml")
			original, err := os.ReadFile(config)
			if err != nil {
				t.Fatal(err)
			}
			// A user's legacy profile can override the top-level model even
			// after Magpie reapplies the same top-level selection.
			const profile = "\n[profiles.fixture]\nmodel = \"gpt-6.2-sol\"\n"
			fixture := "profile = \"fixture\"\n" + string(original) + profile
			if err := os.WriteFile(config, []byte(fixture), 0600); err != nil {
				t.Fatal(err)
			}
			catalogPath := filepath.Join(codexConfigDirectory(), "magpie-models.json")
			old, err := os.ReadFile(catalogPath)
			if err != nil || !strings.Contains(string(old), `"acu-runtime/gpt-6.1-sol"`) {
				t.Fatal("expected the inherited ACU 6.1 Sol in the generated Codex picker")
			}
			// The previous catalog write can still hold a snapshot of the old
			// config. Wait until Magpie observes the fixture before clicking.
			deadline := time.Now().Add(10 * time.Second)
			for {
				state, err := k.readState(ctx)
				if a := setupAgentFrom(state, "codex"); err == nil && a.Wired && a.Drift != nil && a.Drift.Kind == "unwired" && a.hasValue("model", prefix+"acu-auto") {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("Magpie did not observe the Codex profile override")
				}
				time.Sleep(100 * time.Millisecond)
			}
			host.recommendationFile = filepath.Join(root, "recommendations.json")
			host.recommendationEvidence = map[string]map[string]map[string]bool{"acu-runtime": {"codex": {}}}
			body := `{"agent":"codex","provider":"acu-runtime","recommended":["gpt-6.2-sol","acu-auto","gpt-6.2-astra"]}`
			w := httptest.NewRecorder()
			host.syncRecommendations(w, httptest.NewRequest("POST", "/runtime/models/recommendations/sync", strings.NewReader(body)))
			if w.Code != 200 {
				t.Fatalf("Codex sync: %d %s", w.Code, w.Body)
			}
			setup := setupRequest(host, `{"agent":"codex","provider":"acu-runtime","preserve":true}`)
			if setup.Code != http.StatusOK || !strings.Contains(setup.Body.String(), `"kind":"unwired"`) {
				t.Fatalf("profile override should remain visible without blocking setup: %d", setup.Code)
			}
			deadline = time.Now().Add(10 * time.Second)
			for {
				data, err := os.ReadFile(catalogPath)
				if err == nil && !strings.Contains(string(data), `"acu-runtime/gpt-6.1-sol"`) && strings.Contains(string(data), `"acu-runtime/gpt-6.2-sol"`) && strings.Contains(string(data), `"extras/gpt-6.2-sol"`) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("generated picker did not retire ACU 6.1 Sol or lost another source")
				}
				time.Sleep(100 * time.Millisecond)
			}
			current, err := os.ReadFile(config)
			if err != nil || !strings.Contains(string(current), `model = "acu-runtime/acu-auto"`) || !strings.Contains(string(current), profile) {
				t.Fatal("sync changed the existing default model or user's profile")
			}
		})
		defs := []struct{ name, path string }{{"acu-vision", "vision"}, {"acu-image", "image"}, {"acu-search", "web-search"}}
		for round := 0; round < 2; round++ {
			start := time.Now()
			if err := host.assignNativeTools(ctx, defs, []string{"workbuddy"}); err != nil {
				return err
			}
			t.Logf("official kernel native tool assignment round=%d elapsed=%dms", round+1, time.Since(start).Milliseconds())
		}
		const ref = "acu-runtime/gpt-6.2-sol"
		const label = "GPT-6.2 Sol · ACU · x0.05"
		// The label must reach Codex without changing its naming preference.
		if err := k.exchange(ctx, "POST", "/api/settings/agent-suffix", map[string]string{"agent": "codex", "mode": "off"}, nil); err != nil {
			return err
		}
		if err := k.setAgentPriceLabel(ctx, "acu-runtime", "gpt-6.2-sol", label); err != nil {
			return err
		}
		for _, picker := range []struct{ path, idKey, nameKey string }{
			{filepath.Join(codexConfigDirectory(), "magpie-models.json"), "slug", "display_name"},
			{filepath.Join(os.Getenv("WORKBUDDY_CONFIG_DIR"), "models.json"), "id", "name"},
		} {
			deadline := time.Now().Add(10 * time.Second)
			for {
				data, _ := os.ReadFile(picker.path)
				var wrapped struct{ Models []map[string]json.RawMessage }
				if json.Unmarshal(data, &wrapped) != nil {
					_ = json.Unmarshal(data, &wrapped.Models)
				}
				found := false
				for _, row := range wrapped.Models {
					found = found || fieldString(row, picker.idKey) == ref && fieldString(row, picker.nameKey) == label
				}
				if found {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("%s: native label missing or model identifier changed", filepath.Base(picker.path))
				}
				time.Sleep(100 * time.Millisecond)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(os.Getenv("WORKBUDDY_CONFIG_DIR"), "models.json"))
	if err != nil {
		t.Fatal("native WorkBuddy file not written", err)
	}
	for _, id := range models {
		if !strings.Contains(string(b), id) {
			t.Errorf("WorkBuddy file missing %s", id)
		}
	}
}

func TestPrepareModelsRejectsUnknownOrForeignProviders(t *testing.T) {
	for _, address := range []string{"https://foreign.invalid/v1", "https://acu.best/v1"} {
		t.Run(address, func(t *testing.T) {
			host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/providers" {
					t.Error("invalid selection reached mutation")
					w.WriteHeader(500)
					return
				}
				json.NewEncoder(w).Encode(map[string]any{"providers": []map[string]any{{"id": "actual", "chat": address}}})
			}))
			w := httptest.NewRecorder()
			host.prepareModels(w, httptest.NewRequest("POST", "/runtime/models/prepare", strings.NewReader(`{"provider":"missing","models":["claude-fable-5-2"]}`)))
			if w.Code != 409 {
				t.Fatalf("status %d", w.Code)
			}
		})
	}
}

func TestPrepareModelsDoesNotEnableUnpickedCandidate(t *testing.T) {
	host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/providers":
			io.WriteString(w, setupProviders)
		case "/api/provider/models":
			io.WriteString(w, `{"provider":{"id":"acu-runtime","models":[{"id":"claude-fable-5-1","on":false},{"id":"claude-fable-5-2","on":true}]}}`)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	w := httptest.NewRecorder()
	host.prepareModels(w, httptest.NewRequest("POST", "/runtime/models/prepare", strings.NewReader(`{"provider":"acu-runtime","models":["claude-fable-5-1","claude-fable-5-2"],"superseded":{"claude-fable-5-1":"claude-fable-5-2"}}`)))
	if w.Code != 200 {
		t.Fatalf("attempted to enable superseded candidate: %d %s", w.Code, w.Body)
	}
}

func TestPrepareModelsDoesNotWidenExcludedModel(t *testing.T) {
	host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/providers":
			io.WriteString(w, setupProviders)
		case "/api/provider/models":
			io.WriteString(w, `{"provider":{"id":"acu-runtime","models":[{"id":"gemini-4-carbon","on":false},{"id":"gemini-4-hydrogen","on":true}]}}`)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	w := httptest.NewRecorder()
	body := `{"provider":"acu-runtime","models":["gemini-4-carbon"],"modelPrefixes":["gemini-4-"],"excludedModels":["gemini-4-carbon"]}`
	host.prepareModels(w, httptest.NewRequest("POST", "/runtime/models/prepare", strings.NewReader(body)))
	if w.Code != http.StatusOK {
		t.Fatalf("attempted to enable excluded model: %d %s", w.Code, w.Body)
	}
}

func TestModelSyncUsesNativeVisibilityAndRejectsUnknownAgent(t *testing.T) {
	host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/agent-models/workbuddy" {
			t.Fatal("unexpected kernel endpoint", r.URL.Path)
		}
		var body map[string][]string
		if json.NewDecoder(r.Body).Decode(&body) != nil || len(body["shown"]) != 1 || body["shown"][0] != "acu-runtime/claude-fable-5-2" {
			t.Error("visibility changed")
		}
		json.NewEncoder(w).Encode(agentCatalog{Models: []agentCatalogModel{{ID: "acu-runtime/claude-fable-5-2"}}})
	}))
	for _, agent := range []string{"workbuddy", "unsupported"} {
		w := httptest.NewRecorder()
		host.syncAgentModels(w, httptest.NewRequest("POST", "/runtime/agents/models", strings.NewReader(`{"agent":"`+agent+`","shown":["acu-runtime/claude-fable-5-2"]}`)))
		want := 200
		if agent == "unsupported" {
			want = 400
		}
		if w.Code != want {
			t.Fatalf("%s status=%d body=%s", agent, w.Code, w.Body)
		}
	}
}

func TestModelSyncPreservesEveryNativeInventoryOperation(t *testing.T) {
	for _, payload := range []string{
		`{"hidden":[]}`, `{"hidden":["acu-runtime/acu-auto"]}`,
		`{"shown":[]}`, `{"shown":["acu-runtime/acu-auto"]}`,
		`{"only":true}`, `{"only":false}`,
		`{"ownHidden":true}`, `{"ownHidden":false}`,
		`{"order":[]}`, `{"order":["acu-runtime/acu-auto"]}`,
		`{"hidden":[],"widen":["acu-runtime/gemini-4-carbon"]}`,
	} {
		t.Run(payload, func(t *testing.T) {
			host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/api/agent-models/codex" {
					t.Fatalf("unexpected native mutation: %s %s", r.Method, r.URL.Path)
				}
				var got, want map[string]any
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
					t.Fatal(err)
				}
				_ = json.Unmarshal([]byte(payload), &want)
				gotJSON, _ := json.Marshal(got)
				wantJSON, _ := json.Marshal(want)
				if string(gotJSON) != string(wantJSON) {
					t.Fatalf("inventory operation changed: got %s want %s", gotJSON, wantJSON)
				}
				json.NewEncoder(w).Encode(agentCatalog{Only: true, OwnHidden: true, Models: []agentCatalogModel{{ID: "acu-runtime/acu-auto"}}})
			}))
			w := httptest.NewRecorder()
			body := `{"agent":"codex",` + payload[1:]
			host.syncAgentModels(w, httptest.NewRequest(http.MethodPost, "/runtime/agents/models", strings.NewReader(body)))
			if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"only":true`) {
				t.Fatalf("native result lost: status=%d body=%s", w.Code, w.Body)
			}
		})
	}
}

func TestModelBatchUsesNativeOperationsInOrderAndReadsBack(t *testing.T) {
	var writes []map[string]any
	reads := 0
	host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/agent-models/codex" {
			t.Fatal(r.URL.Path)
		}
		if r.Method == "GET" {
			reads++
			json.NewEncoder(w).Encode(agentCatalog{Models: []agentCatalogModel{}})
			return
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		writes = append(writes, body)
		io.WriteString(w, `{}`)
	}))
	w := httptest.NewRecorder()
	host.syncAgentModels(w, httptest.NewRequest("POST", "/runtime/agents/models", strings.NewReader(`{"agent":"codex","expected":{"models":[]},"operations":[{"only":true},{"shown":[]},{"ownHidden":true},{"order":[]}]}`)))
	if w.Code != 200 || reads != 2 || len(writes) != 4 {
		t.Fatalf("status=%d reads=%d writes=%v body=%s", w.Code, reads, writes, w.Body)
	}
	for i, field := range []string{"only", "shown", "ownHidden", "order"} {
		if _, ok := writes[i][field]; !ok {
			t.Fatalf("operation %d lost %s", i, field)
		}
	}
}

func TestModelBatchPreservesWidenAndKeptMetadata(t *testing.T) {
	model := agentCatalogModel{ID: "acu-runtime/gpt-6.2-sol", Hidden: true, Kept: true}
	var write catalogOperation
	host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			if err := json.NewDecoder(r.Body).Decode(&write); err != nil {
				t.Fatal(err)
			}
			model.Hidden, model.Kept = false, false
		}
		json.NewEncoder(w).Encode(agentCatalog{Models: []agentCatalogModel{model}})
	}))
	w := httptest.NewRecorder()
	body := `{"agent":"codex","expected":{"models":[{"id":"acu-runtime/gpt-6.2-sol","name":"","group":"","hidden":true,"kept":true}],"own":false,"ownHidden":false,"only":false},"operations":[{"hidden":[],"widen":["acu-runtime/gpt-6.2-sol"]}]}`
	host.syncAgentModels(w, httptest.NewRequest("POST", "/runtime/agents/models", strings.NewReader(body)))
	if w.Code != 200 || len(write.Widen) != 1 || write.Widen[0] != model.ID || strings.Contains(w.Body.String(), `"kept":true`) {
		t.Fatalf("native visibility metadata lost: status=%d operation=%+v result=%s", w.Code, write, w.Body)
	}
}

func TestModelBatchRejectsConflictAndAmbiguousOperationsBeforeWrites(t *testing.T) {
	for _, body := range []string{
		`{"agent":"codex","expected":{"models":[],"only":true},"operations":[{"only":false}]}`,
		`{"agent":"codex","operations":[{"only":true,"hidden":[]}]}`,
		`{"agent":"codex","operations":[{}]}`,
	} {
		host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" {
				t.Fatal("conflicting batch wrote native settings")
			}
			io.WriteString(w, `{"models":[]}`)
		}))
		w := httptest.NewRecorder()
		host.syncAgentModels(w, httptest.NewRequest("POST", "/runtime/agents/models", strings.NewReader(body)))
		if w.Code != 400 && w.Code != 409 {
			t.Fatalf("status=%d body=%s", w.Code, w.Body)
		}
	}
}

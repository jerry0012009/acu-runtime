package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNativeWorkbuddyRecommendationSync(t *testing.T) {
	for _, tc := range []struct {
		count     int
		overrides bool
	}{{25, false}, {25, true}, {18, true}} {
		t.Run(fmt.Sprintf("%d/overrides=%t", tc.count, tc.overrides), func(t *testing.T) { nativeWorkbuddyRecommendationSync(t, tc.count, tc.overrides) })
	}
}

func nativeWorkbuddyRecommendationSync(t *testing.T, count int, overrides bool) {
	exe := os.Getenv("ACU_MODEL_SYNC_KERNEL")
	if exe == "" {
		t.Skip("requires isolated official kernel")
	}
	root := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "HERMES_HOME", "WORKBUDDY_CONFIG_DIR"} {
		dir := filepath.Join(root, key)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv(key, dir)
	}
	t.Setenv("MAGPIE_NO_ACCOUNTS", "1")
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MAGPIE_ADDR", l.Addr().String())
	l.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	defer cancel()
	const prefix = "acu-runtime/"
	recommended := strings.Fields("acu-auto claude-fable-5-2 claude-haiku-5-5 claude-opus-5-5 deepseek-v4-pro deepseek-v4.1-flash gemini-4-hydrogen glm-5.3 gpt-6-luna gpt-6.1-terra gpt-6.2-astra gpt-6.2-sol grok-4.7 kimi-k3.1-pro")
	models := append(slices.Clone(legacyRecommendation151), "gemini-4-carbon", "gemini-4-extra")
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var data []map[string]string
		for _, id := range models {
			data = append(data, map[string]string{"id": id, "object": "model"})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data})
	}))
	defer remote.Close()
	err = nativeCatalogManagement(ctx, exe, func(k *kernelState) error {
		post := func(path string, body any) error { return k.exchange(ctx, "POST", path, body, nil) }
		initial := slices.Clone(legacyRecommendation151)
		if count == 18 {
			initial = append(slices.Clone(recommended), "claude-sonnet-5-5", "gemini-4-argon", "gpt-6.1-sol", "gemini-4-extra")
		}
		slices.Reverse(initial)
		if err := post("/api/provider/save", map[string]any{"id": "acu-runtime", "name": "ACU", "new": true, "key": "synthetic", "chat": remote.URL + "/v1", "models": initial}); err != nil {
			return err
		}
		if err := post("/api/agents/connect/workbuddy", map[string]any{}); err != nil {
			return err
		}
		host := &server{kernel: k, recommendationFile: filepath.Join(root, "recommendations.json")}
		file, err := host.workbuddyModelFile(ctx)
		if err != nil {
			return err
		}
		if len(file.entries) != count {
			return fmt.Errorf("expected %d legacy injected entries, got %d", count, len(file.entries))
		}
		raw, err := os.ReadFile(file.path)
		if err != nil {
			return err
		}
		var rows []map[string]any
		if err := json.Unmarshal(raw, &rows); err != nil {
			return err
		}
		available := []string{"third-party"}
		for _, row := range rows {
			id := row["id"].(string)
			available = append(available, id)
			if overrides && (id == prefix+"glm-5.3" || id == prefix+"claude-sonnet-5-5") {
				row["vendor"], row["disabled"] = "Custom", true
			}
		}
		rows = append(rows, map[string]any{"id": "third-party", "vendor": "Custom", "apiKey": "synthetic-distinct", "disabled": true})
		b, _ := json.Marshal(map[string]any{"models": rows, "availableModels": available})
		if err := os.WriteFile(file.path, b, 0600); err != nil {
			return err
		}
		if overrides {
			if err := host.saveRecommendations(recommendationState{Agents: map[string]map[string]recommendationMark{"workbuddy": {prefix + "gpt-6.1-sol": manualChoice}}}); err != nil {
				return err
			}
		}
		codexBefore, err := host.readAgentCatalog(ctx, "codex")
		if err != nil {
			return err
		}
		want := slices.Clone(recommended)
		if overrides {
			want = append(want, "gpt-6.1-sol", "claude-sonnet-5-5")
		}
		for i := range want {
			want[i] = prefix + want[i]
		}
		slices.Sort(want)
		for round := 0; round < 2; round++ {
			// The remote fixture uses loopback; stage the same per-Agent
			// refresh receipt that prepare creates for official ACU hosts.
			host.recommendationEvidence = map[string]map[string]map[string]bool{"acu-runtime": {"workbuddy": {}}}
			body, _ := json.Marshal(map[string]any{"agent": "workbuddy", "provider": "acu-runtime", "recommended": recommended})
			w := httptest.NewRecorder()
			host.syncRecommendations(w, httptest.NewRequest("POST", "/runtime/models/recommendations/sync", strings.NewReader(string(body))))
			if w.Code != 200 {
				return fmt.Errorf("round %d sync status %d: %s", round, w.Code, w.Body)
			}
			after, err := readWorkbuddyModels(file.path)
			if err != nil {
				return err
			}
			var ids []string
			for _, row := range after.entries {
				if after.owns(row) && strings.HasPrefix(row.ID, prefix) {
					ids = append(ids, row.ID)
				}
			}
			if !slices.Equal(ids, want) || !slices.Equal(after.available, append([]string{"third-party"}, want...)) {
				return fmt.Errorf("round %d file or picker roster mismatch: %v, %v", round, ids, after.available)
			}
			if after.disabled(agentCatalogModel{ID: prefix + "glm-5.3"}) != overrides || !slices.ContainsFunc(after.entries, func(row workbuddyModelEntry) bool { return row.ID == "third-party" && row.Disabled && !after.owns(row) }) {
				return fmt.Errorf("round %d changed user choices", round)
			}
			if after.disabled(agentCatalogModel{ID: prefix + "claude-sonnet-5-5"}) != overrides {
				return fmt.Errorf("round %d removed the retired disabled preference", round)
			}
		}
		codexAfter, err := host.readAgentCatalog(ctx, "codex")
		if err != nil || !sameVisibility(codexBefore, codexAfter) {
			return fmt.Errorf("unselected codex catalog changed")
		}
		if overrides {
			if err := os.WriteFile(filepath.Join(codexConfigDirectory(), "config.toml"), []byte("# Synthetic config\n"), 0600); err != nil {
				return err
			}
			old := prefix + "gemini-4-argon"
			if err := runCatalogCLI(ctx, exe, []string{"codex", old}); err != nil {
				return err
			}
			host.recommendationEvidence["acu-runtime"]["codex"] = map[string]bool{}
			body, _ := json.Marshal(map[string]any{"agent": "codex", "provider": "acu-runtime", "recommended": recommended})
			w := httptest.NewRecorder()
			host.syncRecommendations(w, httptest.NewRequest("POST", "/runtime/models/recommendations/sync", strings.NewReader(string(body))))
			if w.Code != 200 {
				return fmt.Errorf("codex sync status %d: %s", w.Code, w.Body)
			}
			result, err := host.readAgentCatalog(ctx, "codex")
			if err != nil || !slices.ContainsFunc(result.Models, func(row agentCatalogModel) bool { return row.ID == old && row.InUse && !row.Hidden }) {
				return fmt.Errorf("codex's current legacy model was not retained")
			}
			ids := visibleProviderIDs(result, prefix)
			if !slices.IsSorted(ids) || slices.Contains(ids, prefix+"gpt-6.1-sol") {
				return fmt.Errorf("codex roster unsorted or inherited the WorkBuddy override: %v", ids)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestLegacyRosterDoesNotRequireFullCatalog(t *testing.T) {
	const prefix = "acu-runtime/"
	for n := 16; n <= 19; n++ {
		var catalog agentCatalog
		for _, id := range legacyRecommendation151[:n] {
			catalog.Models = append(catalog.Models, agentCatalogModel{ID: prefix + id})
		}
		wanted := map[string]bool{prefix + "acu-auto": true}
		if !legacyRecommendationRoster(catalog, "acu-runtime", wanted) {
			t.Fatalf("%d-model legacy roster missed", n)
		}
		catalog.Only = true
		if legacyRecommendationRoster(catalog, "acu-runtime", wanted) {
			t.Fatal("custom pick list treated as defaults")
		}
	}
}

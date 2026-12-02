package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Fixed candidates from v0.1.151, before Key and successor filtering.
var legacyRecommendation151 = []string{
	"acu-auto", "claude-fable-5-2", "gpt-6.2-sol", "gpt-6.2-astra", "gpt-6.1-sol",
	"gpt-6.1-terra", "gpt-6-sol", "gpt-6-astra", "gpt-6-luna", "gemini-4-hydrogen",
	"gemini-4-argon", "claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5", "glm-5.3-flash",
	"glm-5.3", "deepseek-v4-pro", "deepseek-v4.1-flash", "deepseek-v4.1-flash-1017", "kimi-k3.1-pro",
	"kimi-k3", "grok-4.7", "gemini-3.8-flash", "claude-sonnet-5", "claude-fable-5-1",
}

func TestRecommendationNativeCatalogContract(t *testing.T) {
	const prefix = "acu-runtime/"
	recommended := strings.Fields("acu-auto claude-fable-5-2 claude-haiku-5-5 claude-opus-5-5 deepseek-v4-pro deepseek-v4.1-flash gemini-4-hydrogen glm-5.3 gpt-6-luna gpt-6.1-terra gpt-6.2-astra gpt-6.2-sol grok-4.7 kimi-k3.1-pro")
	for _, tc := range []struct {
		name              string
		models            []string
		manual            bool
		previousMigration bool
		only              bool
	}{
		{"25 legacy defaults", legacyRecommendation151, false, false, false},
		{"25 with manual choices", legacyRecommendation151, true, false, false},
		{"18 compatible", legacyRecommendation151[:18], true, false, false},
		{"38 of 80 after v0.1.155", recommended, false, true, false},
		{"38 of 80 with manual choices after v0.1.155", recommended, true, true, false},
		{"23 inherited picks after v0.1.156", recommended, false, true, true},
		{"23 inherited picks with manual choices and an in-use model", recommended, true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agent := "workbuddy"
			if tc.only {
				agent = "codex"
			}
			path := "/api/agent-models/" + agent
			catalog := agentCatalog{Only: tc.only, Models: []agentCatalogModel{{ID: "other/custom"}, {ID: "codex/gpt-6.1-sol", Own: true}}}
			for _, id := range slices.Backward(tc.models) {
				catalog.Models = append(catalog.Models, agentCatalogModel{ID: prefix + id, Hidden: tc.manual && id == "gpt-6.2-astra", InUse: tc.manual && id == "gpt-6-sol"})
			}
			manualModel, activeModel := "gpt-6.1-sol", "gpt-6-sol"
			if tc.only {
				manualModel, activeModel = "gemini-4-carbon", "gpt-6-sol"
				extras := strings.Fields("claude-sonnet-5-5 deepseek-v4.1-flash-1017 gemini-4-argon gemini-4-carbon gemini-4-neon glm-5.3-flash gpt-6-astra gpt-6-sol gpt-6.1-sol")
				for _, id := range extras {
					catalog.Models = append(catalog.Models, agentCatalogModel{ID: prefix + id, InUse: tc.manual && id == activeModel})
				}
			} else if tc.previousMigration {
				manualModel, activeModel = "composer-2.5", "gpt-6.1-sol-fast"
				extras := []string{manualModel, activeModel, "gemini-4-carbon", "gemini-3.1-pro", "grok-latest"}
				for i := len(extras); i < 24; i++ {
					extras = append(extras, fmt.Sprintf("extra-%02d", i))
				}
				for _, id := range extras {
					catalog.Models = append(catalog.Models, agentCatalogModel{ID: prefix + id, InUse: tc.manual && id == activeModel})
				}
				for i := 0; i < 42; i++ {
					catalog.Models = append(catalog.Models, agentCatalogModel{ID: fmt.Sprintf("%shidden-%02d", prefix, i), Hidden: true})
				}
			}
			var writes []string
			host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/settings":
					if agent != "codex" || r.Method != "GET" {
						t.Error("unexpected settings request")
					}
					_, _ = w.Write([]byte(`{"agentSuffix":{"codex":"on"}}`))
				case "/api/agents/reapply/workbuddy":
					if agent != "workbuddy" || r.Method != "POST" {
						t.Error("unexpected reapply")
					}
					writes = append(writes, "reapply")
					_, _ = w.Write([]byte(`{}`))
				case path:
					if r.Method == "POST" {
						var op map[string][]string
						if json.NewDecoder(r.Body).Decode(&op) != nil || len(op) != 1 {
							t.Error("invalid catalog update")
							w.WriteHeader(400)
							return
						}
						if hidden, ok := op["hidden"]; ok && !tc.only {
							writes = append(writes, "hidden")
							for i := range catalog.Models {
								catalog.Models[i].Hidden = slices.Contains(hidden, catalog.Models[i].ID)
							}
						} else if shown, ok := op["shown"]; ok && tc.only {
							writes = append(writes, "shown")
							for i := range catalog.Models {
								catalog.Models[i].Hidden = !slices.Contains(shown, catalog.Models[i].ID)
							}
						} else if order, ok := op["order"]; ok {
							writes = append(writes, "order")
							slices.SortStableFunc(catalog.Models, func(a, b agentCatalogModel) int {
								rank := func(id string) int {
									if n := slices.Index(order, id); n >= 0 {
										return n
									}
									return len(order)
								}
								return rank(a.ID) - rank(b.ID)
							})
						} else {
							t.Error("unexpected catalog operation")
						}
					}
					_ = json.NewEncoder(w).Encode(catalog)
				default:
					t.Errorf("unexpected native request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(404)
				}
			}))
			host.recommendationFile = filepath.Join(t.TempDir(), "recommendations.json")
			var want []string
			marks := map[string]recommendationMark{}
			if tc.manual {
				marks[prefix+manualModel] = manualChoice
				marks[prefix+"gpt-6.2-astra"] = manualChoice
				want = append(want, prefix+manualModel, prefix+activeModel)
			}
			if tc.only {
				// An old retirement can appear visible after a bulk pick/restore.
				// That alone is not manual intent.
				marks[prefix+"gpt-6.1-sol"] = managedRetired
				if tc.manual {
					marks[prefix+activeModel] = managedShown
				}
			}
			state := map[string]any{"agents": map[string]map[string]recommendationMark{agent: marks}}
			if tc.previousMigration {
				state["legacy151Migrated"] = map[string]map[string]bool{agent: {"acu-runtime": true}}
				state["defaultRosterMigrated"] = map[string]map[string]bool{agent: {"acu-runtime": true}}
			}
			data, err := json.Marshal(state)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(host.recommendationFile, data, 0600); err != nil {
				t.Fatal(err)
			}
			for _, id := range recommended {
				if (!tc.manual || id != "gpt-6.2-astra") && slices.Contains(tc.models, id) {
					want = append(want, prefix+id)
				}
			}
			slices.Sort(want)
			body, _ := json.Marshal(map[string]any{"agent": agent, "provider": "acu-runtime", "recommended": recommended})
			sync := func(want []string) {
				host.recommendationEvidence = map[string]map[string]map[string]bool{"acu-runtime": {agent: {}}}
				w := httptest.NewRecorder()
				host.syncRecommendations(w, httptest.NewRequest("POST", "/runtime/models/recommendations/sync", strings.NewReader(string(body))))
				var got agentCatalog
				if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
					t.Fatalf("sync: %d %s", w.Code, w.Body)
				}
				if ids := visibleProviderIDs(got, prefix); !slices.Equal(ids, want) {
					t.Fatalf("visible roster: %v, want %v", ids, want)
				}
				if got.Only != tc.only || got.Models[0].ID != "other/custom" || got.Models[0].Hidden || !got.Models[1].Own || got.Models[1].Hidden {
					t.Fatal("visibility mode, other provider or native entry changed")
				}
			}
			sync(want)
			sync(want)
			stored, err := host.recommendationState()
			if err != nil || stored.Agents[agent][prefix+activeModel] == manualChoice {
				t.Fatalf("in-use model was recorded as a manual choice (%v)", err)
			}
			wantWrites := []string{"hidden", "order", "reapply"}
			if tc.only {
				wantWrites = []string{"shown", "order"}
			}
			if !slices.Equal(writes, wantWrites) {
				t.Fatalf("writes including repeat: %v", writes)
			}
			if tc.only && tc.manual {
				for i := range catalog.Models {
					if catalog.Models[i].ID == prefix+activeModel {
						catalog.Models[i].InUse = false
					}
				}
				want = slices.DeleteFunc(want, func(id string) bool { return id == prefix+activeModel })
				sync(want)
				if !slices.Equal(writes, append(wantWrites, "shown")) {
					t.Fatalf("expected just one visibility write after changing models: %v", writes)
				}
			}
		})
	}
}

func TestPruningRequiresBuiltInSourceAndCompatibleRecommendations(t *testing.T) {
	const provider = "acu-runtime"
	const ref = provider + "/acu-auto"
	wanted := map[string]bool{ref: true}
	for _, catalog := range []agentCatalog{
		{Models: []agentCatalogModel{{ID: ref, Off: true}}},
		{Models: []agentCatalogModel{{ID: ref, Kept: true}}},
		{Models: []agentCatalogModel{{ID: provider + "/another-model"}}},
	} {
		if canPruneUnrecordedModels(catalog, provider, wanted) {
			t.Fatalf("unexpected pruning: %+v", catalog)
		}
	}
	compatible := agentCatalog{Only: true, Joins: true, Models: []agentCatalogModel{{ID: ref, Hidden: true}}}
	if canPruneUnrecordedModels(compatible, "another-source", wanted) || !canPruneUnrecordedModels(compatible, provider, wanted) {
		t.Fatal("pruning should depend on source and compatibility, not the current visibility mode")
	}
}

func TestCodexSourceLabelsUseNativeAgentSetting(t *testing.T) {
	mode := "off"
	writes := 0
	host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/settings":
			_ = json.NewEncoder(w).Encode(map[string]any{"agentSuffix": map[string]string{"codex": mode, "workbuddy": "off"}})
		case r.Method == "POST" && r.URL.Path == "/api/settings/agent-suffix":
			var input map[string]string
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil || len(input) != 2 || input["agent"] != "codex" || input["mode"] != "on" {
				t.Errorf("unexpected native setting: %v (%v)", input, err)
			}
			mode = "on"
			writes++
			_ = json.NewEncoder(w).Encode(map[string]any{"agentSuffix": map[string]string{"codex": mode, "workbuddy": "off"}})
		default:
			t.Errorf("unexpected native request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	for range 2 {
		if err := host.ensureCodexSourceLabels(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if writes != 1 {
		t.Fatalf("native writes including repeat: %d", writes)
	}
}

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRecommendationNativeCatalogContract(t *testing.T) {
	const prefix = "acu-runtime/"
	recommended := strings.Fields("acu-auto claude-fable-5-2 claude-haiku-5-5 claude-opus-5-5 deepseek-v4-pro deepseek-v4.1-flash gemini-4-hydrogen glm-5.3 gpt-6-luna gpt-6.1-terra gpt-6.2-astra gpt-6.2-sol grok-4.7 kimi-k3.1-pro")
	for _, tc := range []struct {
		count  int
		manual bool
	}{{25, false}, {25, true}, {18, true}} {
		count := tc.count
		t.Run(fmt.Sprintf("%d/manual=%t", count, tc.manual), func(t *testing.T) {
			workbuddy := agentCatalog{Models: []agentCatalogModel{{ID: "other/custom"}}}
			for _, id := range slices.Backward(legacyRecommendation151[:count]) {
				workbuddy.Models = append(workbuddy.Models, agentCatalogModel{ID: prefix + id, Hidden: tc.manual && id == "gpt-6.2-astra", InUse: tc.manual && id == "gpt-6-sol"})
			}
			codex := agentCatalog{Models: slices.Clone(workbuddy.Models)}
			var writes []string
			host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/agent-models/codex":
					if r.Method != "GET" {
						t.Error("unselected Agent written")
					}
					_ = json.NewEncoder(w).Encode(codex)
				case "/api/agents/reapply/workbuddy":
					writes = append(writes, "reapply")
					_, _ = w.Write([]byte(`{}`))
				case "/api/agent-models/workbuddy":
					if r.Method == "POST" {
						var op map[string][]string
						if json.NewDecoder(r.Body).Decode(&op) != nil || len(op) != 1 {
							t.Error("invalid catalog update")
							w.WriteHeader(400)
							return
						}
						if hidden, ok := op["hidden"]; ok {
							writes = append(writes, "hidden")
							for i := range workbuddy.Models {
								workbuddy.Models[i].Hidden = slices.Contains(hidden, workbuddy.Models[i].ID)
							}
						} else if order, ok := op["order"]; ok {
							writes = append(writes, "order")
							slices.SortStableFunc(workbuddy.Models, func(a, b agentCatalogModel) int {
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
					_ = json.NewEncoder(w).Encode(workbuddy)
				default:
					t.Errorf("unexpected native request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(404)
				}
			}))
			host.recommendationFile = filepath.Join(t.TempDir(), "recommendations.json")
			var want []string
			if tc.manual {
				if err := host.saveRecommendations(recommendationState{Agents: map[string]map[string]recommendationMark{"workbuddy": {prefix + "gpt-6.1-sol": manualChoice, prefix + "gpt-6.2-astra": manualChoice}}}); err != nil {
					t.Fatal(err)
				}
				want = append(want, prefix+"gpt-6.1-sol", prefix+"gpt-6-sol")
			}
			for _, id := range recommended {
				if (!tc.manual || id != "gpt-6.2-astra") && slices.Contains(legacyRecommendation151[:count], id) {
					want = append(want, prefix+id)
				}
			}
			slices.Sort(want)
			body, _ := json.Marshal(map[string]any{"agent": "workbuddy", "provider": "acu-runtime", "recommended": recommended})
			for range 2 {
				host.recommendationEvidence = map[string]map[string]map[string]bool{"acu-runtime": {"workbuddy": {}}}
				w := httptest.NewRecorder()
				host.syncRecommendations(w, httptest.NewRequest("POST", "/runtime/models/recommendations/sync", strings.NewReader(string(body))))
				var got agentCatalog
				if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
					t.Fatalf("sync: %d %s", w.Code, w.Body)
				}
				if ids := visibleProviderIDs(got, prefix); !slices.Equal(ids, want) {
					t.Fatalf("visible roster: %v, want %v", ids, want)
				}
				if got.Models[0].ID != "other/custom" || got.Models[0].Hidden {
					t.Fatal("other provider changed")
				}
			}
			if !slices.Equal(writes, []string{"hidden", "order", "reapply"}) {
				t.Fatalf("writes including repeat: %v", writes)
			}
		})
	}
}

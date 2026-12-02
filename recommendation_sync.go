package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type recommendationMark string

const (
	managedShown   recommendationMark = "managed-shown"
	managedRetired recommendationMark = "managed-retired"
	manualChoice   recommendationMark = "manual"
	initialVisible recommendationMark = "initial-visible"
)

// The receipt stores only verified changes and explicit overrides, keyed by
// Agent and exact provider/model reference. Old lists contain no such evidence.
type recommendationState struct {
	Agents map[string]map[string]recommendationMark `json:"agents"`
	// v0.1.155's legacy151Migrated covered only the former recommendation IDs.
	Migrated map[string]map[string]bool `json:"defaultRosterMigrated,omitempty"`
}

// Older connections imported the whole Key catalog. In default mode Magpie
// records exclusions, not whether a visible model was ever explicitly enabled.
// Do not apply the one-time cleanup to custom pick lists or a catalog with no
// visible recommended models.
func canMigrateDefaultRoster(catalog agentCatalog, provider string, wanted map[string]bool) bool {
	if provider != networkProviderID || catalog.Only || catalog.Joins {
		return false
	}
	return slices.ContainsFunc(catalog.Models, func(row agentCatalogModel) bool {
		return wanted[row.ID] && !row.Own && !row.Kept && !row.Off && !row.Hidden
	})
}

// Load and save are serialized with native inventory writes by the caller.
func (host *server) recommendationState() (recommendationState, error) {
	state := recommendationState{Agents: map[string]map[string]recommendationMark{}}
	if host.recommendationFile == "" {
		return state, nil
	}
	data, err := readNetworkFile(host.recommendationFile, 1<<20)
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	if err = json.Unmarshal(data, &state); err != nil || state.Agents == nil {
		return recommendationState{}, errors.New("无法读取推荐归属记录；未自动修改模型列表")
	}
	return state, nil
}

func (host *server) saveRecommendations(state recommendationState) error {
	if host.recommendationFile == "" {
		return nil
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(host.recommendationFile), 0700); err != nil {
		return err
	}
	return writeNetworkFile(host.recommendationFile, data, nil)
}

func supportsRecommendationSync(id string) bool {
	return slices.ContainsFunc(supportedAgents, func(a struct{ ID, Name, Config string }) bool { return a.ID == id })
}

func (host *server) readAgentCatalog(ctx context.Context, id string) (agentCatalog, error) {
	var catalog agentCatalog
	err := host.kernel.exchange(ctx, http.MethodGet, "/api/agent-models/"+id, nil, &catalog)
	if err == nil && catalog.Models == nil {
		err = errors.New("内核尚未返回模型清单")
	}
	return catalog, err
}

func (host *server) syncRecommendations(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Agent       string   `json:"agent"`
		Provider    string   `json:"provider"`
		Recommended []string `json:"recommended"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&input) != nil || !supportsRecommendationSync(input.Agent) || input.Provider == "" || strings.Contains(input.Provider, "/") || input.Recommended == nil || len(input.Recommended) > 100 {
		host.json(w, 400, map[string]string{"error": "无法读取推荐同步配置"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	host.recommendationMu.Lock()
	defer host.recommendationMu.Unlock()
	state, err := host.recommendationState()
	if err != nil {
		host.json(w, 409, map[string]string{"error": "无法读取推荐归属记录；未自动修改模型列表"})
		return
	}
	evidence, prepared := host.recommendationEvidence[input.Provider][input.Agent]
	if !prepared {
		host.json(w, 409, map[string]string{"error": "未能核验本次模型刷新，请重试"})
		return
	}
	defer delete(host.recommendationEvidence[input.Provider], input.Agent)
	prefix := input.Provider + "/"
	wanted := map[string]bool{}
	for _, id := range input.Recommended {
		wanted[prefix+id] = true
	}
	catalog, err := host.readAgentCatalog(ctx, input.Agent)
	if err != nil {
		host.json(w, 409, map[string]string{"error": err.Error()})
		return
	}
	marks := state.Agents[input.Agent]
	if marks == nil {
		marks = map[string]recommendationMark{}
	}
	changes := map[string]bool{} // true means reveal
	dirty := false
	migrate := host.recommendationFile != "" && !state.Migrated[input.Agent][input.Provider] && canMigrateDefaultRoster(catalog, input.Provider, wanted)
	for _, model := range catalog.Models {
		id := model.ID
		if !strings.HasPrefix(id, prefix) || model.Own || model.Off || model.Kept {
			continue
		}
		switch marks[id] {
		case manualChoice:
			continue
		case managedShown, initialVisible:
			if model.Hidden || model.InUse {
				marks[id], dirty = manualChoice, true
			} else if !wanted[id] {
				changes[id] = false
			} else if marks[id] == initialVisible {
				marks[id], dirty = managedShown, true
			}
		case managedRetired:
			if !model.Hidden || model.InUse {
				marks[id], dirty = manualChoice, true
			} else if wanted[id] {
				changes[id] = true
			}
		default:
			if migrate && !wanted[id] && !model.Hidden && !model.InUse {
				changes[id] = false
				continue
			}
			if evidence[id] && !model.InUse {
				if wanted[id] {
					if !model.Hidden {
						marks[id], dirty = managedShown, true
					} else if catalog.Only {
						// Only-picked hides new arrivals by default. Evidence
						// excludes rows that were already there and hidden.
						changes[id] = true
					}
				} else if !model.Hidden {
					changes[id] = false
				}
			}
		}
	}
	visibilityChanged := len(changes) > 0
	if visibilityChanged {
		selection := []string{}
		for _, model := range catalog.Models {
			if model.Kept || model.Off {
				continue // Magpie preserves these choices itself.
			}
			show := !model.Hidden
			if desired, change := changes[model.ID]; change {
				show = desired
			}
			if show == catalog.Only {
				selection = append(selection, model.ID)
			}
		}
		field := "hidden"
		if catalog.Only {
			field = "shown"
		}
		// Check the native snapshot again before a whole-list write.
		current, err := host.readAgentCatalog(ctx, input.Agent)
		if err != nil || !sameRecommendationVisibility(catalog, current) {
			host.json(w, 409, map[string]string{"error": "模型清单已变化，请重试"})
			return
		}
		// A lost response is not a reason to replay a settings write.
		_ = host.kernel.exchange(ctx, http.MethodPost, "/api/agent-models/"+input.Agent, map[string]any{field: selection}, nil)
		catalog, err = host.readAgentCatalog(ctx, input.Agent)
		if err != nil {
			host.json(w, 409, map[string]string{"error": "未能核验推荐列表"})
			return
		}
		for _, model := range catalog.Models {
			if desired, changed := changes[model.ID]; changed && !model.Kept && !model.Off && !model.InUse && desired == !model.Hidden {
				mark := managedRetired
				if desired {
					mark = managedShown
				}
				marks[model.ID], dirty = mark, true
				delete(changes, model.ID)
			}
		}
	}
	var order, acu []string
	var positions []int
	for _, model := range catalog.Models {
		if model.Hidden || model.Kept || model.Off {
			continue
		}
		if !model.Own && strings.HasPrefix(model.ID, prefix) {
			positions = append(positions, len(order))
			acu = append(acu, model.ID)
		}
		order = append(order, model.ID)
	}
	orderChanged := !slices.IsSorted(acu)
	if orderChanged {
		slices.Sort(acu)
		for i, position := range positions {
			order[position] = acu[i]
		}
		if err := host.kernel.exchange(ctx, http.MethodPost, "/api/agent-models/"+input.Agent, map[string]any{"order": order}, nil); err != nil {
			host.json(w, 409, map[string]string{"error": "模型顺序未能保存"})
			return
		}
		catalog, err = host.readAgentCatalog(ctx, input.Agent)
		if err != nil || !slices.Equal(visibleProviderIDs(catalog, prefix), acu) {
			host.json(w, 409, map[string]string{"error": "未能核验 Agent 模型顺序"})
			return
		}
	}
	if migrate && len(changes) == 0 {
		if state.Migrated == nil {
			state.Migrated = map[string]map[string]bool{}
		}
		if state.Migrated[input.Agent] == nil {
			state.Migrated[input.Agent] = map[string]bool{}
		}
		state.Migrated[input.Agent][input.Provider] = true
		dirty = true
	}
	if dirty {
		state.Agents[input.Agent] = marks
		if err := host.saveRecommendations(state); err != nil {
			host.json(w, 409, map[string]string{"error": "推荐归属记录未保存"})
			return
		}
	}
	if len(changes) > 0 {
		host.json(w, 409, map[string]string{"error": "部分推荐状态未能核验，请重试"})
		return
	}
	// WorkBuddy's native reapply updates its provider config using the saved
	// catalog. Other Agents use Magpie's catalog-triggered synchronization.
	if input.Agent == "workbuddy" && (visibilityChanged || orderChanged) {
		if err := host.kernel.exchange(ctx, http.MethodPost, "/api/agents/reapply/workbuddy", map[string]any{}, nil); err != nil {
			host.json(w, 409, map[string]string{"error": err.Error()})
			return
		}
	}
	if input.Agent == "codex" && input.Provider == networkProviderID && len(visibleProviderIDs(catalog, prefix)) > 0 {
		if err := host.ensureCodexSourceLabels(ctx); err != nil {
			host.json(w, 409, map[string]string{"error": "未能设置 Codex 模型来源标签，请重试"})
			return
		}
	}
	host.json(w, 200, catalog)
}

func (host *server) ensureCodexSourceLabels(ctx context.Context) error {
	var settings struct {
		AgentSuffix   map[string]string `json:"agentSuffix"`
		PlainNames    bool              `json:"plainNames"`
		PlainOwnNames bool              `json:"plainOwnNames"`
	}
	if err := host.kernel.exchange(ctx, http.MethodGet, "/api/settings", nil, &settings); err != nil {
		return err
	}
	mode := settings.AgentSuffix["codex"]
	if mode == "on" || mode == "" && !settings.PlainNames && !settings.PlainOwnNames {
		return nil
	}
	// Magpie applies this to Codex's display labels from provider names.
	// The model references used for configuration and routing stay the same.
	settings.AgentSuffix = nil
	if err := host.kernel.exchange(ctx, http.MethodPost, "/api/settings/agent-suffix", map[string]string{"agent": "codex", "mode": "on"}, &settings); err != nil {
		return err
	}
	if settings.AgentSuffix["codex"] != "on" {
		return errors.New("Codex source labels were not confirmed")
	}
	return nil
}

func visibleProviderIDs(catalog agentCatalog, prefix string) []string {
	var ids []string
	for _, model := range catalog.Models {
		if !model.Own && !model.Hidden && !model.Kept && !model.Off && strings.HasPrefix(model.ID, prefix) {
			ids = append(ids, model.ID)
		}
	}
	return ids
}

// Native refresh can change the order or labels without changing a user's
// choices. This guard protects exactly the inputs to a whole-list write.
func sameRecommendationVisibility(a, b agentCatalog) bool {
	if a.Only != b.Only || a.OwnHidden != b.OwnHidden || a.Joins != b.Joins || len(a.Models) != len(b.Models) {
		return false
	}
	counts := make(map[agentCatalogModel]int, len(a.Models))
	for _, model := range a.Models {
		model.Name, model.Group = "", ""
		counts[model]++
	}
	for _, model := range b.Models {
		model.Name, model.Group = "", ""
		if counts[model] == 0 {
			return false
		}
		counts[model]--
	}
	return true
}

// Save user intent before sending a native visibility edit. If the write
// fails, treating the model as manual is still conservative on the next sync.
func (host *server) rememberManualVisibility(agent string, before agentCatalog, operations []catalogOperation) error {
	if host.recommendationFile == "" {
		return nil
	}
	state, err := host.recommendationState()
	if err != nil {
		return err
	}
	marks := state.Agents[agent]
	if marks == nil {
		marks = map[string]recommendationMark{}
	}
	dirty := false
	for _, op := range operations {
		for _, model := range before.Models {
			if (op.Shown != nil && slices.Contains(*op.Shown, model.ID) == model.Hidden) || (op.Hidden != nil && slices.Contains(*op.Hidden, model.ID) != model.Hidden) || slices.Contains(op.Widen, model.ID) {
				marks[model.ID], dirty = manualChoice, true
			}
		}
	}
	if dirty {
		state.Agents[agent] = marks
		return host.saveRecommendations(state)
	}
	return nil
}

// A newly created source cannot have preexisting picks for its new rows.
// Compare actual Agent catalogs, not the list of models enabled upstream.
func (host *server) recordNewConnection(ctx context.Context, provider string, before map[string]agentCatalog) error {
	state, err := host.recommendationState()
	if err != nil {
		return err
	}
	dirty := false
	for id, old := range before {
		after, err := host.readAgentCatalog(ctx, id)
		if err != nil || after.Only != old.Only || after.Only {
			continue
		}
		for _, model := range after.Models {
			if !strings.HasPrefix(model.ID, provider+"/") || model.Own || model.Hidden || model.Kept || model.Off || model.InUse || slices.ContainsFunc(old.Models, func(m agentCatalogModel) bool { return m.ID == model.ID }) {
				continue
			}
			if state.Agents[id] == nil {
				state.Agents[id] = map[string]recommendationMark{}
			}
			if state.Agents[id][model.ID] == "" {
				state.Agents[id][model.ID], dirty = initialVisible, true
			}
		}
	}
	if dirty {
		return host.saveRecommendations(state)
	}
	return nil
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"runtime"
	"strings"
	"time"
)

func (host *server) checkProvider(ctx context.Context, provider string) error {
	view := host.connection(ctx)
	found := false
	for _, choice := range view.Choices {
		if choice.ID == provider {
			found = true
		}
	}
	if !found {
		return errors.New("所选 ACU Key 已删除或停用，请重新选择")
	}
	return host.kernel.exchange(ctx, "POST", "/api/provider/models", map[string]string{"id": provider}, nil)
}

type setupOption struct {
	Value string `json:"value"`
	Ref   string `json:"ref"`
}

type setupField struct {
	Key     string        `json:"key"`
	Value   string        `json:"value"`
	Options []setupOption `json:"options"`
}

type setupAgent struct {
	ID         string       `json:"id"`
	Wired      bool         `json:"wired"`
	CLIMissing bool         `json:"cliMissing"`
	Fields     []setupField `json:"fields"`
	Drift      *agentDrift  `json:"drift,omitempty"`
}

type agentDrift struct {
	Kind string `json:"kind"`
}

func (a setupAgent) needsRepair() bool {
	return a.Drift != nil && a.Drift.Kind != "" && a.Drift.Kind != "bypassed"
}

// A compatible gateway already running at startup belongs to Magpie. Use
// its native API; only the Windows gateway we started can be paused safely.
func (host *server) useQuietSetup() bool {
	if !host.desktop || runtime.GOOS != "windows" {
		return false
	}
	host.kernel.mu.Lock()
	defer host.kernel.mu.Unlock()
	return !host.kernel.reusedGateway
}

func (host *server) repairPreservedCodex(ctx context.Context, fallback ...codexFieldChange) (map[string]json.RawMessage, error) {
	before, err := host.kernel.readState(ctx)
	if err != nil {
		return nil, err
	}
	var agents []setupAgent
	if err := json.Unmarshal(before["agents"], &agents); err != nil {
		return nil, err
	}
	var changes []codexFieldChange
	found := false
	for _, agent := range agents {
		if agent.ID != "codex" {
			continue
		}
		found = true
		for _, field := range agent.Fields {
			changes = append(changes, codexFieldChange{field.Key, field.Value})
		}
	}
	if !found {
		return nil, errors.New("无法找到 Codex 配置，未更改接入")
	}
	if len(fallback) > 0 {
		changes = fallback
	}
	var result map[string]json.RawMessage
	repair := func(k *kernelState) error {
		current, err := k.readState(ctx)
		if err != nil {
			return err
		}
		var agents []setupAgent
		if json.Unmarshal(current["agents"], &agents) != nil {
			return errors.New("无法重新核对 Codex 配置")
		}
		if len(fallback) == 0 {
			if err := verifyCodexPreservedFields(agents, changes); err != nil {
				return err
			}
		}
		// Repair wiring first without restoring a historically replaced model.
		for _, agent := range agents {
			if agent.ID == "codex" && (agent.Drift == nil || agent.Drift.Kind == "unwired") {
				if err := k.exchange(ctx, "POST", "/api/agents/reapply/codex", map[string]any{}, &result); err != nil && len(fallback) == 0 {
					return err
				}
			}
		}
		if result != nil && verifyCodexRouteState(result, changes, false) == nil {
			return nil
		}
		if len(fallback) == 0 {
			return errors.New("Codex 自动修复未通过核验")
		}
		for _, change := range changes {
			if err := k.exchange(ctx, "POST", "/api/set", map[string]string{"agent": "codex", "field": change.Field, "value": change.Value}, &result); err != nil {
				return err
			}
		}
		return verifyCodexRouteState(result, changes, false)
	}
	if host.useQuietSetup() {
		return host.kernel.changeCodexQuietlyWith(ctx, changes, false, func(executable string) error {
			return nativeCatalogManagement(ctx, executable, repair)
		})
	}
	err = repair(host.kernel)
	if err == nil {
		err = verifyCodexRouteState(result, changes, false)
	}
	return result, err
}

func verifyCodexPreservedFields(agents []setupAgent, changes []codexFieldChange) error {
	for _, agent := range agents {
		if agent.ID != "codex" {
			continue
		}
		if agent.needsRepair() && agent.Drift.Kind != "unwired" {
			return errors.New("Codex 配置在修复前已变化，请重新核对")
		}
		for _, change := range changes {
			found := false
			for _, field := range agent.Fields {
				if field.Key == change.Field && field.Value == change.Value {
					found = true
					break
				}
			}
			if !found {
				return errors.New("Codex 配置在修复前已变化，请重新核对")
			}
		}
		return nil
	}
	return errors.New("无法找到 Codex 配置")
}

func pickACU(fields []setupField, field, provider, model string) string {
	for _, current := range fields {
		if current.Key != field {
			continue
		}
		for _, option := range current.Options {
			if option.Ref == provider+"/"+model && option.Value != "" {
				return option.Value
			}
		}
	}
	return ""
}

func (host *server) configureAgent(response http.ResponseWriter, request *http.Request) {
	var input struct {
		Agent      string            `json:"agent"`
		Provider   string            `json:"provider"`
		Model      string            `json:"model"`
		Auxiliary  bool              `json:"auxiliary"`
		Preserve   bool              `json:"preserve"`
		Migrations map[string]string `json:"migrations"`
	}
	if json.NewDecoder(http.MaxBytesReader(response, request.Body, 4096)).Decode(&input) != nil {
		host.json(response, 400, map[string]string{"error": "无法读取配置"})
		return
	}
	supported := false
	for _, agent := range supportedAgents {
		if agent.ID == input.Agent {
			supported = true
		}
	}
	if !supported || input.Provider == "" {
		host.json(response, 400, map[string]string{"error": "请选择 Agent、Key 和模型"})
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), 120*time.Second)
	defer cancel()
	var result map[string]json.RawMessage
	path := "/api/agents/connect/" + input.Agent
	body := map[string]string{}
	main := ""
	if input.Agent != "workbuddy" && (input.Model != "" || input.Preserve) {
		// Resolve the exact native picker value, not a guessed model slug.
		state, err := host.kernel.readState(ctx)
		if err != nil {
			host.json(response, 503, map[string]string{"error": err.Error()})
			return
		}
		before := setupAgentFrom(state, input.Agent)
		switch {
		case input.Preserve && before.Wired && !before.needsRepair():
			result = state
		case input.Preserve && before.Wired && before.Drift != nil && before.Drift.Kind == "unwired":
			path = "/api/agents/reapply/" + input.Agent
		case input.Model != "":
			main = pickACU(before.Fields, "model", input.Provider, input.Model)
			if main == "" {
				host.json(response, 400, map[string]string{"error": "Magpie 当前没有所选来源的模型选项，未替换成其他来源"})
				return
			}
			if before.Wired && !before.needsRepair() && before.hasValue("model", main) {
				result = state
			}
			path = "/api/set"
			body = map[string]string{"agent": input.Agent, "field": "model", "value": main}
		}
	}
	if result == nil {
		if err := host.kernel.exchange(ctx, "POST", path, body, &result); err != nil {
			// The response may have been lost after the write. Read, never replay.
			result, _ = host.kernel.readState(ctx)
			actual := setupAgentFrom(result, input.Agent)
			if !actual.Wired || actual.needsRepair() || main != "" && !actual.hasValue("model", main) {
				host.json(response, 400, map[string]string{"error": err.Error()})
				return
			}
		}
	}
	actual := setupAgentFrom(result, input.Agent)
	if !actual.Wired || actual.needsRepair() || main != "" && !actual.hasValue("model", main) {
		host.json(response, 409, map[string]string{"error": "Magpie 尚未确认所选接入配置，未撤回已保存的设置"})
		return
	}
	// Optional role changes cannot veto or undo the native connection.
	applied := 0
	pending := false
	if input.Auxiliary || len(input.Migrations) > 0 {
		// Native mutation responses may use the same interned option lists as GET state.
		if err := expandKernelOptions(result); err != nil {
			pending = true
		}
		fields := setupAgentFrom(result, input.Agent).Fields
		for key, model := range input.Migrations {
			changes, err := setupMigrations(fields, input.Provider, map[string]string{key: model}, map[string]bool{model: true})
			if err != nil {
				pending = true
				continue
			}
			if !host.applySetupRole(ctx, input.Agent, changes[0]) {
				pending = true
			} else {
				applied++
			}
		}
		if input.Auxiliary && !input.Preserve {
			for _, key := range []string{"small", "opus", "sonnet", "haiku", "fable", "subagent", "subagent_model"} {
				if _, migrating := input.Migrations[key]; migrating {
					continue
				}
				if value := pickACU(fields, key, input.Provider, input.Model); value != "" {
					if !host.applySetupRole(ctx, input.Agent, codexFieldChange{key, value}) {
						pending = true
					} else {
						applied++
					}
				}
			}
		}
	}
	result["runtimeSetup"], _ = json.Marshal(map[string]any{"auxiliaryApplied": applied, "auxiliaryPending": pending})
	host.json(response, 200, result)
}

func setupAgentFrom(state map[string]json.RawMessage, id string) setupAgent {
	var agents []setupAgent
	_ = json.Unmarshal(state["agents"], &agents)
	for _, a := range agents {
		if a.ID == id {
			return a
		}
	}
	return setupAgent{}
}

func (a setupAgent) hasValue(field, value string) bool {
	for _, f := range a.Fields {
		if f.Key == field && f.Value == value {
			return true
		}
	}
	return false
}

func (host *server) applySetupRole(ctx context.Context, id string, change codexFieldChange) bool {
	var result map[string]json.RawMessage
	err := host.kernel.exchange(ctx, "POST", "/api/set", map[string]string{"agent": id, "field": change.Field, "value": change.Value}, &result)
	return err == nil && setupAgentFrom(result, id).hasValue(change.Field, change.Value)
}

func setupMigrations(fields []setupField, provider string, requested map[string]string, available map[string]bool) ([]codexFieldChange, error) {
	var changes []codexFieldChange
	for _, field := range fields {
		model, ok := requested[field.Key]
		if !ok {
			continue
		}
		switch field.Key {
		case "small", "opus", "sonnet", "haiku", "fable", "subagent", "subagent_model", "memories":
		default:
			return nil, errors.New("不支持迁移此模型角色")
		}
		owned := false
		for _, option := range field.Options {
			if option.Value == field.Value && strings.HasPrefix(option.Ref, provider+"/") {
				owned = true
			}
		}
		value := pickACU(fields, field.Key, provider, model)
		if !owned || !available[model] || value == "" {
			return nil, errors.New("辅助模型已变化或上位模型不可用，未写入迁移")
		}
		changes = append(changes, codexFieldChange{field.Key, value})
	}
	if len(changes) != len(requested) {
		return nil, errors.New("无法找到要迁移的模型角色")
	}
	return changes, nil
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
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
	Path       string       `json:"path"`
	Wired      bool         `json:"wired"`
	CLIMissing bool         `json:"cliMissing"`
	Fields     []setupField `json:"fields"`
	Own        []struct {
		Key     string
		Value   *string
		Setting struct{ Path, Type string }
	} `json:"own"`
	Drift *agentDrift `json:"drift,omitempty"`
}

type agentDrift struct {
	Kind   string `json:"kind"`
	Field  string `json:"field"`
	Move   string `json:"move,omitempty"`
	Detail string `json:"detail,omitempty"`
}

func (a setupAgent) confirms(model string) bool {
	return a.Wired && (model == "" || a.hasValue("model", model))
}

func (a setupAgent) canReapplyCodex() bool {
	if a.Drift == nil {
		return false
	}
	if a.Drift.Kind == "unreachable" {
		return a.Drift.Move != ""
	}
	if a.Drift.Kind != "unwired" || a.Drift.Field != "model" {
		return false
	}
	// Reapplying a plain native option can detach Codex. Reapplying a
	// replaced model restores historical choices instead of preserving them.
	for _, field := range a.Fields {
		if field.Key == "model" {
			for _, option := range field.Options {
				if field.Value != "" && option.Value == field.Value && option.Ref != "" {
					return true
				}
			}
		}
	}
	return false
}

type codexFieldChange struct{ Field, Value string }

type agentSetupInput struct {
	Agent         string            `json:"agent"`
	Provider      string            `json:"provider"`
	Model         string            `json:"model"`
	Auxiliary     bool              `json:"auxiliary"`
	Preserve      bool              `json:"preserve"`
	Migrations    map[string]string `json:"migrations"`
	Unavailable   string            `json:"unavailable"`
	ExpectedModel string            `json:"expectedModel"`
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

func (host *server) readAgentSetup(response http.ResponseWriter, request *http.Request) (agentSetupInput, bool) {
	var input agentSetupInput
	if json.NewDecoder(http.MaxBytesReader(response, request.Body, 4096)).Decode(&input) != nil {
		host.json(response, 400, map[string]string{"error": "无法读取配置"})
		return input, false
	}
	supported := false
	for _, agent := range supportedAgents {
		if agent.ID == input.Agent {
			supported = true
		}
	}
	if !supported || input.Provider == "" {
		host.json(response, 400, map[string]string{"error": "请选择 Agent、Key 和模型"})
		return input, false
	}
	return input, true
}

func (host *server) configureAgent(response http.ResponseWriter, request *http.Request) {
	input, ok := host.readAgentSetup(response, request)
	if !ok {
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
		if input.Unavailable != "" {
			host.recommendationMu.Lock()
			confirmed := host.recommendationDropped[input.Provider][input.Unavailable]
			host.recommendationMu.Unlock()
			ref := input.Provider + "/" + input.Unavailable
			oldValue := input.ExpectedModel
			matches := oldValue == ref || strings.HasSuffix(oldValue, "/"+ref)
			for _, field := range before.Fields {
				if field.Key != "model" || field.Value != oldValue {
					continue
				}
				for _, option := range field.Options {
					if option.Value == oldValue && option.Ref == ref {
						matches = true
					}
				}
			}
			if !confirmed || !matches || !before.Wired || !before.hasValue("model", oldValue) || pickACU(before.Fields, "model", input.Provider, input.Unavailable) != "" {
				host.json(response, 409, map[string]string{"error": "未确认默认模型已下架，保留原选项"})
				return
			}
		}
		switch {
		case input.Preserve && before.Wired && input.Unavailable == "":
			if input.Agent == "codex" && before.canReapplyCodex() || input.Agent != "codex" && before.Drift != nil && before.Drift.Kind == "unwired" {
				path = "/api/agents/reapply/" + input.Agent
			} else {
				result = state
			}
		case input.Model != "":
			main = pickACU(before.Fields, "model", input.Provider, input.Model)
			if main == "" {
				if input.Agent == "codex" && (before.ID == "" || before.CLIMissing) {
					host.json(response, 400, map[string]string{"error": "ACU内核尚未检测到 Codex。请先打开一次应用，再重新检测"})
					return
				}
				host.json(response, 400, map[string]string{"error": "ACU内核当前没有所选来源的模型选项，未替换成其他来源"})
				return
			}
			if before.Wired && before.Drift == nil && before.hasValue("model", main) {
				result = state
			}
			path = "/api/set"
			body = map[string]string{"agent": input.Agent, "field": "model", "value": main}
		}
	}
	if input.Preserve && input.Agent == "workbuddy" {
		state, err := host.kernel.readState(ctx)
		if err == nil {
			before := setupAgentFrom(state, input.Agent)
			if before.Wired {
				if before.Drift != nil && before.Drift.Kind == "unwired" {
					path = "/api/agents/reapply/" + input.Agent
				} else {
					result = state
				}
			}
		}
	}
	if result == nil {
		if err := host.kernel.exchange(ctx, http.MethodPost, path, body, &result); err != nil {
			host.json(response, 400, map[string]string{"error": err.Error()})
			return
		}
	}
	actual := setupAgentFrom(result, input.Agent)
	if !actual.confirms(main) {
		host.json(response, 409, map[string]string{"error": "ACU内核尚未确认所选接入配置，未撤回已保存的设置"})
		return
	}
	if input.Agent == "codex" && actual.Drift != nil && actual.Drift.Kind == "proxied" {
		host.fixCodexLoopback(ctx, actual)
	}
	if input.Agent == "codex" {
		result = host.codexDisplayName(ctx, result)
	}
	if input.Provider == "acu-runtime" && installedPi().core != "" {
		// PI is an optional local client. Configuration sync is best effort and
		// never turns a successful Agent setup into a download or a failure.
		go func() {
			if err := host.syncInstalledPi(context.WithoutCancel(ctx), input.Provider); err != nil {
				log.Printf("PI-Desktop configuration sync skipped: %v", err)
			}
		}()
	}
	host.json(response, 200, result)
}

func (host *server) refreshCodexDisplayName(ctx context.Context) {
	if !host.desktop || !host.connection(ctx).Configured {
		return
	}
	if state, err := host.kernel.readState(ctx); err == nil {
		host.codexDisplayName(ctx, state)
	}
}

// The native field targets only the local provider label. A missing value
// means unknown, while an explicit empty value is the kernel's default.
func (a setupAgent) localNameIs(value string) bool {
	for _, f := range a.Own {
		if f.Key == "account_name" && f.Setting.Path == "model_providers.magpie.name" && f.Setting.Type == "text" {
			return a.Wired && f.Value != nil && *f.Value == value
		}
	}
	return false
}

func (host *server) codexDisplayName(ctx context.Context, state map[string]json.RawMessage) map[string]json.RawMessage {
	if !setupAgentFrom(state, "codex").localNameIs("") {
		return state
	}
	var saved map[string]json.RawMessage
	body := map[string]string{"agent": "codex", "field": "account_name", "value": "ACU"}
	if err := host.kernel.exchange(ctx, http.MethodPost, "/api/set", body, &saved); err != nil || !setupAgentFrom(saved, "codex").localNameIs("ACU") {
		log.Print("ACU内核未确认本地代理显示名，保留已完成的接入")
		return state
	}
	return saved
}

func (host *server) configureRoles(response http.ResponseWriter, request *http.Request) {
	input, ok := host.readAgentSetup(response, request)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), 90*time.Second)
	defer cancel()
	state, err := host.kernel.readState(ctx)
	if err != nil {
		host.json(response, 503, map[string]string{"error": err.Error()})
		return
	}
	fields := setupAgentFrom(state, input.Agent).Fields
	applied := 0
	pending := false
	if input.Auxiliary || len(input.Migrations) > 0 {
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
	host.json(response, 200, map[string]any{"auxiliaryApplied": applied, "auxiliaryPending": pending})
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

package main

import (
	"context"
	"encoding/json"
	"errors"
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
	Wired      bool         `json:"wired"`
	CLIMissing bool         `json:"cliMissing"`
	Fields     []setupField `json:"fields"`
	Drift      *agentDrift  `json:"drift,omitempty"`
	AppSnag    bool         `json:"appSnag,omitempty"`
	AppBack    bool         `json:"appBack,omitempty"`
	AppOut     *struct {
		Stuck bool `json:"stuck"`
	} `json:"appOut,omitempty"`
	StaleCopies []struct {
		Kind string `json:"kind"`
	} `json:"staleCopies,omitempty"`
}

type agentDrift struct {
	Kind  string `json:"kind"`
	Field string `json:"field"`
	Move  string `json:"move,omitempty"`
}

func (a setupAgent) needsRepair() bool {
	return a.Drift != nil && a.Drift.Kind != "" && a.Drift.Kind != "bypassed"
}

func (a setupAgent) confirms(model string) bool {
	return a.Wired && !a.needsRepair() && (model == "" || a.hasValue("model", model))
}

func (a setupAgent) currentModel() (value, ref string) {
	for _, field := range a.Fields {
		if field.Key == "model" {
			for _, option := range field.Options {
				if option.Value == field.Value && option.Ref != "" {
					return field.Value, option.Ref
				}
			}
			return field.Value, ""
		}
	}
	return "", ""
}

func (a setupAgent) codexDesktopBehind() bool {
	if a.AppSnag || a.AppBack || a.AppOut != nil && a.AppOut.Stuck {
		return true
	}
	for _, copy := range a.StaleCopies {
		if copy.Kind == "app" {
			return true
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
		if input.Agent == "codex" && input.Preserve && input.Unavailable == "" {
			host.confirmPreservedCodex(response, ctx, state, before)
			return
		}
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
	if input.Preserve && input.Agent == "workbuddy" {
		state, err := host.kernel.readState(ctx)
		if err == nil {
			before := setupAgentFrom(state, input.Agent)
			if before.Wired && !before.needsRepair() {
				result = state
			}
			if before.Wired && before.Drift != nil && before.Drift.Kind == "unwired" {
				path = "/api/agents/reapply/" + input.Agent
			}
		}
	}
	var writeErr error
	if result == nil {
		writeErr = host.kernel.exchange(ctx, "POST", path, body, &result)
		if writeErr != nil || !setupAgentFrom(result, input.Agent).confirms(main) {
			// A write can return before Magpie's state catches up, or its
			// response can be lost. Read again; never replay the write.
			if current, err := host.kernel.readState(ctx); err == nil {
				result = current
			} else if writeErr != nil {
				result = nil
			}
		}
	}
	actual := setupAgentFrom(result, input.Agent)
	if !actual.confirms(main) {
		if writeErr != nil {
			host.json(response, 400, map[string]string{"error": writeErr.Error()})
			return
		}
		host.json(response, 409, map[string]string{"error": "Magpie 尚未确认所选接入配置，未撤回已保存的设置"})
		return
	}
	host.json(response, 200, result)
}

// Reapply preserves a routed model, including one on another Magpie source.
// A plain native option can disconnect Codex; "replaced" reapply restores
// historical role values, so neither is safe during a preserving sync.
func (host *server) confirmPreservedCodex(w http.ResponseWriter, ctx context.Context, state map[string]json.RawMessage, before setupAgent) {
	if before.Wired && before.Drift == nil && !before.codexDesktopBehind() {
		host.json(w, 200, state)
		return
	}
	value, ref := before.currentModel()
	actual := before
	repair := false
	if d := before.Drift; before.Wired && d != nil &&
		(d.Kind == "unwired" && d.Field == "model" && value != "" && ref != "" || d.Kind == "unreachable" && d.Move != "") {
		// Reapply once. Its response is not proof that asynchronous native
		// sync has settled, and a lost response must not replay the write.
		_ = host.kernel.exchange(ctx, http.MethodPost, "/api/agents/reapply/codex", map[string]any{}, nil)
		repair = true
	}
	if before.Wired {
		// Give Magpie's own sync and idle app-server refresh time to settle.
		// Never explicitly kill/restart a desktop or an active session here.
		// Allow the 10s native idle grace plus a watcher tick when stale.
		wait := 4 * time.Second
		if !repair {
			wait = time.Second
		}
		started := time.Now()
		for i := 0; ; i++ {
			if i > 0 {
				limit := wait
				if actual.codexDesktopBehind() || actual.Drift != nil && actual.Drift.Kind == "bypassed" {
					limit = 18 * time.Second
				}
				if time.Since(started) >= limit {
					break
				}
				select {
				case <-ctx.Done():
					host.json(w, 409, map[string]string{"error": "Codex 接入未完成：核验超时。"})
					return
				case <-time.After(time.Second):
				}
			}
			current, err := host.kernel.readState(ctx)
			if err != nil {
				continue
			}
			actual = setupAgentFrom(current, "codex")
			now, nowRef := actual.currentModel()
			if now != value || ref != "" && nowRef != ref {
				break
			}
			if actual.Wired && actual.Drift == nil && !actual.codexDesktopBehind() {
				host.json(w, 200, current)
				return
			}
		}
	}
	message := "Codex 接入未完成：Magpie 未确认路由，保留原有模型和配置。"
	if actual.codexDesktopBehind() {
		message = "Codex 接入未完成：Magpie 尚未刷新运行中的 Codex，未中断它的会话。"
	} else if actual.Drift != nil {
		switch actual.Drift.Kind {
		case "proxied", "unreachable":
			message = "Codex 接入未完成：Codex 无法连接本机 ACU 网关，未改动网络或代理设置。"
		case "bypassed":
			message = "Codex 接入未完成：运行中的 Codex 仍使用旧路由，未中断它的会话。"
		case "unwired", "outside", "replaced":
			message = "Codex 接入未完成：Magpie 未能在保留当前选择的情况下修复路由。"
		}
	}
	host.json(w, 409, map[string]string{"error": message})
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

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"time"
)

// Native management runs without a gateway while the owned gateway is paused.
// Reserving its port prevents a second watcher from changing the desktop route.
func nativeCatalogManagement(ctx context.Context, executable string, action func(*kernelState) error) error {
	gateway, _ := url.Parse(gatewayBase())
	reserved, err := net.Listen("tcp", gateway.Host)
	if err != nil {
		return errors.New("内核端口仍在使用，模型列表未修改")
	}
	defer reserved.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	address := listener.Addr().String()
	listener.Close()
	control, err := newKernel("http://" + address)
	if err != nil {
		return err
	}
	control.key = secret()
	control.exe = executable
	defer control.client.CloseIdleConnections()
	command := exec.CommandContext(ctx, executable, "web", "--addr", address, "--no-open")
	command.Env = append(os.Environ(), "MAGPIE_WEB_KEY="+control.key)
	hideProcess(command)
	if err = command.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = control.exchange(cleanup, "POST", "/api/window/quit", map[string]any{}, nil)
		select {
		case <-done:
		case <-cleanup.Done():
			_ = command.Process.Kill()
			<-done
		}
	}()
	for {
		if err = control.authenticate(ctx); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return action(control)
}

func runCatalogCLI(ctx context.Context, executable string, args []string) error {
	command := exec.CommandContext(ctx, executable, args...)
	hideProcess(command)
	return command.Run()
}

type syncProvider struct {
	ID        string  `json:"id"`
	Chat      string  `json:"chat"`
	Responses string  `json:"responses"`
	Anthropic string  `json:"anthropic"`
	Socket    *string `json:"socket"`
	Off       bool    `json:"off"`
	Models    []struct {
		ID string `json:"id"`
		On bool   `json:"on"`
	} `json:"models"`
}

func (host *server) prepareModels(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Provider string   `json:"provider"`
		Agents   []string `json:"agents"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&input) != nil || input.Provider == "" || len(input.Agents) > len(supportedAgents) {
		host.json(w, 400, map[string]string{"error": "无法读取模型同步配置"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 180*time.Second)
	defer cancel()
	host.recommendationMu.Lock()
	if host.recommendationEvidence == nil {
		host.recommendationEvidence = map[string]map[string]map[string]bool{}
	}
	delete(host.recommendationEvidence, input.Provider)
	delete(host.recommendationDropped, input.Provider)
	dropped := []string{}
	enabled := []string{}
	transportPending := false
	err := func(k *kernelState) error {
		var providers struct {
			Providers []syncProvider `json:"providers"`
		}
		if err := k.exchange(ctx, "GET", "/api/providers", nil, &providers); err != nil {
			return err
		}
		found, setTransport := false, false
		previouslyListed := map[string]bool{}
		for _, p := range providers.Providers {
			if p.ID != input.Provider || p.Off {
				continue
			}
			for _, model := range p.Models {
				previouslyListed[model.ID] = true
			}
			for _, address := range []string{p.Chat, p.Responses, p.Anthropic} {
				if _, err := acuBase(address); err == nil {
					found = true
					_, responseErr := acuBase(p.Responses)
					setTransport = p.ID == "acu-runtime" && (p.Socket == nil || *p.Socket == "") && responseErr == nil
				}
			}
		}
		if !found {
			return errors.New("请选择已启用的 ACU Key")
		}
		if setTransport {
			k.mu.Lock()
			executable := k.exe
			k.mu.Unlock()
			transportPending = executable == "" || runCatalogCLI(ctx, executable, []string{"provider", "set", input.Provider, "socket=off"}) != nil
		}
		var refreshed struct {
			Provider syncProvider `json:"provider"`
			Dropped  []string     `json:"dropped"`
		}
		before := map[string]agentCatalog{}
		for _, id := range input.Agents {
			if supportsRecommendationSync(id) {
				if catalog, err := host.readAgentCatalog(ctx, id); err == nil {
					before[id] = catalog
				}
			}
		}
		if err := k.exchange(ctx, "POST", "/api/provider/models", map[string]string{"id": input.Provider}, &refreshed); err != nil {
			return err
		}
		if setTransport && (refreshed.Provider.Socket == nil || *refreshed.Provider.Socket != "off") {
			transportPending = true
		}
		if refreshed.Provider.ID != input.Provider || refreshed.Provider.Models == nil {
			return errors.New("无法核验所选 Key 的模型目录")
		}
		for _, model := range refreshed.Provider.Models {
			if model.On {
				enabled = append(enabled, model.ID)
			}
		}
		for _, id := range refreshed.Dropped {
			if !slices.Contains(enabled, id) {
				dropped = append(dropped, id)
			}
		}
		if host.recommendationDropped == nil {
			host.recommendationDropped = map[string]map[string]bool{}
		}
		host.recommendationDropped[input.Provider] = map[string]bool{}
		for _, id := range dropped {
			host.recommendationDropped[input.Provider][id] = true
		}
		evidence := map[string]map[string]bool{}
		for id, previous := range before {
			current, err := host.readAgentCatalog(ctx, id)
			if err != nil || current.Only != previous.Only || current.Joins != previous.Joins {
				continue
			}
			newlyVisible := map[string]bool{}
			for _, model := range current.Models {
				modelID, matches := strings.CutPrefix(model.ID, input.Provider+"/")
				if matches && !previouslyListed[modelID] && slices.Contains(enabled, modelID) && !model.Kept && !model.Off && !slices.ContainsFunc(previous.Models, func(old agentCatalogModel) bool { return old.ID == model.ID }) {
					newlyVisible[model.ID] = true
				}
			}
			evidence[id] = newlyVisible
		}
		host.recommendationEvidence[input.Provider] = evidence
		// Do not change provider picks: native JoinPicks can affect other
		// Agents, and an existing provider-off model may be user-disabled.
		return nil
	}(host.kernel)
	host.recommendationMu.Unlock()
	if err != nil {
		host.json(w, 409, map[string]string{"error": err.Error()})
		return
	}
	contextPending := host.ensureACUContext(ctx, input.Provider) != nil
	host.json(w, 200, map[string]any{"ok": true, "enabled": enabled, "dropped": dropped, "contextPending": contextPending, "transportPending": transportPending})
}

func (host *server) syncAgentModels(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Agent      string             `json:"agent"`
		Hidden     *[]string          `json:"hidden"`
		Shown      *[]string          `json:"shown"`
		Only       *bool              `json:"only"`
		OwnHidden  *bool              `json:"ownHidden"`
		Order      *[]string          `json:"order"`
		Widen      []string           `json:"widen"`
		Operations []catalogOperation `json:"operations"`
		Expected   *agentCatalog      `json:"expected"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input) != nil {
		host.json(w, 400, map[string]string{"error": "无法读取模型列表"})
		return
	}
	allowed := false
	for _, a := range supportedAgents {
		if a.ID == input.Agent {
			allowed = true
		}
	}
	if !allowed {
		host.json(w, 400, map[string]string{"error": "请选择支持的应用"})
		return
	}
	if len(input.Operations) > 5 {
		host.json(w, 400, map[string]string{"error": "模型列表修改过多"})
		return
	}
	for _, operation := range input.Operations {
		fields := 0
		for _, present := range []bool{operation.Hidden != nil, operation.Shown != nil, operation.Only != nil, operation.OwnHidden != nil, operation.Order != nil} {
			if present {
				fields++
			}
		}
		if fields != 1 {
			host.json(w, 400, map[string]string{"error": "模型列表修改格式无效"})
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	var result map[string]any
	host.recommendationMu.Lock()
	defer host.recommendationMu.Unlock()
	err := func(k *kernelState) error {
		if input.Expected != nil {
			var current agentCatalog
			if err := k.exchange(ctx, "GET", "/api/agent-models/"+input.Agent, nil, &current); err != nil {
				return err
			}
			if !reflect.DeepEqual(current, *input.Expected) {
				return errors.New("模型列表已在其他位置变化，请取消后重新打开再修改")
			}
			if err := host.rememberManualVisibility(input.Agent, current, input.Operations); err != nil {
				return err
			}
		}
		if len(input.Operations) > 0 {
			for _, operation := range input.Operations {
				if err := k.exchange(ctx, "POST", "/api/agent-models/"+input.Agent, operation, nil); err != nil {
					return err
				}
			}
			return k.exchange(ctx, "GET", "/api/agent-models/"+input.Agent, nil, &result)
		}
		body := map[string]any{}
		if input.Hidden != nil {
			body["hidden"] = *input.Hidden
		}
		if input.Shown != nil {
			body["shown"] = *input.Shown
		}
		if input.Only != nil {
			body["only"] = *input.Only
		}
		if input.OwnHidden != nil {
			body["ownHidden"] = *input.OwnHidden
		}
		if input.Order != nil {
			body["order"] = *input.Order
		}
		if len(input.Widen) > 0 {
			body["widen"] = input.Widen
		}
		return k.exchange(ctx, "POST", "/api/agent-models/"+input.Agent, body, &result)
	}(host.kernel)
	if err != nil {
		host.json(w, 409, map[string]string{"error": err.Error()})
		return
	}
	host.json(w, 200, result)
}

type catalogOperation struct {
	Hidden    *[]string `json:"hidden,omitempty"`
	Shown     *[]string `json:"shown,omitempty"`
	Only      *bool     `json:"only,omitempty"`
	OwnHidden *bool     `json:"ownHidden,omitempty"`
	Order     *[]string `json:"order,omitempty"`
	Widen     []string  `json:"widen,omitempty"`
}

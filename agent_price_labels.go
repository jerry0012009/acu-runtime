package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const acuLabelPrefix = " · ACU"

var acuPriceTail = regexp.MustCompile(` · ACU · <?x[0-9]+\.[0-9]{2}$`)

type pickerRates struct {
	Input  *float64 `json:"input_cny_per_million"`
	Output *float64 `json:"output_cny_per_million"`
	Tiers  *struct {
		Threshold float64 `json:"thresholdTokens"`
		Long      struct {
			Input  *float64 `json:"inputPricePerMillion"`
			Output *float64 `json:"outputPricePerMillion"`
		} `json:"longContext"`
	} `json:"context_tiers"`
}

// Same official text-price comparison as the Runtime picker. Native Agents
// receive text model catalogs, not the separate image/video tool pickers.
func agentPickerRatios(models json.RawMessage) map[string]string {
	var rows []struct {
		ID        string          `json:"model_name"`
		Media     json.RawMessage `json:"media_pricing"`
		Payable   pickerRates     `json:"payable"`
		Reference struct {
			pickerRates
			Source string `json:"source_type"`
		} `json:"comparison_reference"`
	}
	if json.Unmarshal(attachPriceReferences(models), &rows) != nil {
		return nil
	}
	uniform := func(input, output, refInput, refOutput *float64) float64 {
		if input == nil || output == nil || refInput == nil || refOutput == nil || *input < 0 || *output < 0 || *refInput <= 0 || *refOutput <= 0 {
			return math.NaN()
		}
		a, b := *input / *refInput, *output / *refOutput
		if math.IsInf(a, 0) || math.IsInf(b, 0) || math.Abs(a-b) > math.Max(1, math.Max(a, b))*1e-10 {
			return math.NaN()
		}
		return a
	}
	ratios := make(map[string]string, len(rows))
	for _, row := range rows {
		if row.ID == "acu-auto" || len(row.Media) > 0 && string(row.Media) != "null" || row.Reference.Source != "official" {
			continue
		}
		pay, ref := row.Payable, row.Reference.pickerRates
		ratio := uniform(pay.Input, pay.Output, ref.Input, ref.Output)
		if math.IsNaN(ratio) {
			continue
		}
		if pay.Tiers != nil || ref.Tiers != nil {
			if ref.Tiers == nil || ref.Tiers.Threshold <= 0 || pay.Tiers != nil && pay.Tiers.Threshold != ref.Tiers.Threshold {
				continue
			}
			in, out := pay.Input, pay.Output
			if pay.Tiers != nil {
				in, out = pay.Tiers.Long.Input, pay.Tiers.Long.Output
			}
			long := uniform(in, out, ref.Tiers.Long.Input, ref.Tiers.Long.Output)
			if math.IsNaN(long) || math.Abs(long-ratio) > 1e-10 {
				continue
			}
		}
		// Match JS toFixed at exactly representable half-cent ties.
		if eighth := ratio * 8; math.Mod(eighth, 2) == 1 {
			ratio = math.Nextafter(ratio, math.Inf(1))
		}
		label := fmt.Sprintf("x%.2f", ratio)
		if ratio > 0 && label == "x0.00" {
			label = "<x0.01"
		}
		ratios[row.ID] = label
	}
	return ratios
}

type agentLabelModel struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Default string `json:"default"`
	Vendor  string `json:"vendor"`
}

type agentLabelSettings struct {
	AgentSuffix   map[string]string `json:"agentSuffix"`
	PlainNames    bool              `json:"plainNames"`
	PlainOwnNames bool              `json:"plainOwnNames"`
}

func (s agentLabelSettings) stableBuddyIDs(id string) bool {
	if mode := s.AgentSuffix[id]; mode != "" {
		return mode == "on"
	}
	return !s.PlainNames && !s.PlainOwnNames
}

func agentPriceLabel(model agentLabelModel, ratio string) string {
	if ratio == "" {
		return ""
	}
	base := model.Name
	if model.Default != "" {
		// Leave explicit user names alone. Our own names are recognizable
		// by exactly the default name followed by the ACU suffix.
		bare := acuPriceTail.ReplaceAllString(base, "")
		if base == bare || bare != strings.TrimSuffix(strings.Join(strings.Fields(model.Default), " "), acuLabelPrefix) {
			return ""
		}
		base = model.Default
	}
	if base == "" {
		base = model.ID
	}
	base = strings.Join(strings.Fields(base), " ")
	label := strings.TrimSuffix(base, acuLabelPrefix) + acuLabelPrefix + " · " + ratio
	if utf8.RuneCountInString(label) > 80 {
		return ""
	}
	return label
}

func (host *server) syncAgentPriceLabels(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Provider string   `json:"provider"`
		Agents   []string `json:"agents"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&input) != nil || input.Provider == "" || len(input.Agents) == 0 || len(input.Agents) > len(supportedAgents) {
		host.json(w, 400, map[string]string{"error": "无法读取选模标签配置"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	host.applyAgentPriceLabels(ctx, input.Provider, input.Agents)
	host.json(w, 200, map[string]bool{"ok": true})
}

func (host *server) applyAgentPriceLabels(ctx context.Context, provider string, agents []string) {
	prices, err := host.publicPriceSnapshot(ctx, false, false)
	if err != nil || prices.Warning != "" {
		return
	}
	ratios := agentPickerRatios(prices.Models)
	if len(ratios) == 0 {
		return
	}
	var settings agentLabelSettings
	// A provider name override is shared. In some WorkBuddy modes a
	// rename would also change the saved request ID, so leave it alone.
	if host.kernel.exchange(ctx, http.MethodGet, "/api/settings", nil, &settings) != nil ||
		!settings.stableBuddyIDs("workbuddy") || !settings.stableBuddyIDs("workbuddy-ai") {
		return
	}
	var providers struct {
		Providers []struct {
			ID, Chat, Responses, Anthropic string
			Off                            bool
			Models                         []agentLabelModel
		} `json:"providers"`
	}
	if err := host.kernel.exchange(ctx, http.MethodGet, "/api/providers", nil, &providers); err != nil {
		return
	}
	var models []agentLabelModel
	for _, p := range providers.Providers {
		if p.ID != provider || p.Off {
			continue
		}
		for _, endpoint := range []string{p.Chat, p.Responses, p.Anthropic} {
			if _, err := acuBase(endpoint); err == nil {
				models = p.Models
				break
			}
		}
	}
	if models == nil {
		return
	}
	state, err := host.kernel.readState(ctx)
	if err != nil {
		return
	}
	visible := map[string]bool{}
	for _, agent := range supportedAgents {
		id := agent.ID
		if !slices.Contains(agents, id) || !setupAgentFrom(state, id).Wired {
			continue
		}
		catalog, err := host.readAgentCatalog(ctx, id)
		if err != nil {
			continue
		}
		for _, ref := range visibleProviderIDs(catalog, provider+"/") {
			visible[ref] = true
		}
	}
	for _, model := range models {
		ref := provider + "/" + model.ID
		if !visible[ref] || model.Vendor != "" && model.Vendor != model.ID {
			continue
		}
		label := agentPriceLabel(model, ratios[model.ID])
		if label == "" || label == model.Name {
			continue
		}
		if err := host.kernel.setAgentPriceLabel(ctx, provider, model.ID, label); err != nil {
			return
		}
	}
}

func (kernel *kernelState) setAgentPriceLabel(ctx context.Context, provider, model, label string) error {
	return kernel.exchange(ctx, http.MethodPost, "/api/provider/name", map[string]string{"id": provider, "model": model, "modelName": label}, nil)
}

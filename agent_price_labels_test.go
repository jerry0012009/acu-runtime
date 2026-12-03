package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

const fixtureAgentPrices = `[{"model_name":"gpt-6.2-sol","payable":{"input_cny_per_million":0.674,"output_cny_per_million":3.37,"model_multiplier":"2.5"},"reference":{"source_type":"official","original_currency":"USD","fx_cny_per_usd":6.74,"input_cny_per_million":13.48,"output_cny_per_million":67.4}},{"model_name":"acu-auto"}]`

func TestAgentPriceLabelWritesOnlyNativeNames(t *testing.T) {
	var writes []map[string]string
	settings := `{}`
	host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/providers":
			io.WriteString(w, `{"providers":[{"id":"acu-runtime","chat":"https://acu.best/v1","models":[{"id":"gpt-6.2-sol","name":"GPT-6.2 Sol"},{"id":"acu-auto","name":"My Auto","default":"ACU Auto"},{"id":"hidden","name":"Hidden"}]}]}`)
		case "GET /api/state":
			io.WriteString(w, `{"agents":[{"id":"codex","wired":true},{"id":"workbuddy","wired":true}]}`)
		case "GET /api/settings":
			io.WriteString(w, settings)
		case "GET /api/agent-models/codex", "GET /api/agent-models/workbuddy":
			io.WriteString(w, `{"models":[{"id":"acu-runtime/gpt-6.2-sol"},{"id":"acu-runtime/acu-auto"},{"id":"acu-runtime/hidden","hidden":true},{"id":"other/gpt-6.2-sol"}]}`)
		case "POST /api/provider/name":
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			writes = append(writes, body)
			io.WriteString(w, `{}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	host.prices.priceSnapshot = priceSnapshot{Models: json.RawMessage(fixtureAgentPrices), Updated: time.Now().Unix()}
	result := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "http://"+host.host+"/runtime/agents/model-labels", strings.NewReader(`{"provider":"acu-runtime","agents":["codex","workbuddy"]}`))
	r.Header.Set("X-ACU-Token", host.token)
	host.ServeHTTP(result, r)
	want := []map[string]string{{"id": "acu-runtime", "model": "gpt-6.2-sol", "modelName": "GPT-6.2 Sol · ACU · x0.05"}}
	if result.Code != http.StatusOK || !reflect.DeepEqual(writes, want) {
		t.Fatalf("response %d %s, writes %#v", result.Code, result.Body, writes)
	}
	settings = `{"agentSuffix":{"workbuddy":"off"}}`
	host.applyAgentPriceLabels(context.Background(), "acu-runtime", []string{"codex"})
	if len(writes) != 1 {
		t.Fatal("a shared rename must not change WorkBuddy's IDs, even for a Codex-only setup")
	}
	settings = `{}`
	host.prices.Warning = "offline"
	host.applyAgentPriceLabels(context.Background(), "acu-runtime", []string{"workbuddy"})
	if len(writes) != 1 {
		t.Fatal("unavailable prices must not mutate the catalog")
	}
}

func TestAgentPriceLabelPreservesCustomNamesAndUpdatesPreviousPrices(t *testing.T) {
	for _, tc := range []struct{ name, fallback, ratio, want string }{
		{"GPT-6.2 Sol", "", "", ""},
		{"Favorite", "GPT-6.2 Sol", "x0.05", ""},
		{"GPT-6.2 Sol · ACU · x0.07", "GPT-6.2 Sol", "x0.05", "GPT-6.2 Sol · ACU · x0.05"},
	} {
		if got := agentPriceLabel(agentLabelModel{Name: tc.name, Default: tc.fallback}, tc.ratio); got != tc.want {
			t.Errorf("%q: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

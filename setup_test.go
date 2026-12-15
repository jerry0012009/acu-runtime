package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const setupProviders = `{"providers":[{"id":"acu-runtime","name":"ACU","chat":"https://acu.best/v1","key":{"set":true,"masked":"sk-fixture"},"models":[{"id":"acu-auto","on":true}]}]}`

func setupRequest(host *server, body string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	host.configureAgent(response, httptest.NewRequest("POST", "/runtime/agents/configure", strings.NewReader(body)))
	return response
}

func TestCodexLocalLabelOnlyForNativeDefault(t *testing.T) {
	const field = `{"key":"account_name","setting":{"path":"model_providers.magpie.name","type":"text"},"value":""}`
	state := func(wired bool, own string) map[string]json.RawMessage {
		return map[string]json.RawMessage{"agents": json.RawMessage(fmt.Sprintf(`[{"id":"codex","wired":%t,"own":[%s]}]`, wired, own))}
	}
	writes := 0
	host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if r.URL.Path != "/api/set" || json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 3 || body["agent"] != "codex" || body["field"] != "account_name" || body["value"] != "ACU" {
			t.Error("unexpected write")
		}
		writes++
		json.NewEncoder(w).Encode(state(true, strings.Replace(field, `""`, `"ACU"`, 1)))
	}))
	for _, other := range []string{"", strings.Replace(field, `""`, `"Custom"`, 1), strings.Replace(field, `""`, `null`, 1), strings.Replace(field, "magpie.name", "other.name", 1)} {
		host.codexDisplayName(t.Context(), state(true, other))
	}
	host.codexDisplayName(t.Context(), state(false, field))
	if writes != 0 {
		t.Fatal("changed an unowned label")
	}
	saved := host.codexDisplayName(t.Context(), state(true, field))
	host.codexDisplayName(t.Context(), saved)
	if writes != 1 || !setupAgentFrom(saved, "codex").localNameIs("ACU") {
		t.Fatal("label not set exactly once")
	}
}

func rolesRequest(host *server, body string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	host.configureRoles(response, httptest.NewRequest("POST", "/runtime/agents/configure-roles", strings.NewReader(body)))
	return response
}

func modelProbe(t *testing.T, status int) accountTransport {
	t.Helper()
	return accountTransport(func(request *http.Request) (*http.Response, error) {
		if request.Method != "GET" || request.URL.String() != "https://acu.best/v1/models" || request.Header.Get("Authorization") != "Bearer fixture-secret" {
			t.Errorf("unexpected model probe: %s %s", request.Method, request.URL)
		}
		response := cloudFixture(`{"data":[{"id":"acu-auto"}]}`)
		response.StatusCode = status
		return response, nil
	})
}

func TestProviderProbeRejectsRemovedKeysWithoutRevealingOrWriting(t *testing.T) {
	for _, providers := range []string{`{"providers":[]}`, strings.Replace(setupProviders, `"set":true`, `"set":false`, 1), strings.Replace(setupProviders, `"name":"ACU"`, `"name":"ACU","off":true`, 1)} {
		host, _ := testServer(t, http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			if request.Method != "GET" || request.URL.Path != "/api/providers" {
				t.Errorf("removed key triggered a reveal or write: %s", request.URL.Path)
			}
			io.WriteString(response, providers)
		}))
		host.cloudTransport = accountTransport(func(*http.Request) (*http.Response, error) {
			t.Error("removed key reached the cloud")
			return nil, errors.New("unexpected")
		})
		if err := host.checkProvider(context.Background(), "acu-runtime"); err == nil {
			t.Fatal("removed key was accepted")
		}
	}
}

func TestProviderCheckDelegatesToKernelWithoutRevealingKey(t *testing.T) {
	for _, status := range []int{200, 401, 403, 429, 503} {
		host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/providers" {
				io.WriteString(w, setupProviders)
				return
			}
			if r.URL.Path != "/api/provider/models" || r.Method != "POST" {
				t.Errorf("unexpected key access %s", r.URL.Path)
			}
			w.WriteHeader(status)
			io.WriteString(w, `{}`)
		}))
		host.cloudTransport = accountTransport(func(*http.Request) (*http.Response, error) {
			t.Fatal("Runtime bypassed kernel")
			return nil, errors.New("unexpected")
		})
		if err := host.checkProvider(context.Background(), "acu-runtime"); (err == nil) != (status == 200) {
			t.Fatalf("kernel error not preserved: %d %v", status, err)
		}
	}
}

func TestAgentSetupRejectsInvalidSelectionBeforeWrites(t *testing.T) {
	for _, body := range []string{
		`{"agent":"unknown","provider":"acu-runtime","model":"acu-auto"}`,
		`{"agent":"codex","provider":"deleted","model":"acu-auto"}`,
		`{"agent":"codex","provider":"acu-runtime","model":"not-enabled"}`,
	} {
		host, _ := testServer(t, http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			if request.Method != "GET" || request.URL.Path != "/api/state" {
				t.Errorf("invalid selection triggered a write: %s", request.URL.Path)
			}
			io.WriteString(response, `{"agents":[]}`)
		}))
		if response := setupRequest(host, body); response.Code != 400 {
			t.Fatalf("invalid selection accepted: %s", response.Body)
		}
	}
}

func TestAgentSetupUsesExactNativeModelAndPreservesOtherSettings(t *testing.T) {
	testNativeDesktopSetup(t)
}

func TestCodexUnavailableVsMissingSource(t *testing.T) {
	for _, test := range []struct{ agents, reason string }{
		{`[]`, "尚未检测到 Codex"},
		{`[{"id":"codex","cliMissing":true}]`, "尚未检测到 Codex"},
		{`[{"id":"codex","fields":[{"key":"model","options":[{"ref":"other/gpt-6.3-astra","value":"other/gpt-6.3-astra"}]}]}]`, "没有所选来源"},
	} {
		host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" || r.URL.Path != "/api/state" {
				t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			}
			fmt.Fprintf(w, `{"agents":%s}`, test.agents)
		}))
		result := setupRequest(host, `{"agent":"codex","provider":"acu-runtime","model":"gpt-6.3-astra"}`)
		if result.Code != http.StatusBadRequest || !strings.Contains(result.Body.String(), test.reason) {
			t.Errorf("%s: %d %s", test.agents, result.Code, result.Body)
		}
	}
}

func TestNativeWriteErrorIsReturnedWithoutPollingOrReplaying(t *testing.T) {
	writes := 0
	host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/agents/connect/workbuddy":
			writes++
			http.Error(w, "fixture lost acknowledgement", 502)
		default:
			t.Errorf("unexpected preflight or recovery %s", r.URL.Path)
		}
	}))
	response := setupRequest(host, `{"agent":"workbuddy","provider":"acu-runtime"}`)
	if response.Code != 400 || writes != 1 || !strings.Contains(response.Body.String(), "HTTP 502") {
		t.Fatalf("status=%d writes=%d", response.Code, writes)
	}
}

func testNativeDesktopSetup(t *testing.T) {
	for _, current := range []struct {
		name, agent                                    string
		wired, auxiliary, unsupported, failed, ignored bool
	}{
		{name: "main", agent: "codex"},
		{name: "auxiliary", agent: "claude", auxiliary: true},
		{name: "existing", agent: "codex", wired: true},
		{name: "workbuddy", agent: "workbuddy"},
		{name: "existing-workbuddy", agent: "workbuddy", wired: true},
		{name: "unsupported-model", agent: "hermes", unsupported: true},
		{name: "partial-failure", agent: "codex", failed: true},
		{name: "ignored-model-write", agent: "codex", ignored: true},
	} {
		t.Run(current.name, func(t *testing.T) {
			wired := current.wired
			selected := "other-provider/native-model"
			var writes []map[string]string
			var connects int
			fields := []setupField{{Key: "model", Options: []setupOption{{Value: "exact-native-model", Ref: "acu-runtime/acu-auto"}, {Value: "other-native", Ref: "other/acu-auto"}}}, {Key: "subagent_model", Options: []setupOption{{Value: "exact-native-aux", Ref: "acu-runtime/acu-auto"}}}}
			if current.agent == "workbuddy" || current.unsupported {
				fields = nil
			}
			host, _ := testServer(t, http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
				switch request.URL.Path {
				case "/api/providers":
					t.Error("basic setup rechecked the provider registry")
					io.WriteString(response, setupProviders)
					return
				case "/api/provider/key":
					io.WriteString(response, `{"key":"fixture-secret"}`)
					return
				case "/api/provider/models":
					t.Error("basic setup must not depend on refreshing a remote catalog")
					response.WriteHeader(503)
					return
				case "/api/agents/connect/" + current.agent:
					connects++
					wired = true
				case "/api/set":
					var input map[string]string
					json.NewDecoder(request.Body).Decode(&input)
					writes = append(writes, input)
					if current.failed {
						response.WriteHeader(500)
						return
					}
					if input["field"] == "model" && !current.ignored {
						wired = true
						selected = input["value"]
					}
					for index := range fields {
						if fields[index].Key == input["field"] && !current.ignored {
							fields[index].Value = input["value"]
						}
					}
				case "/api/state":
				default:
					t.Errorf("unexpected Agent request: %s", request.URL.Path)
				}
				for index := range fields {
					if fields[index].Key == "model" {
						fields[index].Value = selected
					}
				}
				json.NewEncoder(response).Encode(map[string]any{"agents": []setupAgent{{ID: current.agent, Wired: wired, Fields: fields}}})
			}))
			host.desktop = true

			host.cloudTransport = modelProbe(t, 200)
			body, _ := json.Marshal(map[string]any{"agent": current.agent, "provider": "acu-runtime", "model": "acu-auto", "auxiliary": current.auxiliary})
			response := setupRequest(host, string(body))
			if current.unsupported {
				if response.Code != 400 || len(writes) != 0 || connects != 0 {
					t.Fatalf("preflight failure changed Agent: %s, writes %v", response.Body, writes)
				}
				return
			}
			if current.failed || current.ignored {
				if response.Code < 400 {
					t.Fatalf("partial write was claimed successful: %s", response.Body)
				}
				return
			}
			if response.Code != 200 || strings.Contains(response.Body.String(), "fixture-secret") {
				t.Fatalf("setup failed or leaked key: %s", response.Body)
			}
			if (connects == 1) != (current.agent == "workbuddy") || connects > 1 {
				t.Fatalf("unexpected reconnect count: %d", connects)
			}
			expected := 1
			if current.auxiliary {
				if len(writes) != 1 || rolesRequest(host, string(body)).Code != http.StatusOK {
					t.Fatal("optional roles were not isolated from base setup")
				}
				expected++
			}
			if current.agent == "workbuddy" {
				expected = 0
			}
			if len(writes) != expected {
				t.Fatalf("unexpected field writes: %+v", writes)
			}
			for _, write := range writes {
				if write["agent"] != current.agent || write["field"] == "model" && write["value"] != "exact-native-model" || write["field"] == "subagent_model" && write["value"] != "exact-native-aux" {
					t.Fatalf("did not use the selected provider's native option: %+v", write)
				}
			}
		})
	}
}

func TestSetupMigrationsAreScopedToAvailableACURoles(t *testing.T) {
	fields := []setupField{{Key: "opus", Value: "old", Options: []setupOption{{Value: "old", Ref: "acu-runtime/claude-opus-4-8"}, {Value: "latest", Ref: "acu-runtime/claude-opus-5-5"}}}}
	available := map[string]bool{"claude-opus-5-5": true}
	changes, err := setupMigrations(fields, "acu-runtime", map[string]string{"opus": "claude-opus-5-5"}, available)
	if err != nil || len(changes) != 1 || changes[0] != (codexFieldChange{"opus", "latest"}) {
		t.Fatalf("migration did not use native successor option: %+v %v", changes, err)
	}
	for _, requested := range []map[string]string{{"opus": "absent"}, {"login": "claude-opus-5-5"}, {"missing": "claude-opus-5-5"}} {
		if _, err := setupMigrations(fields, "acu-runtime", requested, available); err == nil {
			t.Fatalf("accepted invalid migration: %v", requested)
		}
	}
	fields[0].Options[0].Ref = "other/claude-opus-4-8"
	if _, err := setupMigrations(fields, "acu-runtime", map[string]string{"opus": "claude-opus-5-5"}, available); err == nil {
		t.Fatal("rewrote a different provider's role")
	}
}

func TestPreservedSetupMigratesAuxiliaryWithoutReplacingMain(t *testing.T) {
	for _, ignored := range []bool{false, true} {
		t.Run(fmt.Sprint(ignored), func(t *testing.T) {
			fields := []setupField{{Key: "model", Value: "native/main"}, {Key: "opus", Value: "old", Options: []setupOption{{Value: "old", Ref: "acu-runtime/old"}, {Value: "new", Ref: "acu-runtime/acu-auto"}}}}
			writes := 0
			host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/providers":
					io.WriteString(w, setupProviders)
					return
				case "/api/provider/models":
					io.WriteString(w, `{}`)
					return
				case "/api/set":
					var input map[string]string
					json.NewDecoder(r.Body).Decode(&input)
					writes++
					if input["field"] != "opus" || input["value"] != "new" {
						t.Errorf("unexpected write: %v", input)
					}
					if !ignored {
						fields[1].Value = "new"
					}
				case "/api/state":
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
				}
				json.NewEncoder(w).Encode(map[string]any{"agents": []setupAgent{{ID: "claude", Wired: true, Fields: fields}}})
			}))
			response := rolesRequest(host, `{"agent":"claude","provider":"acu-runtime","model":"acu-auto","preserve":true,"migrations":{"opus":"acu-auto"}}`)
			if response.Code != 200 || strings.Contains(response.Body.String(), `"auxiliaryPending":true`) != ignored || writes != 1 || fields[0].Value != "native/main" {
				t.Fatalf("migration/readback failure: %d %s", response.Code, response.Body)
			}
		})
	}
}

func TestAgentSetupPreserveDoesNotRewriteConnectedModel(t *testing.T) {
	var writes int
	host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/providers":
			io.WriteString(w, setupProviders)
		case "/api/provider/key":
			io.WriteString(w, `{"key":"fixture-secret"}`)
		case "/api/provider/models":
			io.WriteString(w, `{}`)
		case "/api/state":
			io.WriteString(w, `{"agents":[{"id":"codex","wired":true,"fields":[{"key":"model","value":"other/custom-model"}]}]}`)
		default:
			writes++
			io.WriteString(w, `{}`)
		}
	}))
	host.cloudTransport = modelProbe(t, 200)
	response := setupRequest(host, `{"agent":"codex","provider":"acu-runtime","model":"acu-auto","preserve":true}`)
	if response.Code != 200 || writes != 0 {
		t.Fatalf("replaced connected model: %d %d", response.Code, writes)
	}
	if !strings.Contains(response.Body.String(), "other/custom-model") {
		t.Fatal("lost existing choice")
	}
}

func TestPreservedCodexUsesNativeRepairResultWithoutPolling(t *testing.T) {
	reads, repairs := 0, 0
	host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/agents/reapply/codex":
			repairs++
		case "/api/state":
			reads++
		default:
			t.Errorf("unexpected model/config mutation: %s", r.URL.Path)
		}
		drift := "null"
		if repairs == 0 {
			drift = `{"kind":"unwired","field":"model","detail":"private native path"}`
		}
		fmt.Fprintf(w, `{"agents":[{"id":"codex","wired":true,"drift":%s,"fields":[{"key":"model","value":"other/custom-model","options":[{"value":"other/custom-model","ref":"other/custom-model"}]}]}]}`, drift)
	}))
	input := `{"agent":"codex","provider":"acu-runtime","preserve":true}`
	for i := 1; i <= 2; i++ {
		response := setupRequest(host, input)
		if response.Code != http.StatusOK || repairs != 1 || reads != i || !strings.Contains(response.Body.String(), `"value":"other/custom-model"`) {
			t.Fatalf("click %d: status=%d reads=%d repairs=%d: %s", i, response.Code, reads, repairs, response.Body)
		}
	}
}

func TestPreservedCodexDoesNotOverwriteExternalModelChoice(t *testing.T) {
	host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/state":
			io.WriteString(w, `{"agents":[{"id":"codex","wired":true,"drift":{"kind":"replaced","want":"old/model"},"fields":[{"key":"model","value":"native-current","options":[{"value":"acu-runtime/acu-auto","ref":"acu-runtime/acu-auto"}]}]}]}`)
		default:
			t.Errorf("unexpected mutation: %s", r.URL.Path)
		}
	}))
	r := setupRequest(host, `{"agent":"codex","provider":"acu-runtime","model":"acu-auto","preserve":true}`)
	if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"kind":"replaced"`) || !strings.Contains(r.Body.String(), `"value":"native-current"`) {
		t.Fatalf("native choice or diagnostic was not retained: %d %s", r.Code, r.Body)
	}
}

func TestPreservedCodexPassesNativeRefreshHintWithoutWaiting(t *testing.T) {
	reads := 0
	host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/state" {
			t.Errorf("interrupted the running app with %s %s", r.Method, r.URL.Path)
		}
		reads++
		io.WriteString(w, `{"agents":[{"id":"codex","wired":true,"staleCopies":[{"kind":"app"}],"fields":[{"key":"model","value":"native-current"}]}]}`)
	}))
	r := setupRequest(host, `{"agent":"codex","provider":"acu-runtime","preserve":true}`)
	if r.Code != http.StatusOK || reads != 1 || !strings.Contains(r.Body.String(), `"staleCopies":[{"kind":"app"}]`) {
		t.Fatalf("native refresh hint was lost or blocked: HTTP %d, reads=%d", r.Code, reads)
	}
}

func TestCodexSetupUsesSelectionInNativeWriteResponse(t *testing.T) {
	for _, converges := range []bool{false, true} {
		t.Run(fmt.Sprint(converges), func(t *testing.T) {
			reads, writes := 0, 0
			host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/state":
					reads++
				case "/api/set":
					writes++
					if converges {
						io.WriteString(w, `{"agents":[{"id":"codex","wired":true,"drift":{"kind":"bypassed"},"fields":[{"key":"model","value":"acu-runtime/acu-auto"}]}]}`)
						return
					}
				default:
					t.Errorf("unexpected native request: %s", r.URL.Path)
				}
				io.WriteString(w, `{"agents":[{"id":"codex","wired":true,"drift":{"kind":"unwired","field":"model"},"fields":[{"key":"model","value":"native-current","options":[{"value":"acu-runtime/acu-auto","ref":"acu-runtime/acu-auto"}]}]}]}`)
			}))
			r := setupRequest(host, `{"agent":"codex","provider":"acu-runtime","model":"acu-auto"}`)
			want := http.StatusConflict
			if converges {
				want = http.StatusOK
			}
			if r.Code != want || reads != 1 || writes != 1 {
				t.Fatalf("status=%d reads=%d writes=%d: %s", r.Code, reads, writes, r.Body)
			}
		})
	}
}

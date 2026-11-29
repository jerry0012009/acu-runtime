package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestExistingMagpieNativeUpdateDoesNotOwnOrBlockGateway(t *testing.T) {
	for _, scenario := range []string{"updated", "unsupported", "disabled", "busy"} {
		t.Run(scenario, func(t *testing.T) {
			installs := 0
			host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/settings":
					_ = json.NewEncoder(w).Encode(map[string]bool{"noAutoUpdate": scenario == "disabled"})
				case "/api/update":
					if scenario == "unsupported" {
						http.NotFound(w, r)
					} else if installs == 0 {
						io.WriteString(w, `{"current":"0.1.4200","state":"ready"}`)
					} else if scenario == "busy" {
						io.WriteString(w, `{"current":"0.1.4200","state":"ready","gaveUp":true}`)
					} else {
						io.WriteString(w, `{"current":"0.1.5066","state":"latest"}`)
					}
				case "/api/update/install":
					installs++
					var input struct{ When string }
					_ = json.NewDecoder(r.Body).Decode(&input)
					if input.When == "now" {
						t.Error("Runtime forced a restart")
					}
					w.WriteHeader(204)
				case "/api/agents/connect/workbuddy":
					io.WriteString(w, `{"agents":[{"id":"workbuddy","wired":true}]}`)
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
				}
			}))
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			host.kernel.updateExistingMagpie(ctx, kernelVersion, time.Millisecond)
			want := "manual"
			if scenario == "updated" {
				want = ""
			}
			if host.kernel.externalUpdate != want || host.kernel.process != nil ||
				(installs == 1) != (scenario == "updated" || scenario == "busy") {
				t.Fatalf("state=%q installs=%d", host.kernel.externalUpdate, installs)
			}
			if w := setupRequest(host, `{"agent":"workbuddy","provider":"acu-runtime"}`); w.Code != 200 {
				t.Fatalf("update outcome blocked connect: %s", w.Body)
			}
		})
	}
}

func TestDesktopNativeCodexActionsReachMagpie(t *testing.T) {
	for _, path := range []string{"/api/set", "/api/agents/disconnect/codex", "/api/agents/reapply/codex", "/api/agents/restart/codex", "/api/agent-models/codex"} {
		t.Run(path, func(t *testing.T) {
			host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != path || r.Method != "POST" {
					t.Errorf("wrong mutation: %s %s", r.Method, r.URL.Path)
				}
				io.WriteString(w, `{"native":true}`)
			}))
			host.desktop = true
			w := httptest.NewRecorder()
			host.proxy(w, httptest.NewRequest("POST", "/kernel"+path, nil))
			if w.Code != 200 || w.Body.String() != `{"native":true}` {
				t.Fatalf("native action intercepted: %d %s", w.Code, w.Body)
			}
		})
	}
}

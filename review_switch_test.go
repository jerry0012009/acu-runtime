package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestReviewSwitchPreservesExistingRuntimeKey(t *testing.T) {
	const oldKey = "fixture-existing-key"
	const newKey = "fixture-new-account-key"
	activeKey := oldKey
	providerWrites := 0
	host, _ := testServer(t, http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/api/provider/list":
			io.WriteString(response, `{"models":[{"id":"acu-auto"}]}`)
		case "/api/provider/save":
			var provider struct{ Key string }
			if err := json.NewDecoder(request.Body).Decode(&provider); err != nil {
				t.Error(err)
			}
			providerWrites++
			activeKey = provider.Key
			io.WriteString(response, `{}`)
		default:
			io.WriteString(response, `{"providers":[{"id":"acu-runtime","chat":"https://acu.best/v1","key":{"set":true}}]}`)
		}
	}))
	host.desktop, host.loginRequests = true, make(chan loginTicket, 1)
	host.account.view = accountView{LoggedIn: true, Username: "fixture-old"}
	host.cloudTransport = accountTransport(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/api/user/self":
			return cloudFixture(`{"success":true,"data":{"id":42,"username":"fixture-new"}}`), nil
		case "/api/token/":
			return cloudFixture(`{"success":true,"data":{"total":1,"items":[{"id":7,"status":1,"unlimited_quota":true}]}}`), nil
		case "/api/token/7/key":
			return cloudFixture(`{"success":true,"data":{"key":"` + newKey + `"}}`), nil
		default:
			t.Errorf("unexpected cloud request: %s", request.URL.Path)
			return cloudFixture(`{}`), nil
		}
	})
	request := httptest.NewRequest(http.MethodPost, "http://"+host.host+"/runtime/account/login", strings.NewReader(`{"site":"acucompute.com","switchAccount":true}`))
	request.Header.Set("X-ACU-Token", host.token)
	response := httptest.NewRecorder()
	host.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatal(response.Body)
	}
	ticket := <-host.loginRequests
	if !ticket.Switch {
		t.Fatal("switch flag missing")
	}
	message, err := json.Marshal(map[string]any{"type": "acu-account-login", "state": ticket.State, "accessToken": "fixture-new-session", "expiresAt": time.Now().Add(time.Minute).Unix(), "sessionId": "fixture-new"})
	if err != nil {
		t.Fatal(err)
	}
	if err := host.completeAccountLogin(context.Background(), "acu-login-"+ticket.State, ticket.Site, ticket.Site, string(message)); err != nil {
		t.Fatal(err)
	}
	if username := host.account.snapshot().Username; username != "fixture-new" {
		t.Fatalf("expected new username, got %s", username)
	}
	if activeKey != oldKey || providerWrites != 0 {
		t.Fatalf("switch login changed the existing Runtime key: new key active %t, provider writes %d", activeKey == newKey, providerWrites)
	}
	request = httptest.NewRequest(http.MethodPost, "http://"+host.host+"/runtime/connection", strings.NewReader(`{"id":7}`))
	request.Header.Set("X-ACU-Token", host.token)
	response = httptest.NewRecorder()
	host.ServeHTTP(response, request)
	if response.Code != http.StatusOK || activeKey != newKey || providerWrites != 1 || host.account.snapshot().Selected != 7 {
		t.Fatalf("explicit Key selection was not applied once: status %d, selected %d, writes %d", response.Code, host.account.snapshot().Selected, providerWrites)
	}
}

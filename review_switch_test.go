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

func TestReviewSwitchAutomaticallyAppliesDefaultKey(t *testing.T) {
	const newKey = "fixture-new-account-key"
	activeKey := "fixture-existing-key"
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
			return cloudFixture(`{"success":true,"data":{"total":2,"items":[{"id":9,"name":"Other","status":1,"unlimited_quota":true},{"id":7,"name":"Default API Key","status":1,"unlimited_quota":true}]}}`), nil
		case "/api/token/9/key":
			return cloudFixture(`{"success":true,"data":{"key":"fixture-other"}}`), nil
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
	if activeKey != newKey || providerWrites != 1 || host.account.snapshot().Selected != 7 {
		t.Fatalf("switch login did not apply the default Key once: selected %d, writes %d", host.account.snapshot().Selected, providerWrites)
	}
	if err := host.useAccountKey(context.Background(), 9); err != nil || activeKey != "fixture-other" || providerWrites != 2 || host.account.snapshot().Selected != 9 {
		t.Fatal("manual selection must supersede the default")
	}
}

func TestTapnowEditBoundModel(t *testing.T) {
	host, msg := pairedHostModels(t, `[{"id":"gpt-6.1-sol","on":true},{"id":"gpt-6.3-astra","on":true}]`)
	first := managedReply(t, host, msg, true)
	msg.Grant, msg.Action = first.Grant, "commit"
	managedReply(t, host, msg, true)
	msg.Action, msg.Model = "pair", "unavailable"
	managedReply(t, host, msg, false)
	msg.Model = "gpt-6.1-sol"
	host.account.userID++
	managedReply(t, host, msg, false)
	host.account.userID--
	second := managedReply(t, host, msg, true)
	if second.Settings.Model != msg.Model || second.Grant == first.Grant {
		t.Fatal("edit not applied")
	}
	msg.Action, msg.Grant, msg.Model = "commit", second.Grant, ""
	managedReply(t, host, msg, true)
	msg.Action = "restore"
	if managedReply(t, host, msg, true).Settings.Model != "gpt-6.1-sol" {
		t.Fatal("edit lost")
	}
	msg.Grant = first.Grant
	managedReply(t, host, msg, false)
}

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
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

func TestReviewSwitchWaitsForOldSaveThenDisablesOldKeyWhenNewAccountHasNoKey(t *testing.T) {
	saveStarted, releaseSave := make(chan struct{}), make(chan struct{})
	var once sync.Once
	var mu sync.Mutex
	activeKey, providerOff := "fixture-account-a-key-1", false
	host, _ := testServer(t, http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/api/providers":
			mu.Lock()
			off := providerOff
			mu.Unlock()
			fmt.Fprintf(response, `{"providers":[{"id":"acu-runtime","chat":"https://acu.best/v1","off":%t,"key":{"set":true},"models":[{"id":"model-a","on":true}]}]}`, off)
		case "/api/provider/list":
			io.WriteString(response, `{"models":[{"id":"model-a2"}]}`)
		case "/api/provider/save":
			var provider struct {
				Key string `json:"key"`
			}
			if err := json.NewDecoder(request.Body).Decode(&provider); err != nil {
				t.Error(err)
			}
			once.Do(func() { close(saveStarted) })
			<-releaseSave
			mu.Lock()
			activeKey = provider.Key
			mu.Unlock()
			io.WriteString(response, `{}`)
		case "/api/provider/models":
			io.WriteString(response, `{}`)
		case "/api/provider/off":
			mu.Lock()
			providerOff = true
			mu.Unlock()
			io.WriteString(response, `{}`)
		default:
			t.Errorf("unexpected kernel request %s", request.URL.Path)
			http.NotFound(response, request)
		}
	}))
	host.desktop, host.loginRequests = true, make(chan loginTicket, 1)
	host.account.view = accountView{LoggedIn: true, Username: "fixture-a", Site: "https://acu.best", Selected: 1,
		Keys: []accountKey{{ID: 1, Available: true}, {ID: 2, Available: true}}}
	host.account.userID, host.account.expires = 41, time.Now().Add(time.Hour).Unix()
	host.account.session = loginTicket{State: "account-a"}
	host.account.bearer, host.account.sessionID = "fixture-a-token", "fixture-a-session"
	host.cloudTransport = accountTransport(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/api/token/2/key":
			return cloudFixture(`{"success":true,"data":{"key":"fixture-account-a-key-2"}}`), nil
		case "/api/user/self":
			return cloudFixture(`{"success":true,"data":{"id":42,"username":"fixture-b"}}`), nil
		case "/api/token/":
			return cloudFixture(`{"success":true,"data":{"total":0,"items":[]}}`), nil
		default:
			t.Errorf("unexpected cloud request %s", request.URL.Path)
			return cloudFixture(`{}`), nil
		}
	})
	oldSave := make(chan error, 1)
	go func() { oldSave <- host.useAccountKey(context.Background(), 2) }()
	<-saveStarted

	begin := httptest.NewRequest(http.MethodPost, "http://"+host.host+"/runtime/account/login", strings.NewReader(`{"site":"acu.best","switchAccount":true}`))
	begin.Header.Set("X-ACU-Token", host.token)
	beginResponse := httptest.NewRecorder()
	host.ServeHTTP(beginResponse, begin)
	if beginResponse.Code != http.StatusOK {
		t.Fatal(beginResponse.Body)
	}
	ticket := <-host.loginRequests
	message, _ := json.Marshal(map[string]any{"type": "acu-account-login", "state": ticket.State, "accessToken": "fixture-b-token",
		"expiresAt": time.Now().Add(time.Hour).Unix(), "sessionId": "fixture-b-session"})
	completed := make(chan error, 1)
	go func() {
		completed <- host.completeAccountLogin(context.Background(), "acu-login-"+ticket.State, ticket.Site, ticket.Site, string(message))
	}()
	select {
	case err := <-completed:
		t.Fatalf("new account became active before the old provider save finished: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(releaseSave)
	if err := <-oldSave; err == nil {
		t.Fatal("old key operation must report that its account became stale")
	}
	if err := <-completed; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	key, off := activeKey, providerOff
	mu.Unlock()
	view := host.account.snapshot()
	if view.Username != "fixture-b" || view.Selected != 0 || !view.KeyRequired || !off || key != "fixture-account-a-key-2" {
		t.Fatalf("stale key must be inactive and new account remain key-required: key=%q off=%t view=%+v", key, off, view)
	}
}

func TestReviewSwitchPartialProviderSaveStaysKeyRequiredAcrossRestore(t *testing.T) {
	host, _ := testServer(t, http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/api/providers":
			io.WriteString(response, `{"providers":[{"id":"acu-runtime","chat":"https://acu.best/v1","key":{"set":true},"models":[{"id":"old-model","on":true}]}]}`)
		case "/api/provider/list":
			io.WriteString(response, `{"models":[{"id":"new-model"}]}`)
		case "/api/provider/save":
			io.WriteString(response, `{}`)
		case "/api/provider/models":
			http.Error(response, "isolated refresh failure", http.StatusInternalServerError)
		default:
			t.Errorf("unexpected kernel request %s", request.URL.Path)
			http.NotFound(response, request)
		}
	}))
	host.accountFile = filepath.Join(t.TempDir(), "account.json")
	host.account.view = accountView{LoggedIn: true, Username: "fixture-b", Site: "https://acu.best", Keys: []accountKey{{ID: 7, Available: true}}, KeyRequired: true}
	host.account.userID, host.account.expires = 42, time.Now().Add(time.Hour).Unix()
	host.account.session = loginTicket{State: "account-b"}
	host.account.bearer, host.account.sessionID = "fixture-b-token", "fixture-b-session"
	host.cloudTransport = accountTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path != "/api/token/7/key" {
			t.Errorf("unexpected cloud request %s", request.URL.Path)
		}
		return cloudFixture(`{"success":true,"data":{"key":"fixture-account-b-key"}}`), nil
	})
	if err := host.useAccountKey(context.Background(), 7); err == nil {
		t.Fatal("model refresh failure must be reported")
	}
	view := host.account.snapshot()
	if view.Selected != 7 || !view.KeyRequired || view.ConnectingKey || view.Error == "" {
		t.Fatalf("partial provider save must remain explicitly pending: %+v", view)
	}
	restored := &server{accountFile: host.accountFile, loginRequests: make(chan loginTicket, 1)}
	restored.desktop = true
	restored.kernel = host.kernel
	restored.cloudTransport = host.cloudTransport
	restored.cloudTransport = accountTransport(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/api/user/self":
			return cloudFixture(`{"success":true,"data":{"id":42,"username":"fixture-b"}}`), nil
		case "/api/token/":
			return cloudFixture(`{"success":true,"data":{"total":1,"items":[{"id":7,"name":"Default API Key","status":1,"unlimited_quota":true}]}}`), nil
		default:
			t.Errorf("unexpected restore cloud request %s", request.URL.Path)
			return cloudFixture(`{}`), nil
		}
	})
	restored.restoreAccount()
	if !restored.account.view.KeyRequired || restored.account.view.Selected != 7 {
		t.Fatalf("restore lost the required-key state: %+v", restored.account.view)
	}
	ticket := <-restored.loginRequests
	message, _ := json.Marshal(map[string]any{"type": "acu-account-login", "state": ticket.State, "accessToken": "fixture-b-token",
		"expiresAt": time.Now().Add(time.Hour).Unix(), "sessionId": "fixture-b-session"})
	if err := restored.completeAccountLogin(context.Background(), "acu-login-"+ticket.State, ticket.Site, ticket.Site, string(message)); err != nil {
		t.Fatal(err)
	}
	if !restored.account.snapshot().KeyRequired || restored.account.snapshot().Selected != 7 {
		t.Fatalf("successful browser restore cleared required-key state: %+v", restored.account.snapshot())
	}
}

func TestReviewSwitchIsNotCompletedWhenOldProviderCannotBeDisabled(t *testing.T) {
	host, _ := testServer(t, http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/api/providers":
			io.WriteString(response, `{"providers":[{"id":"acu-runtime","chat":"https://acu.best/v1","key":{"set":true}}]}`)
		case "/api/provider/off":
			http.Error(response, "isolated disable failure", http.StatusInternalServerError)
		default:
			t.Errorf("unexpected kernel request %s", request.URL.Path)
			http.NotFound(response, request)
		}
	}))
	host.desktop, host.loginRequests = true, make(chan loginTicket, 1)
	host.account.view = accountView{LoggedIn: true, Username: "fixture-a", Site: "https://acu.best", Selected: 3, Keys: []accountKey{{ID: 3, Available: true}}}
	host.account.userID, host.account.expires, host.account.sessionID = 41, time.Now().Add(time.Hour).Unix(), "fixture-a-session"
	host.account.session, host.account.bearer = loginTicket{State: "account-a"}, "fixture-a-token"
	host.cloudTransport = accountTransport(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/api/user/self":
			return cloudFixture(`{"success":true,"data":{"id":42,"username":"fixture-b"}}`), nil
		case "/api/token/":
			return cloudFixture(`{"success":true,"data":{"total":0,"items":[]}}`), nil
		default:
			t.Errorf("unexpected cloud request %s", request.URL.Path)
			return cloudFixture(`{}`), nil
		}
	})
	begin := httptest.NewRequest(http.MethodPost, "http://"+host.host+"/runtime/account/login", strings.NewReader(`{"site":"acu.best","switchAccount":true}`))
	begin.Header.Set("X-ACU-Token", host.token)
	response := httptest.NewRecorder()
	host.ServeHTTP(response, begin)
	if response.Code != http.StatusOK {
		t.Fatal(response.Body)
	}
	ticket := <-host.loginRequests
	message, _ := json.Marshal(map[string]any{"type": "acu-account-login", "state": ticket.State, "accessToken": "fixture-b-token",
		"expiresAt": time.Now().Add(time.Hour).Unix(), "sessionId": "fixture-b-session"})
	if err := host.completeAccountLogin(context.Background(), "acu-login-"+ticket.State, ticket.Site, ticket.Site, string(message)); err == nil {
		t.Fatal("failed old-provider disable must reject account switch")
	}
	view := host.account.snapshot()
	if view.Username != "fixture-a" || view.Selected != 3 || !view.LoggedIn || host.account.userID != 41 || host.account.session.State != "account-a" {
		t.Fatalf("failed switch changed Runtime account: view=%+v id=%d session=%s", view, host.account.userID, host.account.session.State)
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

func TestTapnowOwnerStaysPendingUntilRequiredKeyIsConsistent(t *testing.T) {
	host, _ := pairedHostModels(t, `[]`)
	host.account.view.Selected = 7
	host.account.view.KeyRequired = true
	if owner := host.tapnowOwner(); owner != "pending" {
		t.Fatalf("TapNow accepted a partially applied account Key: %q", owner)
	}
}

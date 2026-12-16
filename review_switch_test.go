package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func reviewSwitchRevocation(t *testing.T, request *http.Request, site, bearer, sid string) *http.Response {
	t.Helper()
	if request.Method != http.MethodPost || request.URL.String() != site+"/api/user/auth/logout" ||
		request.Header.Get("Origin") != site || request.Header.Get("Authorization") != "Bearer "+bearer ||
		request.Header.Get("X-Auth-Session") != sid || request.Header.Get("Cookie") != "" {
		t.Error("switch did not revoke the expected old session")
		return cloudFixture(`{"success":false}`)
	}
	return cloudFixture(fmt.Sprintf(`{"success":true,"data":{"revoked_sid":%q}}`, sid))
}

func confirmReviewSwitch(t *testing.T, host *server, ctx context.Context, ticket loginTicket) {
	t.Helper()
	if err := host.revokeAccountForSwitch(ctx, "acu-login-"+ticket.State, ticket.Site, ticket.Site, fmt.Sprintf(`{"state":%q}`, ticket.State)); err != nil {
		t.Fatalf("confirm old-session revocation: %v", err)
	}
}

func TestReviewSwitchAutomaticallyAppliesDefaultKey(t *testing.T) {
	for _, scenario := range []struct {
		name       string
		secondName string
		selected   int
	}{
		{"named default takes priority", "Default API Key", 7},
		{"first available when no named default", "Another Key", 9},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			testReviewSwitchAutomaticKey(t, scenario.secondName, scenario.selected)
		})
	}
}

func testReviewSwitchAutomaticKey(t *testing.T, secondName string, selected int) {
	const newKey = "fixture-new-account-key"
	const site = "https://console.acucompute.com"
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
	host.tapnow.root = t.TempDir()
	host.account.view = accountView{LoggedIn: true, Username: "fixture-old", Site: site}
	host.account.session = loginTicket{State: "old-window", Site: site}
	host.account.userID, host.account.bearer, host.account.sessionID = 41, "fixture-old-token", "fixture-old-sid"
	host.account.expires = time.Now().Add(time.Hour).Unix()
	host.cloudTransport = accountTransport(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/api/user/auth/logout":
			return reviewSwitchRevocation(t, request, site, "fixture-old-token", "fixture-old-sid"), nil
		case "/api/user/self":
			return cloudFixture(`{"success":true,"data":{"id":42,"username":"fixture-new"}}`), nil
		case "/api/token/":
			return cloudFixture(fmt.Sprintf(`{"success":true,"data":{"total":2,"items":[{"id":9,"name":"Other","status":1,"unlimited_quota":true},{"id":7,"name":%q,"status":1,"unlimited_quota":true}]}}`, secondName)), nil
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
	confirmReviewSwitch(t, host, t.Context(), ticket)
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
	keyFor := map[int]string{7: newKey, 9: "fixture-other"}
	if activeKey != keyFor[selected] || providerWrites != 1 || host.account.snapshot().Selected != selected {
		t.Fatalf("switch login did not apply Key %d once: selected %d, writes %d", selected, host.account.snapshot().Selected, providerWrites)
	}
	manual := 7
	if selected == manual {
		manual = 9
	}
	if err := host.useAccountKey(t.Context(), manual); err != nil || activeKey != keyFor[manual] || providerWrites != 2 || host.account.snapshot().Selected != manual {
		t.Fatal("manual selection must supersede the default")
	}
}

func TestReviewSwitchWaitsForOldSaveThenDisablesOldKeyWhenNewAccountHasNoKey(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	saveStarted, releaseSave := make(chan struct{}), make(chan struct{})
	var saveOnce sync.Once
	release := sync.OnceFunc(func() { close(releaseSave) })
	defer release()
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
			saveOnce.Do(func() { close(saveStarted) })
			select {
			case <-releaseSave:
			case <-request.Context().Done():
				return
			}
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
	host.tapnow.root = t.TempDir()
	host.account.view = accountView{LoggedIn: true, Username: "fixture-a", Site: "https://acu.best", Selected: 1,
		Keys: []accountKey{{ID: 1, Available: true}, {ID: 2, Available: true}}}
	host.account.userID, host.account.expires = 41, time.Now().Add(time.Hour).Unix()
	host.account.session = loginTicket{State: "account-a"}
	host.account.bearer, host.account.sessionID = "fixture-a-token", "fixture-a-session"
	host.cloudTransport = accountTransport(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/api/user/auth/logout":
			if selected := host.account.snapshot().Selected; selected != 2 {
				t.Errorf("switch revoked the old account before its in-flight Key save completed: selected %d", selected)
			}
			return reviewSwitchRevocation(t, request, "https://acu.best", "fixture-a-token", "fixture-a-session"), nil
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
	go func() { oldSave <- host.useAccountKey(ctx, 2) }()
	select {
	case <-saveStarted:
	case err := <-oldSave:
		t.Fatalf("old Key operation ended before the provider save: %v", err)
	case <-ctx.Done():
		t.Fatal("old Key operation did not reach the provider save")
	}

	begin := httptest.NewRequestWithContext(ctx, http.MethodPost, "http://"+host.host+"/runtime/account/login", strings.NewReader(`{"site":"acu.best","switchAccount":true}`))
	begin.Header.Set("X-ACU-Token", host.token)
	beginResponse := httptest.NewRecorder()
	begun := make(chan struct{})
	go func() {
		host.ServeHTTP(beginResponse, begin)
		close(begun)
	}()
	select {
	case <-begun:
		t.Fatal("switch opened before the old provider save finished")
	case <-time.After(50 * time.Millisecond):
	}
	release()
	select {
	case err := <-oldSave:
		if err != nil {
			t.Fatalf("the serialized old Key save should finish before switching: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("old Key save did not finish")
	}
	select {
	case <-begun:
	case <-ctx.Done():
		t.Fatal("switch request did not finish after releasing the old provider save")
	}
	if beginResponse.Code != http.StatusOK {
		t.Fatal(beginResponse.Body)
	}
	var ticket loginTicket
	select {
	case ticket = <-host.loginRequests:
	case <-ctx.Done():
		t.Fatal("switch did not queue the login window")
	}
	confirmReviewSwitch(t, host, ctx, ticket)
	message, _ := json.Marshal(map[string]any{"type": "acu-account-login", "state": ticket.State, "accessToken": "fixture-b-token",
		"expiresAt": time.Now().Add(time.Hour).Unix(), "sessionId": "fixture-b-session"})
	if err := host.completeAccountLogin(ctx, "acu-login-"+ticket.State, ticket.Site, ticket.Site, string(message)); err != nil {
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
	t.Run("new account has no Key", func(t *testing.T) {
		testReviewSwitchDisableFailure(t, false)
	})
	t.Run("default Key failed to connect", func(t *testing.T) {
		testReviewSwitchDisableFailure(t, true)
	})
}

func testReviewSwitchDisableFailure(t *testing.T, hasDefault bool) {
	disableAttempts := 0
	host, _ := testServer(t, http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/api/providers":
			io.WriteString(response, `{"providers":[{"id":"acu-runtime","chat":"https://acu.best/v1","key":{"set":true}}]}`)
		case "/api/provider/off":
			disableAttempts++
			http.Error(response, "isolated disable failure", http.StatusInternalServerError)
		default:
			t.Errorf("unexpected kernel request %s", request.URL.Path)
			http.NotFound(response, request)
		}
	}))
	host.desktop, host.loginRequests = true, make(chan loginTicket, 1)
	host.tapnow.root = t.TempDir()
	host.accountFile = filepath.Join(t.TempDir(), "account.json")
	host.account.view = accountView{LoggedIn: true, Username: "fixture-a", Site: "https://acu.best", Selected: 3, Keys: []accountKey{{ID: 3, Available: true}}}
	host.account.userID, host.account.expires, host.account.sessionID = 41, time.Now().Add(time.Hour).Unix(), "fixture-a-session"
	host.account.session, host.account.bearer = loginTicket{State: "account-a"}, "fixture-a-token"
	host.rememberAccount()
	host.cloudTransport = accountTransport(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/api/user/auth/logout":
			return reviewSwitchRevocation(t, request, "https://acu.best", "fixture-a-token", "fixture-a-session"), nil
		case "/api/user/self":
			return cloudFixture(`{"success":true,"data":{"id":42,"username":"fixture-b"}}`), nil
		case "/api/token/":
			if hasDefault {
				return cloudFixture(`{"success":true,"data":{"total":1,"items":[{"id":7,"name":"Default API Key","status":1,"unlimited_quota":true}]}}`), nil
			}
			return cloudFixture(`{"success":true,"data":{"total":0,"items":[]}}`), nil
		case "/api/token/7/key":
			result := cloudFixture(`{"success":false}`)
			result.StatusCode = http.StatusServiceUnavailable
			return result, nil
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
	confirmReviewSwitch(t, host, t.Context(), ticket)
	message, _ := json.Marshal(map[string]any{"type": "acu-account-login", "state": ticket.State, "accessToken": "fixture-b-token",
		"expiresAt": time.Now().Add(time.Hour).Unix(), "sessionId": "fixture-b-session"})
	if err := host.completeAccountLogin(t.Context(), "acu-login-"+ticket.State, ticket.Site, ticket.Site, string(message)); err == nil || disableAttempts != 1 {
		t.Fatalf("the old-provider disable failure must reject account switch after actually attempting it: attempts=%d err=%v", disableAttempts, err)
	}
	view := host.account.snapshot()
	if view.LoggedIn || view.Pending || view.Selected != 0 || host.account.userID != 0 || host.account.bearer != "" || host.account.sessionID != "" {
		t.Fatalf("failed switch must leave the revoked account and the unconfirmed new account signed out: view=%+v", view)
	}
	if !strings.Contains(view.Error, "原账号已退出") {
		t.Fatalf("failure must report the revoked state of the old account: %s", view.Error)
	}
	if _, err := os.Stat(host.accountFile); !os.IsNotExist(err) {
		t.Fatalf("failed switch left auto-login metadata: %v", err)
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

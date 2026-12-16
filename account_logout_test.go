package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWorkbenchLogoutRevokesOnlyCurrentSession(t *testing.T) {
	host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("logout touched kernel data: %s %s", r.Method, r.URL.Path)
	}))
	dir := t.TempDir()
	host.accountFile = filepath.Join(dir, "account-session.json")
	for _, filename := range []string{"saved-keys.json", "history.json"} {
		if err := os.WriteFile(filepath.Join(dir, filename), []byte(filename), 0600); err != nil {
			t.Fatal(err)
		}
	}
	host.account.view = accountView{LoggedIn: true, Username: "fixture", Site: billingSite, Selected: 7}
	host.account.session = loginTicket{State: "local-old", Site: billingSite}
	host.account.userID, host.account.sessionID, host.account.bearer = 42, "current-sid", "current-access"
	host.account.expires = time.Now().Add(time.Hour).Unix()
	host.rememberAccount()

	sessions := map[string]bool{"current-sid": true, "other-account": true, "other-product": true}
	cloudCalls := 0
	host.cloudTransport = accountTransport(func(r *http.Request) (*http.Response, error) {
		cloudCalls++
		if r.Method != http.MethodPost || r.URL.String() != billingSite+"/api/user/auth/logout" || r.Header.Get("Origin") != billingSite || r.Header.Get("Authorization") != "Bearer current-access" || r.Header.Get("X-Auth-Session") != "current-sid" || r.Header.Get("Cookie") != "" {
			t.Fatalf("logout did not target the current session: %s %s", r.Method, r.URL)
		}
		switch cloudCalls {
		case 1:
			response := cloudFixture(`{"success":false}`)
			response.StatusCode = http.StatusServiceUnavailable
			return response, nil
		case 2:
			return cloudFixture(`{"success":true,"data":{"revoked_sid":"unexpected-sid"}}`), nil
		default:
			sessions["current-sid"] = false
			return cloudFixture(`{"success":true,"data":{"revoked_sid":"current-sid"}}`), nil
		}
	})
	post := func(identity string) int {
		r := httptest.NewRequest(http.MethodPost, "http://"+host.host+"/runtime/account/logout", nil)
		r.Header.Set("X-ACU-Token", host.token)
		r.Header.Set("X-ACU-Account-Identity", identity)
		w := httptest.NewRecorder()
		host.ServeHTTP(w, r)
		return w.Code
	}
	identity := host.account.snapshot().Identity
	if status := post("stale-identity"); status != http.StatusConflict || cloudCalls != 0 {
		t.Fatalf("stale confirmation made a cloud request: %d, %d", status, cloudCalls)
	}
	for _, failure := range []string{"network failure", "unexpected session in response"} {
		if status := post(identity); status != http.StatusConflict || !host.account.snapshot().LoggedIn || !sessions["current-sid"] {
			t.Fatalf("%s cleared the live session: %d", failure, status)
		}
		if _, err := os.Stat(host.accountFile); err != nil {
			t.Fatal(err)
		}
	}
	if status := post(identity); status != http.StatusOK || host.account.snapshot().LoggedIn || host.account.sessionActive("local-old") || host.account.bearer != "" || sessions["current-sid"] || !sessions["other-account"] || !sessions["other-product"] {
		t.Fatalf("successful logout did not clear only the active session: %d", status)
	}
	if _, err := os.Stat(host.accountFile); !os.IsNotExist(err) {
		t.Fatalf("logout retained restore metadata: %v", err)
	}
	for _, filename := range []string{"saved-keys.json", "history.json"} {
		content, err := os.ReadFile(filepath.Join(dir, filename))
		if err != nil || string(content) != filename {
			t.Fatalf("logout modified %s: %v", filename, err)
		}
	}
	preference := httptest.NewRequest(http.MethodGet, "http://"+host.host+"/runtime/preferences/profile", nil)
	preference.Header.Set("X-ACU-Token", host.token)
	response := httptest.NewRecorder()
	host.ServeHTTP(response, preference)
	if response.Code != http.StatusUnauthorized || cloudCalls != 3 {
		t.Fatal("logged-out Runtime could still authorize a preference request")
	}
}

func TestSwitchLogoutPreservesPendingLogin(t *testing.T) {
	host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{}`) }))
	host.account.view = accountView{LoggedIn: true, Site: billingSite}
	host.account.sessionID, host.account.bearer = "previous-sid", "previous-access"
	host.account.expires = time.Now().Add(time.Hour).Unix()
	host.account.session = loginTicket{State: "previous-window", Site: billingSite}
	host.account.userID = 42
	host.accountFile = filepath.Join(t.TempDir(), "account-session.json")
	host.rememberAccount()
	ticket := loginTicket{State: "switch-window", Switch: true, SwitchSessionID: "previous-sid", Site: billingSite, Expires: time.Now().Add(time.Minute)}
	host.account.ticket = ticket
	window, message := "acu-login-"+ticket.State, `{"state":"switch-window"}`
	var calls int
	host.cloudTransport = accountTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != http.MethodPost || r.URL.String() != billingSite+"/api/user/auth/logout" || r.Header.Get("Origin") != billingSite || r.Header.Get("Authorization") != "Bearer previous-access" || r.Header.Get("X-Auth-Session") != "previous-sid" || r.Header.Get("Cookie") != "" {
			t.Fatalf("switch did not use the authenticated, SID-scoped logout: %s %s", r.Method, r.URL)
		}
		switch calls {
		case 1:
			return cloudFixture(`{"success":true,"message":""}`), nil
		case 2:
			return cloudFixture(`{"success":true,"data":{"revoked_sid":"different-sid"}}`), nil
		default:
			return cloudFixture(`{"success":true,"data":{"revoked_sid":"previous-sid","cookie_cleared":false}}`), nil
		}
	})
	revoke := func(origin string) error {
		return host.revokeAccountForSwitch(context.Background(), window, origin, billingSite, message)
	}
	login := func(sid string) error {
		body, _ := json.Marshal(map[string]any{"type": "acu-account-login", "state": ticket.State, "accessToken": "fixture", "expiresAt": host.account.expires + 3600, "sessionId": sid})
		return host.completeAccountLogin(context.Background(), window, billingSite, billingSite, string(body))
	}
	if err := login("new-sid"); err == nil || calls != 0 {
		t.Fatal("login skipped confirmed revocation")
	}
	if err := revoke("https://other.example"); err == nil || !host.account.snapshot().LoggedIn || calls != 0 {
		t.Fatal("an untrusted logout changed the current account")
	}
	host.account.sessionID, host.account.ticket.SwitchSessionID = "", ""
	if err := revoke(billingSite); err == nil || calls != 0 || !host.account.snapshot().LoggedIn {
		t.Fatal("switch without an expected SID attempted logout")
	}
	host.account.sessionID, host.account.ticket.SwitchSessionID = ticket.SwitchSessionID, ticket.SwitchSessionID
	for _, failure := range []string{"no receipt", "wrong SID"} {
		if err := revoke(billingSite); err == nil || !host.account.snapshot().LoggedIn || !host.account.sessionActive("previous-window") || host.account.ticket.SwitchRevoked {
			t.Fatalf("%s cleared an active session or confirmed switch: %v", failure, err)
		}
		if _, err := os.Stat(host.accountFile); err != nil {
			t.Fatal(err)
		}
	}
	host.account.cancel(ticket.State)
	if err := revoke(billingSite); err == nil || calls != 2 || !host.account.snapshot().LoggedIn {
		t.Fatal("a cancelled switch revoked the previous session")
	}
	host.account.ticket = ticket
	if err := revoke(billingSite); err != nil {
		t.Fatal(err)
	}
	view := host.account.snapshot()
	if view.LoggedIn || !view.Pending || host.account.sessionActive("previous-window") {
		t.Fatalf("switch logout should clear the old account and keep the login window: %+v", view)
	}
	if _, err := os.Stat(host.accountFile); !os.IsNotExist(err) {
		t.Fatalf("switch retained revoked session's restore metadata: %v", err)
	}
	if err := revoke(billingSite); err != nil || calls != 3 {
		t.Fatalf("retry should reuse the expected SID's verified receipt without another request: %v", err)
	}
	if err := login("previous-sid"); err == nil || calls != 3 {
		t.Fatal("switch allowed the revoked SID to sign back in")
	}
	host.account.cancel(ticket.State)
	if view := host.account.snapshot(); view.LoggedIn || view.Pending {
		t.Fatalf("cancel after confirmed logout restored the old account: %+v", view)
	}
}

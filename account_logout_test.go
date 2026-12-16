package main

import (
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
	host.account.sessionID = "previous-sid"
	ticket := loginTicket{State: "switch-window", Switch: true, SwitchSessionID: "previous-sid", Site: billingSite, Expires: time.Now().Add(time.Minute)}
	host.account.ticket = ticket
	window, message := "acu-login-"+ticket.State, `{"state":"switch-window"}`
	if err := host.acknowledgeAccountSwitchLogout(window, "https://other.example", billingSite, message); err == nil || !host.account.snapshot().LoggedIn {
		t.Fatal("an untrusted logout changed the current account")
	}
	if err := host.acknowledgeAccountSwitchLogout(window, billingSite, billingSite, message); err != nil {
		t.Fatal(err)
	}
	view := host.account.snapshot()
	if view.LoggedIn || !view.Pending {
		t.Fatalf("switch logout should clear the old account and keep the login window: %+v", view)
	}
	host.account.cancel(ticket.State)
	if view := host.account.snapshot(); view.LoggedIn || view.Pending {
		t.Fatalf("cancel after confirmed logout restored the old account: %+v", view)
	}
}

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func pairedHost(t *testing.T) (*server, tapnowNativeMessage) {
	t.Helper()
	host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/providers":
			io.WriteString(w, `{"providers":[{"id":"acu-runtime","responses":"https://acu.best/v1","key":{"set":true},"models":[{"id":"acu-auto","on":true}]}]}`)
		case "/api/provider/key":
			io.WriteString(w, `{"key":"fixture-active-key"}`)
		default:
			t.Error("unexpected kernel call", r.URL.Path)
		}
	}))
	host.desktop = true
	host.tapnow.root = t.TempDir()
	host.tapnow.nativeToken = secret()
	host.account.view = accountView{LoggedIn: true, Site: "https://acu.best", Selected: 7, Keys: []accountKey{{ID: 7, Available: true}}}
	host.account.userID, host.account.bearer, host.account.expires = 1, "test", time.Now().Add(time.Hour).Unix()
	host.cloudTransport = accountTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/token/7/key":
			return cloudFixture(`{"data":{"key":"fixture-active-key"}}`), nil
		case "/v1/responses":
			if r.URL.Host != "acu.best" || r.Header.Get("Authorization") != "Bearer fixture-active-key" || r.Header.Get("X-ACU-Tapnow-Token") != "" {
				t.Error("bad upstream credentials")
			}
			return cloudFixture(`{"ok":true}`), nil
		default:
			t.Error("unexpected cloud request", r.URL.Path)
			return cloudFixture(`{}`), nil
		}
	})
	return host, tapnowNativeMessage{Action: "pair", Origin: "chrome-extension://" + tapnowCompanionID + "/", Version: "0.1.36"}
}

func managedReply(t *testing.T, host *server, msg tapnowNativeMessage, ok bool) tapnowNativeReply {
	t.Helper()
	w := nativeAPIRequest(host, msg, host.tapnow.nativeToken, "", "")
	var reply tapnowNativeReply
	if json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.OK != ok || (w.Code == 200) != ok || reply.Config != nil || strings.Contains(w.Body.String(), "fixture-active-key") {
		t.Fatalf("unexpected %s response, status %d", msg.Action, w.Code)
	}
	return reply
}

func TestTapnowManagedProfileRestartAndSwitch(t *testing.T) {
	host, msg := pairedHost(t)
	msg.Action = "restore"
	managedReply(t, host, msg, false)
	msg.Action = "pair"
	msg.Grant = managedReply(t, host, msg, true).Grant
	msg.Action = "reject"
	managedReply(t, host, msg, true)
	if host.tapnow.snapshot().Editions[0].Connection != "error" {
		t.Fatal("negative receipt ignored")
	}
	msg.Action = "commit"
	managedReply(t, host, msg, false)
	msg.Action = "pair"
	msg.Grant = ""
	reply := managedReply(t, host, msg, true)
	if reply.Settings == nil || reply.Settings.Model != "acu-auto" || !digestPattern.MatchString(reply.Grant) || host.tapnow.snapshot().Editions[0].Connection != "saving" {
		t.Fatal("missing configuration or premature success")
	}
	msg.Action = "commit"
	msg.Grant = secret()
	managedReply(t, host, msg, false)
	msg.Grant = reply.Grant
	managedReply(t, host, msg, true)
	managedReply(t, host, msg, true)
	data, err := os.ReadFile(host.tapnow.pairPath())
	if err != nil || strings.Contains(string(data), reply.Grant) || strings.Contains(string(data), "fixture-active-key") {
		t.Fatal("unsafe receipt storage")
	}
	host.tapnow.grants = nil
	msg.Action = "restore"
	if !managedReply(t, host, msg, true).Confirmed {
		t.Fatal("restart not recovered")
	}
	msg.Action = "request"
	msg.Call = &tapnowCall{Path: "/responses", Body: json.RawMessage(`{"model":"acu-auto"}`)}
	if managedReply(t, host, msg, true).Result.Status != 200 {
		t.Fatal("review failed")
	}
	host.account.userID = 2
	managedReply(t, host, msg, false)
	msg.Action = "restore"
	msg.Call = nil
	managedReply(t, host, msg, false)
	host.account.userID = 1
	other := msg
	other.Grant = ""
	managedReply(t, host, other, false)
	other.Action = "pair"
	other.Grant = managedReply(t, host, other, true).Grant
	other.Action = "commit"
	managedReply(t, host, other, true)
	managedReply(t, host, msg, false)
	host.forgetAccount()
	if _, err := os.Stat(host.tapnow.pairPath()); !os.IsNotExist(err) {
		t.Fatal("logout retained binding")
	}
	managedReply(t, host, other, false)
}

func TestTapnowManagedRejectsWrongAccountOriginsAndCalls(t *testing.T) {
	host, msg := pairedHost(t)
	for _, origin := range []string{"https://acu.best", "chrome-extension://" + tapnowBackupID + "/"} {
		bad := msg
		bad.Origin = origin
		managedReply(t, host, bad, false)
	}
	for _, token := range []string{"", host.token} {
		if nativeAPIRequest(host, msg, token, "", "").Code != 403 {
			t.Fatal("wrong token accepted")
		}
	}
	if nativeAPIRequest(host, msg, host.tapnow.nativeToken, "http://"+host.host, "").Code != 403 {
		t.Fatal("web request accepted")
	}
	active := host.cloudTransport
	host.cloudTransport = accountTransport(func(*http.Request) (*http.Response, error) { return cloudFixture(`{"data":{"key":"other-user"}}`), nil })
	managedReply(t, host, msg, false)
	host.cloudTransport = active
	msg.Grant = managedReply(t, host, msg, true).Grant
	msg.Action = "commit"
	host.account.userID = 2
	managedReply(t, host, msg, false)
	host.account.userID = 1
	managedReply(t, host, msg, true)
	msg.Action = "request"
	for _, path := range []string{"/responses", "/chat/completions", "/api/token/7/key", "https://acu.best/v1/responses", "/video-frames", "/private-acu/creative-assist"} {
		msg.Call = &tapnowCall{Path: path, Body: json.RawMessage(`{"model":"unselected"}`)}
		managedReply(t, host, msg, false)
	}
	msg.Version = "0.1.35"
	msg.Action = "restore"
	msg.Call = nil
	managedReply(t, host, msg, false)
}

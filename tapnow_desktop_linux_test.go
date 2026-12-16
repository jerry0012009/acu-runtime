//go:build desktop && linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

var desktopStart = make(chan func())

// GTK runs on the initial OS thread. Chrome starts a separate copy of the
// binary for each message, as it would for the installed desktop application.
func TestMain(m *testing.M) {
	if os.Getenv("ACU_PAIR_DESKTOP") == "1" && isTapnowNativeInvocation(os.Args) {
		_ = runTapnowNative(os.Args[1], os.Stdin, os.Stdout)
		return
	}
	if os.Getenv("ACU_PAIR_DESKTOP") != "1" {
		os.Exit(m.Run())
	}
	runtime.LockOSThread()
	result := make(chan int, 1)
	go func() { result <- m.Run() }()
	select {
	case start := <-desktopStart:
		start()
		os.Exit(<-result)
	case code := <-result:
		os.Exit(code)
	}
}

func TestTapnowDesktop(t *testing.T) {
	if os.Getenv("ACU_PAIR_DESKTOP") != "1" {
		t.Skip("isolated graphical smoke only")
	}
	home := os.Getenv("HOME")
	if !strings.Contains(home, "/tapnow-pair-") || os.Getenv("XDG_CONFIG_HOME") != filepath.Join(home, ".config") {
		t.Fatal("isolated home required")
	}
	id := 1
	if os.Getenv("PAIR_USER") == "B" {
		id = 2
	}
	key := fmt.Sprintf("isolated-pair-fixture-%d", id)
	host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/providers":
			io.WriteString(w, `{"providers":[{"id":"acu-runtime","name":"ACU","responses":"https://acu.best/v1","chat":"https://acu.best/v1","key":{"set":true,"masked":"***"},"models":[{"id":"gpt-6.1-sol","on":true},{"id":"gpt-6.3-astra","on":true}]}]}`)
		case "/api/provider/key":
			fmt.Fprintf(w, `{"key":%q}`, key)
		case "/api/state":
			io.WriteString(w, `{"agents":[{"id":"codex","fields":[]}]}`)
		default:
			io.WriteString(w, `{}`)
		}
	}))
	host.cloudTransport = accountTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/token/1/key", "/api/token/2/key":
			return cloudFixture(fmt.Sprintf(`{"data":{"key":%q}}`, key)), nil
		case "/v1/private-acu/tapnow-capabilities":
			return cloudFixture(`{"version":1,"team":null,"canWrite":false}`), nil
		case "/v1/private-acu/creative-assist":
			var input struct{ Prompt string }
			if json.NewDecoder(r.Body).Decode(&input) == nil && input.Prompt == "isolated-slow-memory" {
				select {
				case <-time.After(75 * time.Second):
				case <-r.Context().Done():
					return nil, r.Context().Err()
				}
			}
			return cloudFixture(`{"data":[]}`), nil
		case "/v1/responses":
			var input struct{ Model string }
			if json.NewDecoder(r.Body).Decode(&input) != nil {
				t.Error("invalid review")
			}
			fmt.Printf("PAIR_REVIEW=%d/%s\n", id, input.Model)
			if r.Header.Get("Authorization") != "Bearer "+key {
				t.Error("wrong upstream account")
			}
			return cloudFixture(fmt.Sprintf(`{"output_text":"{\"decision\":\"allow\",\"summary\":\"isolated-account-%d\",\"issues\":[],\"suggestions\":[]}"}`, id)), nil
		default:
			return cloudFixture(`{"data":[]}`), nil
		}
	})
	host.account.view = accountView{LoggedIn: true, Username: fmt.Sprintf("Isolated-%d", id), Site: "https://acu.best", Selected: id, Keys: []accountKey{{ID: id, Available: true, Name: "Fixture"}}}
	host.account.userID, host.account.bearer, host.account.expires = id, "fixture", time.Now().Add(time.Hour).Unix()
	host.desktop = true
	if os.Getenv("ACU_TAPNOW_VIDEO_SMOKE") != "1" {
		host.videoToolPath = func(context.Context) (string, error) { return "fixture", nil }
	}
	host.tapnow.openStore = func(context.Context, string) error { return nil }
	host.tapnow.open = func(context.Context, string) error { return nil }
	if packages := os.Getenv("PAIR_PACKAGES"); packages != "" {
		host.tapnow.client = &http.Client{Transport: agentPackageTransport(func(r *http.Request) (*http.Response, error) {
			channel, err := os.ReadFile(filepath.Join(home, "channel"))
			if err != nil {
				return nil, err
			}
			version := strings.TrimSpace(string(channel))
			if !releaseVersionPattern.MatchString(version) {
				return nil, fmt.Errorf("invalid fixture version")
			}
			body, err := os.ReadFile(filepath.Join(packages, version+".zip"))
			if err != nil {
				return nil, err
			}
			if strings.HasSuffix(r.URL.Path, "/runtime-channel.json") {
				body, _ = json.Marshal(tapnowCatalog{Schema: 1, Packages: map[string]tapnowPackage{
					"companion": tapnowFixturePackage("companion", version, body), "backup": tapnowFixturePackage("backup", version, body),
				}})
			}
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(body))}, nil
		})}
	}
	host.quitRequests = make(chan struct{}, 1)
	host.loginRequests = make(chan loginTicket, 1)
	web, _ := fs.Sub(assets, "web")
	host.web = http.StripPrefix("/ui/", http.FileServer(http.FS(web)))
	service := httptest.NewUnstartedServer(host)
	host.host = service.Listener.Addr().String()
	service.Start()
	defer service.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	go host.maintainTapnowNative(ctx)
	fmt.Printf("PAIR_READY=%s\n", service.URL)
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(filepath.Join(home, "done")); err == nil {
				cancel()
				return
			}
			time.Sleep(150 * time.Millisecond)
		}
	}()
	done := make(chan error, 1)
	desktopStart <- func() { done <- runDesktop(ctx, host, service.URL, 0, host.quitRequests, cancel) }
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

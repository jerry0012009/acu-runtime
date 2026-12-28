package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPiPackage(t *testing.T) {
	var archive bytes.Buffer
	z := zip.NewWriter(&archive)
	f, _ := z.Create("bin/node")
	io.WriteString(f, "fixture")
	z.Close()
	data := archive.Bytes()
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	target := filepath.Join(t.TempDir(), "pi.zip")
	if err := os.WriteFile(target+".partial", data[:12], 0600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") == "bytes=12-" {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes 12-%d/%d", len(data)-1, len(data)))
			w.WriteHeader(206)
			w.Write(data[12:])
			return
		}
		w.Write(data)
	}))
	defer server.Close()
	var downloaded int64
	if err := downloadPi(t.Context(), server.Client(), server.URL, target, digest, func(done, total int64) { downloaded = done }); err != nil || downloaded != int64(len(data)) {
		t.Fatal(err, downloaded)
	}
	if err := downloadPi(t.Context(), server.Client(), server.URL, target, strings.Repeat("0", 64), nil); err == nil || !verifyKernel(target, digest) {
		t.Fatal("invalid digest replaced cache")
	}
	dir := t.TempDir()
	if err := extractPi(target, dir); err != nil || !regularFile(filepath.Join(dir, "bin", "node")) {
		t.Fatal(err)
	}
	archive.Reset()
	z = zip.NewWriter(&archive)
	z.Create("../outside")
	z.Close()
	os.WriteFile(target, archive.Bytes(), 0600)
	if extractPi(target, dir) == nil {
		t.Fatal("accepted escaping zip path")
	}
}

func TestPiSessionBoundary(t *testing.T) {
	gateway := "http://127.0.0.1:3425"
	host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/settings" {
			json.NewEncoder(w).Encode(map[string]string{"gateway": gateway})
			return
		}
		io.WriteString(w, setupProviders)
	}))
	host.desktop = true
	for _, method := range []string{"GET", "POST"} {
		req := httptest.NewRequest(method, "http://"+host.host+"/runtime/pi/prepare", nil)
		res := httptest.NewRecorder()
		host.ServeHTTP(res, req)
		if res.Code < 400 {
			t.Fatal("started Pi without a local token")
		}
	}
	input := piRequest{Provider: "acu-runtime", Model: "acu-auto", Content: "hello", Conversation: "1"}
	params, err := host.piPrompt(t.Context(), input)
	if err != nil || params["baseUrl"] != gateway+"/v1" || params["modelId"] != "acu-runtime/acu-auto" || strings.Contains(fmt.Sprint(params), "sk-fixture") {
		t.Fatal(params, err)
	}
	for _, gateway = range []string{"https://acu.best", "http://example.org:3425", "http://user@127.0.0.1:3425", "http://127.0.0.1:3425/other"} {
		if _, err := host.piPrompt(t.Context(), input); err == nil {
			t.Fatal("accepted gateway", gateway)
		}
	}
	gateway = "http://127.0.0.1:3425"
	input.Model = "missing"
	if _, err := host.piPrompt(t.Context(), input); err == nil {
		t.Fatal("accepted disabled model")
	}
}

func TestPiDesktopChat(t *testing.T) {
	archive := os.Getenv("ACU_PI_TEST_PACKAGE")
	if archive == "" {
		t.Skip("requires packaged Pi runtime")
	}
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(key, t.TempDir())
	}
	t.Setenv("ACU_PI_CHAT_DIR", "")
	cache, err := agentPackageCache()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	before := piDigest
	defer func() { piDigest = before }()
	piDigest = fmt.Sprintf("%x", sha256.Sum256(data))
	if err := os.WriteFile(filepath.Join(cache, piDigest+".zip"), data, 0600); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	started := make(chan struct{})
	model, auth := "acu-runtime/acu-auto", "Bearer magpie-pi"
	if os.Getenv("ACU_PI_TEST_KERNEL") != "" {
		model, auth = "acu-auto", "Bearer fixture-key"
	}
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" && r.Method == http.MethodGet {
			io.WriteString(w, `{"object":"list","data":[{"id":"acu-auto","object":"model"}]}`)
			return
		}
		b, _ := io.ReadAll(r.Body)
		var input struct {
			Model    string
			Messages []struct {
				Role    string
				Content any
			}
		}
		if json.Unmarshal(b, &input) != nil || input.Model != model || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != auth {
			t.Error("incorrect model or gateway route", r.URL.Path, input.Model)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		switch calls.Add(1) {
		case 1:
			fmt.Fprint(w, `data: {"id":"turn1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"file1","type":"function","function":{"name":"Write","arguments":"{\"path\":\"marker.txt\",\"content\":\"PI_TEST_OK\"}"}}]},"finish_reason":null}]}`+"\n\n"+`data: {"id":"turn1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`+"\n\n")
		case 4:
			close(started)
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
			return
		case 2, 3, 5:
			if calls.Load() == 2 && !bytes.Contains(b, []byte(`"role":"tool"`)) {
				t.Error("missing tool response")
			}
			if calls.Load() == 3 && !bytes.Contains(b, []byte("REPLY_OK")) {
				t.Error("missing conversation history")
			}
			fmt.Fprint(w, `data: {"id":"turn2","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":"REPLY_OK"},"finish_reason":null}]}`+"\n\n"+`data: {"id":"turn2","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\n")
		default:
			t.Error("unexpected model request")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer gateway.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 75*time.Second)
	defer cancel()
	gatewayURL := gateway.URL
	if exe := os.Getenv("ACU_PI_TEST_KERNEL"); exe != "" {
		t.Setenv("MAGPIE_NO_ACCOUNTS", "1")
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("MAGPIE_ADDR", listener.Addr().String())
		listener.Close()
		kernel, err := newKernel("")
		if err != nil {
			t.Fatal(err)
		}
		kernel.exe, err = filepath.Abs(exe)
		if err != nil {
			t.Fatal(err)
		}
		defer kernel.shutdown()
		if err := kernel.start(ctx); err != nil {
			t.Fatal(err)
		}
		config := map[string]any{"id": "acu-runtime", "name": "ACU fixture", "new": true, "chat": gateway.URL + "/v1", "key": "fixture-key", "proxy": "direct", "models": []string{"acu-auto"}}
		if err := kernel.exchange(ctx, "POST", "/api/provider/save", config, nil); err != nil {
			t.Fatal(err)
		}
		var settings struct{ Gateway string }
		if err := kernel.exchange(ctx, "GET", "/api/settings", nil, &settings); err != nil {
			t.Fatal(err)
		}
		gatewayURL = settings.Gateway
	}
	host, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/settings" {
			json.NewEncoder(w).Encode(map[string]string{"gateway": gatewayURL})
			return
		}
		io.WriteString(w, setupProviders)
	}))
	host.lifecycle, host.desktop = ctx, true
	api := httptest.NewUnstartedServer(host)
	host.host = api.Listener.Addr().String()
	api.Start()
	defer api.Close()
	post := func(path string, body any) *http.Response {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(ctx, "POST", api.URL+"/runtime/pi/"+path, bytes.NewReader(b))
		req.Header.Set("X-ACU-Token", host.token)
		res, err := api.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != 200 {
			b, _ := io.ReadAll(res.Body)
			t.Fatal(path, string(b))
		}
		return res
	}
	post("prepare", nil).Body.Close()
	defer func() {
		cancel()
		select {
		case <-host.pi.done:
		case <-time.After(8 * time.Second):
			t.Error("Pi did not exit")
		}
	}()
	var status piStatus
	for status.Phase != "ready" {
		res := post("status", nil)
		json.NewDecoder(res.Body).Decode(&status)
		res.Body.Close()
		if status.Phase == "error" {
			t.Fatal(status.Message)
		}
		time.Sleep(100 * time.Millisecond)
	}
	marker := filepath.Join(status.Folder, "marker.txt")
	approved := false
	for _, text := range []string{"Write marker.txt", "What was your reply?"} {
		res := post("prompt", piRequest{Provider: "acu-runtime", Model: "acu-auto", Content: text, Conversation: "test"})
		scan := bufio.NewScanner(res.Body)
		scan.Buffer(make([]byte, 4096), 8<<20)
		var reply, ended bool
		for scan.Scan() {
			var f struct {
				Method string
				Error  any
				Params struct {
					Reason string
					Event  struct {
						Type    string
						Request struct{ RequestID string }
						Message struct{ Content string }
					}
				}
			}
			if json.Unmarshal(scan.Bytes(), &f) != nil || f.Error != nil || f.Params.Event.Type == "error" {
				t.Fatal(scan.Text())
			}
			switch f.Params.Event.Type {
			case "message_end":
				if strings.Contains(f.Params.Event.Message.Content, "REPLY_OK") {
					reply = true
				}
			case "tool_permission_request":
				if regularFile(marker) || approved {
					t.Fatal("write outside approval")
				}
				post("permission", piRequest{RequestID: f.Params.Event.Request.RequestID, Decision: "allow-once"}).Body.Close()
				approved = true
			}
			if f.Method == "turn.end" {
				ended = f.Params.Reason == "completed"
			}
		}
		res.Body.Close()
		if !reply || !ended {
			t.Fatal("no final reply", scan.Err(), calls.Load())
		}
	}
	b, err := os.ReadFile(marker)
	if !approved || err != nil || string(b) != "PI_TEST_OK" || calls.Load() != 3 {
		t.Fatal("write not verified", approved, err, string(b), calls.Load())
	}
	input := piRequest{Provider: "acu-runtime", Model: "acu-auto", Content: "stop", Conversation: "test"}
	res := post("prompt", input)
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("no model call to cancel")
	}
	post("abort", nil).Body.Close()
	stream, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || !bytes.Contains(stream, []byte(`"reason":"aborted"`)) {
		t.Fatal("Pi did not cancel", err, string(stream))
	}
	input.Conversation = "new"
	res = post("prompt", input)
	stream, err = io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || !bytes.Contains(stream, []byte("REPLY_OK")) || calls.Load() != 5 {
		t.Fatal("new turn failed after cancel", err)
	}
}

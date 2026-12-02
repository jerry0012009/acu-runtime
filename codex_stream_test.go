package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/pelletier/go-toml/v2"
)

// Exercise the desktop wire protocol against the packaged binary, not a
// browser mock. The default upstream is an in-process HTTP/SSE fixture.
func TestCodexResponsesHistoryOverNativeGateway(t *testing.T) {
	executable := os.Getenv("ACU_RESPONSES_KERNEL")
	if executable == "" {
		t.Skip("requires the packaged Magpie binary")
	}
	executable, err := filepath.Abs(executable)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "CODEX_HOME"} {
		t.Setenv(name, t.TempDir())
	}
	codex := os.Getenv("ACU_PROXY_TEST_CODEX")
	var rejected atomic.Int32
	if codex != "" {
		proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/responses") {
				rejected.Add(1)
			}
			w.WriteHeader(http.StatusBadGateway)
		}))
		defer proxy.Close()
		for _, v := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy"} {
			t.Setenv(v, proxy.URL)
		}
		for _, v := range []string{"NO_PROXY", "no_proxy"} {
			t.Setenv(v, "fixture.invalid")
		}
	}
	t.Setenv("MAGPIE_NO_ACCOUNTS", "1")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MAGPIE_ADDR", listener.Addr().String())
	listener.Close()
	model, key := "gpt-6.1-sol", "fixture-key"
	var calls atomic.Int32
	uploads := make(chan []byte, 4)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/responses" {
			http.NotFound(w, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		n := calls.Add(1)
		if err != nil || !json.Valid(body) || !bytes.Contains(body, []byte("history-marker")) {
			t.Errorf("turn %d: incomplete history upload (%d bytes): %v", n, len(body), err)
		}
		var routed struct{ Model string }
		if json.Unmarshal(body, &routed) != nil || routed.Model != model || r.Header.Get("Authorization") != "Bearer "+key {
			t.Error("Responses request reached the wrong model or provider Key")
		}
		if bytes.Contains(body, []byte(`"previous_response_id"`)) {
			t.Error("local continuation ID leaked to HTTP upstream")
		}
		select {
		case uploads <- body:
		default:
			t.Error("unexpected additional HTTP upload")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		response := fmt.Sprintf(`{"id":"resp_fixture_%d","object":"response","status":"completed","model":%q,"output":[{"id":"msg_fixture","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"OK","annotations":[]}]}],"usage":{"input_tokens":6,"output_tokens":1,"total_tokens":7}}`, n, model)
		fmt.Fprintf(w, "data: {\"type\":\"response.created\",\"response\":%s}\n\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"OK\"}\n\ndata: {\"type\":\"response.completed\",\"response\":%s}\n\n", response, response)
	}))
	defer upstream.Close()
	base := upstream.URL + "/v1"
	live := os.Getenv("ACU_RESPONSES_LIVE_BASE") != ""
	if live {
		base = os.Getenv("ACU_RESPONSES_LIVE_BASE")
		if _, err := acuBase(base); err != nil {
			t.Fatal(err)
		}
		key = os.Getenv("ACU_API_KEY")
		if key == "" {
			t.Fatal("live test requires a dedicated test key")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	kernel, err := newKernel("")
	if err != nil {
		t.Fatal(err)
	}
	kernel.exe = executable
	defer kernel.shutdown()
	if err := kernel.start(ctx); err != nil {
		t.Fatal(err)
	}
	config := map[string]any{
		"id": "acu-runtime", "new": true, "name": "ACU fixture", "key": key,
		"responses": base, "socket": "off", "models": []string{model}, "proxy": "direct",
	}
	if err := kernel.exchange(ctx, "POST", "/api/provider/save", config, nil); err != nil {
		t.Fatal(err)
	}
	if !live {
		// A second ACU Key on the same origin. One-click should repair the
		// existing route even when the workbench has another Key selected.
		if err := kernel.exchange(ctx, "POST", "/api/provider/save", map[string]any{
			"id": "acu-other-key", "new": true, "name": "Second ACU Key", "key": "another-fixture-key",
			"responses": base, "socket": "off", "models": []string{model},
		}, nil); err != nil {
			t.Fatal(err)
		}
	}
	addr := strings.Replace(gatewayBase(), "http:", "ws:", 1) + "/backend-api/codex/responses"
	headers := http.Header{"User-Agent": {"Codex Desktop/0.169.0-alpha.11.1 (isolated transport fixture)"}}
	connect := func() *websocket.Conn {
		conn, _, err := websocket.Dial(ctx, addr, &websocket.DialOptions{HTTPHeader: headers})
		if err != nil {
			t.Fatal(err)
		}
		return conn
	}
	turn := func(conn *websocket.Conn, input []map[string]any, previous string) string {
		t.Helper()
		payload := map[string]any{"type": "response.create", "model": "acu-runtime/" + model,
			"store": false, "instructions": "For this test reply with just OK.", "max_output_tokens": 32,
			"input": input}
		if previous != "" {
			payload["previous_response_id"] = previous
		}
		encoded, _ := json.Marshal(payload)
		started := time.Now()
		if err := conn.Write(ctx, websocket.MessageText, encoded); err != nil {
			t.Fatal(err)
		}
		var output bool
		for {
			_, raw, err := conn.Read(ctx)
			if err != nil {
				t.Fatalf("stream ended before completion: %v", err)
			}
			var event struct {
				Type     string                `json:"type"`
				Delta    string                `json:"delta"`
				Status   int                   `json:"status"`
				Error    struct{ Code string } `json:"error"`
				Response struct{ ID string }   `json:"response"`
			}
			if err := json.Unmarshal(raw, &event); err != nil {
				t.Fatal(err)
			}
			switch event.Type {
			case "error", "response.failed", "response.incomplete":
				t.Fatalf("stream failed: %s (status %d, code %s)", event.Type, event.Status, event.Error.Code)
			case "response.output_text.delta":
				output = output || event.Delta != ""
			case "response.completed":
				if !output || event.Response.ID == "" {
					t.Fatal("completion had no streamed answer or response ID")
				}
				t.Logf("completed desktop-shaped turn: sent=%d bytes elapsed=%s", len(encoded), time.Since(started).Round(time.Millisecond))
				return event.Response.ID
			}
		}
	}
	textTurn := func(conn *websocket.Conn, text, previous string) string {
		return turn(conn, []map[string]any{{"role": "user", "content": text}}, previous)
	}
	if !live {
		if codex != "" {
			t.Run("Proxy rejects Codex until one-click repairs its local connection", func(t *testing.T) {
				dir := codexConfigDirectory()
				path := filepath.Join(dir, "config.toml")
				if err := os.WriteFile(path, []byte("# proxy fixture\n"), 0600); err != nil {
					t.Fatal(err)
				}
				ref := "acu-runtime/" + model
				if err := kernel.exchange(ctx, "POST", "/api/set", map[string]string{"agent": "codex", "field": "model", "value": ref}, nil); err != nil {
					t.Fatal(err)
				}
				env := filepath.Join(dir, ".env")
				original := []byte("# existing config\nNO_PROXY=fixture.invalid\nKEEP_EXISTING=1\n")
				if err := os.WriteFile(env, original, 0600); err != nil {
					t.Fatal(err)
				}
				run := func() ([]byte, error) {
					c, stop := context.WithTimeout(ctx, 25*time.Second)
					defer stop()
					cmd := exec.CommandContext(c, codex, "exec", "--ephemeral", "--skip-git-repo-check", "--json", "-c", "model_providers.magpie.request_max_retries=0", "-c", "model_providers.magpie.stream_max_retries=0", "history-marker: reply with OK")
					cmd.Dir = dir
					return cmd.CombinedOutput()
				}
				if _, err := run(); err == nil || rejected.Load() == 0 || calls.Load() != 0 {
					t.Fatalf("expected the proxy, not the gateway, to see the failed request: rejected=%d upstream=%d", rejected.Load(), calls.Load())
				}
				deadline := time.Now().Add(10 * time.Second)
				for {
					state, err := kernel.readState(ctx)
					a := setupAgentFrom(state, "codex")
					if err == nil && a.Drift != nil && a.Drift.Kind == "proxied" {
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("Magpie did not observe the proxy failure: %#v", a.Drift)
					}
					time.Sleep(100 * time.Millisecond)
				}
				host := &server{kernel: kernel}
				input := `{"agent":"codex","provider":"acu-runtime","preserve":true}`
				w := setupRequest(host, input)
				if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"kind":"proxied"`) {
					t.Fatalf("native result was blocked or altered: %d", w.Code)
				}
				priorRejected := rejected.Load()
				if out, err := run(); err != nil || calls.Load() != 1 || rejected.Load() != priorRejected {
					t.Fatalf("Codex did not complete through the original ACU route: upstream=%d rejected=%d err=%v\n%.3000s", calls.Load(), rejected.Load()-priorRejected, err, out)
				}
				<-uploads
				calls.Store(0)
				data, err := os.ReadFile(env)
				if err != nil || !bytes.HasPrefix(data, original) || bytes.Count(data, []byte(codexLoopbackEnv)) != 1 {
					t.Fatal("existing dotenv configuration was not retained")
				}
				w = setupRequest(host, input)
				again, err := os.ReadFile(env)
				if w.Code != http.StatusOK || err != nil || !bytes.Equal(again, data) {
					t.Fatalf("repeat was not idempotent: HTTP %d", w.Code)
				}
			})
			return
		}
		t.Run("One-click repairs the saved Codex route without switching its model", func(t *testing.T) {
			path := filepath.Join(codexConfigDirectory(), "config.toml")
			if err := os.WriteFile(path, []byte("# one-click route fixture\n"), 0600); err != nil {
				t.Fatal(err)
			}
			ref := "acu-runtime/" + model
			if err := kernel.exchange(ctx, "POST", "/api/set", map[string]string{"agent": "codex", "field": "model", "value": ref}, nil); err != nil {
				t.Fatal(err)
			}
			original, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			// Simulate restoring a previous Runtime's config, with the old
			// provider URL but the current model, key and catalog intact.
			oldURL := regexp.MustCompile(`(?m)^base_url\s*=\s*[^\r\n]+`)
			broken := oldURL.ReplaceAll(original, []byte(`base_url = "http://127.0.0.1:1/v1"`))
			if bytes.Equal(broken, original) {
				t.Fatal("could not seed old gateway address")
			}
			if err := os.WriteFile(path, broken, 0600); err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(10 * time.Second)
			for {
				state, err := kernel.readState(ctx)
				a := setupAgentFrom(state, "codex")
				if err == nil && a.Wired && a.Drift != nil && a.Drift.Kind == "unwired" && a.hasValue("model", ref) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("official kernel did not observe the legacy route")
				}
				time.Sleep(100 * time.Millisecond)
			}
			input := `{"agent":"codex","provider":"acu-other-key","preserve":true}`
			host := &server{kernel: kernel}
			w := setupRequest(host, input)
			if w.Code != http.StatusOK {
				t.Fatalf("repair was not confirmed: %d %s", w.Code, w.Body)
			}
			data, err := os.ReadFile(path)
			var cfg struct {
				Model     string `toml:"model"`
				Provider  string `toml:"model_provider"`
				Providers map[string]struct {
					URL string `toml:"base_url"`
					Key string `toml:"experimental_bearer_token"`
				} `toml:"model_providers"`
			}
			if err != nil || toml.Unmarshal(data, &cfg) != nil || cfg.Model != ref || cfg.Provider != "magpie" {
				t.Fatal("reapply did not retain the current ACU model and native provider")
			}
			p := cfg.Providers[cfg.Provider]
			if p.URL != gatewayBase()+"/v1" || p.Key == "" {
				t.Fatal("configured provider does not point to the running kernel")
			}
			// Probe the route and credential written by Magpie, not a bypass
			// to the remote. The local SSE upstream verifies the model payload.
			req, _ := http.NewRequestWithContext(ctx, http.MethodPost, p.URL+"/responses", strings.NewReader(`{"model":"`+cfg.Model+`","input":"history-marker: reply OK","stream":true,"store":false}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+p.Key)
			req.Header.Set("User-Agent", headers.Get("User-Agent"))
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(res.Body)
			res.Body.Close()
			if err != nil || res.StatusCode != http.StatusOK || !bytes.Contains(body, []byte(`"type":"response.completed"`)) || calls.Load() != 1 {
				t.Fatalf("repaired route did not complete an ACU Responses request: HTTP %d, upstream calls=%d", res.StatusCode, calls.Load())
			}
			<-uploads
			calls.Store(0)
			w = setupRequest(host, input)
			again, err := os.ReadFile(path)
			if w.Code != http.StatusOK || err != nil || !bytes.Equal(again, data) {
				t.Fatalf("already repaired route was changed on repeat: HTTP %d", w.Code)
			}
		})
	}
	conn := connect()
	defer conn.CloseNow()
	if live {
		textTurn(conn, "Reply OK.", "")
		conn.CloseNow()
		conn = connect()
		defer conn.CloseNow()
	}
	history := strings.Repeat("history-marker: synthetic archived notes, no actions needed.\n", 12000)
	id := textTurn(conn, history+"Reply OK.", "")
	textTurn(conn, "Reply OK again.", id)
	if live {
		return
	}
	nextUpload := func() []byte {
		t.Helper()
		select {
		case sent := <-uploads:
			return sent
		case <-ctx.Done():
			t.Fatal("no completed HTTP upload")
			return nil
		}
	}
	for range 2 {
		if sent := nextUpload(); len(sent) < 640<<10 {
			t.Fatalf("text history did not reach the upstream: %d bytes", len(sent))
		}
	}

	// Windows incident: the bulk of an 8.9 MB replay was inline images in
	// function results. A per-model cap is opt-in; ordinary routes keep them.
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	// Distinct screenshots exercise the cap independently of the kernel's
	// deduplication of identical history images.
	imagePart := func(index byte) map[string]string {
		t.Helper()
		var pngData bytes.Buffer
		img := image.NewNRGBA(image.Rect(0, 0, 375, 400))
		img.Pix[0], img.Pix[3] = index, 255
		if err := encoder.Encode(&pngData, img); err != nil {
			t.Fatal(err)
		}
		return map[string]string{"type": "input_image", "image_url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngData.Bytes())}
	}
	textPart := func(text string) map[string]string { return map[string]string{"type": "input_text", "text": text} }
	input := []map[string]any{{"role": "user", "content": "history-marker: inspect screenshots"}}
	for i := range 11 {
		callID := fmt.Sprintf("call_%d", i)
		input = append(input, map[string]any{"type": "function_call", "call_id": callID, "name": "screenshot", "arguments": "{}"},
			map[string]any{"type": "function_call_output", "call_id": callID, "output": []map[string]string{textPart("screenshot-result-marker"), imagePart(byte(i))}})
	}
	input = append(input, map[string]any{"role": "user", "content": []map[string]string{textPart("latest-message-marker"), imagePart(11)}})
	for _, count := range []int{12, 2} {
		if count == 2 {
			config["new"] = false
			config["maxImages"] = map[string]int{model: count}
			if err := kernel.exchange(ctx, "POST", "/api/provider/save", config, nil); err != nil {
				t.Fatal(err)
			}
		}
		turn(conn, input, "")
		sent := nextUpload()
		assertImageHistoryUpload(t, sent, count)
		if count == 12 && len(sent) < 9_000_000 || count == 2 && len(sent) > 2_000_000 {
			t.Errorf("unexpected HTTP history size with %d images: %d bytes", count, len(sent))
		}
		t.Logf("HTTP history upload with %d images: %d bytes", count, len(sent))
	}
	if calls.Load() != 4 {
		t.Fatalf("expected exactly four complete HTTP uploads, got %d", calls.Load())
	}
}

func assertImageHistoryUpload(t *testing.T, body []byte, wantImages int) {
	t.Helper()
	if got := bytes.Count(body, []byte(`"type":"input_image"`)); got != wantImages {
		t.Errorf("upstream got %d images, want %d", got, wantImages)
	}
	var request struct {
		Input []struct {
			Type    string          `json:"type"`
			CallID  string          `json:"call_id"`
			Output  json.RawMessage `json:"output"`
			Content json.RawMessage `json:"content"`
		} `json:"input"`
	}
	if err := json.Unmarshal(body, &request); err != nil || len(request.Input) == 0 {
		t.Fatal("invalid native Responses history")
	}
	latest := request.Input[len(request.Input)-1].Content
	if !bytes.Contains(latest, []byte("latest-message-marker")) || !bytes.Contains(latest, []byte(`"type":"input_image"`)) {
		t.Error("the latest user message lost its text or image")
	}
	calls, outputs := map[string]bool{}, map[string]bool{}
	for _, item := range request.Input {
		switch item.Type {
		case "function_call":
			calls[item.CallID] = true
		case "function_call_output":
			outputs[item.CallID] = true
			if !bytes.Contains(item.Output, []byte("screenshot-result-marker")) {
				t.Errorf("tool output text changed for %s", item.CallID)
			}
			if wantImages == 2 && item.CallID == "call_0" {
				if bytes.Contains(item.Output, []byte(`"type":"input_image"`)) || !bytes.Contains(item.Output, []byte("An earlier image was omitted")) {
					t.Error("the oldest image was not replaced with a text placeholder")
				}
			}
		}
	}
	for i := range 11 {
		id := fmt.Sprintf("call_%d", i)
		if !calls[id] || !outputs[id] {
			t.Errorf("image policy broke the pairing for %s", id)
		}
	}
}

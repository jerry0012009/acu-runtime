package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

type officeBridge struct {
	mu       sync.Mutex
	scope    string
	stdin    io.WriteCloser
	decoder  *json.Decoder
	done     chan struct{}
	cmd      *exec.Cmd
	proxy    *http.Server
	listener net.Listener
	url      string
	gateway  string
}

const paseoCompatibilityInjection = `<script>
(() => {
  const settingsKey = "@paseo:app-settings";
  try {
    const stored = JSON.parse(localStorage.getItem(settingsKey) || "{}");
    if (!stored.language || stored.language === "system") {
      stored.language = "zh-CN";
      localStorage.setItem(settingsKey, JSON.stringify(stored));
    }
  } catch (_) {
    localStorage.setItem(settingsKey, JSON.stringify({language: "zh-CN"}));
  }
  document.documentElement.lang = "zh-CN";
  window.__ACU_RUNTIME_NATIVE__ = true;
  window.__PASEO_INITIAL_DAEMON_CONNECTION__ = {listen: window.location.host, useTls: window.location.protocol === "https:"};
  let branding = false;
  const brand = () => {
    if (branding) return;
    branding = true;
    document.title = "ACU 对话";
    for (const node of document.querySelectorAll("[aria-label], [title]")) {
      for (const attr of ["aria-label", "title"]) {
        const value = node.getAttribute(attr);
        if (value && /paseo/i.test(value)) node.setAttribute(attr, value.replace(/paseo/gi, "ACU"));
      }
    }
    if (document.body) {
      const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
      while (walker.nextNode()) {
        const node = walker.currentNode;
        if (/paseo/i.test(node.nodeValue || "")) node.nodeValue = node.nodeValue.replace(/paseo/gi, "ACU");
      }
      const geek = /服务器|主机|host|daemon|relay|配对|二维码|mcp|api\s*key|api密钥/i;
      for (const node of document.querySelectorAll("button, a, [role=button], [role=menuitem], label")) {
        const value = (node.innerText || "") + " " + (node.getAttribute("aria-label") || "") + " " + (node.getAttribute("title") || "");
        if (geek.test(value)) node.setAttribute("data-acu-geek-hidden", "true");
      }
    }
    branding = false;
  };
  new MutationObserver(() => requestAnimationFrame(brand)).observe(document.documentElement, {subtree: true, childList: true, characterData: true});
  brand();
})();
</script>
<style id="acu-runtime-compat">
/* Paseo remains the complete native application; only infrastructure controls are removed. */
[data-testid*="host" i], [data-testid*="server" i], [data-testid*="relay" i],
[data-testid*="pair" i], [data-testid*="mcp" i], [data-testid*="api-key" i],
[aria-label*="server" i], [aria-label*="host" i], [aria-label*="relay" i],
[aria-label*="pair" i], [aria-label*="mcp" i], [aria-label*="api key" i],
[title*="server" i], [title*="host" i], [title*="relay" i],
[title*="pair" i], [title*="mcp" i], [title*="api key" i],
[data-acu-geek-hidden="true"] { display: none !important; }
</style>`

func (b *officeBridge) setGateway(gateway string) {
	b.mu.Lock()
	b.gateway = gateway
	b.mu.Unlock()
}

func (b *officeBridge) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stop()
}
func (b *officeBridge) stop() {
	if b.proxy != nil {
		_ = b.proxy.Shutdown(context.Background())
		b.proxy = nil
	}
	if b.listener != nil {
		_ = b.listener.Close()
		b.listener = nil
	}
	if b.cmd == nil {
		return
	}
	b.stdin.Close()
	select {
	case <-b.done:
	case <-time.After(4 * time.Second):
		b.cmd.Process.Kill()
	}
	b.cmd = nil
}
func officeDir() string {
	if dir := os.Getenv("ACU_OFFICE_DIR"); filepath.IsAbs(dir) {
		return dir
	}
	exe, _ := os.Executable()
	if runtime.GOOS == "darwin" {
		return filepath.Join(filepath.Dir(exe), "..", "Resources", "office")
	}
	return filepath.Join(filepath.Dir(exe), "office")
}
func (b *officeBridge) start(root, scope string) error {
	b.stop()
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	dir := officeDir()
	name := "node"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	destination, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	daemonURL := "http://" + destination.Addr().String()
	_ = destination.Close()
	proxyListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	passwordBytes := make([]byte, 32)
	if _, err := rand.Read(passwordBytes); err != nil {
		proxyListener.Close()
		return err
	}
	password := hex.EncodeToString(passwordBytes)
	gateway := b.gateway
	target, _ := url.Parse(daemonURL)
	proxy := httputil.NewSingleHostReverseProxy(target)
	originalDirector := proxy.Director
	proxy.Director = func(request *http.Request) {
		originalDirector(request)
		request.Header.Set("Authorization", "Bearer "+password)
		request.Header.Del("Cookie")
		request.Header.Del("Accept-Encoding")
		request.Host = target.Host
		request.Header.Set("Origin", target.Scheme+"://"+target.Host)
	}
	proxy.ModifyResponse = func(response *http.Response) error {
		if !strings.HasPrefix(strings.ToLower(response.Header.Get("Content-Type")), "text/html") {
			return nil
		}
		body, err := io.ReadAll(response.Body)
		if err != nil {
			return err
		}
		_ = response.Body.Close()
		text := strings.Replace(string(body), "<title>Paseo</title>", "<title>ACU 对话</title>", 1)
		text = strings.Replace(text, "</head>", paseoCompatibilityInjection+"</head>", 1)
		response.Body = io.NopCloser(strings.NewReader(text))
		response.ContentLength = int64(len(text))
		response.Header.Set("Content-Length", fmt.Sprint(len(text)))
		return nil
	}
	server := &http.Server{Handler: proxy}
	go server.Serve(proxyListener)
	cmd := exec.Command(filepath.Join(dir, "bin", name), filepath.Join(dir, "paseo.mjs"))
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "HOME="+root, "USERPROFILE="+root, "CODEX_HOME="+filepath.Join(root, ".codex"), "CLAUDE_CONFIG_DIR="+filepath.Join(root, ".claude"), "PASEO_DAEMON_URL="+daemonURL, "PASEO_DAEMON_PASSWORD="+password, "PASEO_PASSWORD="+password, "PASEO_LISTEN="+strings.TrimPrefix(daemonURL, "http://"), "PASEO_HOME="+root, "PASEO_WEB_UI_ENABLED=1", "PASEO_RELAY_ENABLED=0", "PASEO_MCP_ENABLED=0", "OPENAI_BASE_URL="+gateway, "OPENAI_API_KEY=magpie-pi-desktop", "ANTHROPIC_BASE_URL="+strings.TrimSuffix(gateway, "/v1"), "ANTHROPIC_API_KEY=magpie-pi-desktop")
	hideProcess(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		return err
	}
	if err = cmd.Start(); err != nil {
		stdin.Close()
		stdout.Close()
		return err
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	b.scope, b.cmd, b.stdin, b.decoder, b.done, b.proxy, b.listener, b.url = scope, cmd, stdin, json.NewDecoder(stdout), done, server, proxyListener, "http://"+proxyListener.Addr().String()
	client := &http.Client{Timeout: 500 * time.Millisecond}
	for attempt := 0; attempt < 200; attempt++ {
		request, _ := http.NewRequest(http.MethodGet, daemonURL+"/api/status", nil)
		request.Header.Set("Authorization", "Bearer "+password)
		response, requestErr := client.Do(request)
		if requestErr == nil {
			response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-done:
			return errors.New("Paseo daemon exited during startup")
		case <-time.After(100 * time.Millisecond):
		}
	}
	b.stop()
	return errors.New("Paseo daemon startup timed out")
}

func (b *officeBridge) call(ctx context.Context, root, scope string) (map[string]any, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if b.cmd != nil {
		select {
		case <-b.done:
			b.cmd = nil
		default:
		}
	}
	if b.cmd == nil || b.scope != scope {
		if err := b.start(root, scope); err != nil {
			return nil, errors.New("未找到内置 ACU 对话组件，请检查安装包完整性")
		}
	}
	return map[string]any{"url": b.url}, nil
}

type officeInput struct {
	Action    string          `json:"action"`
	Provider  string          `json:"provider"`
	ID        string          `json:"id"`
	Model     string          `json:"model"`
	Engine    string          `json:"engine"`
	Text      string          `json:"text"`
	Files     json.RawMessage `json:"files"`
	Decision  string          `json:"decision"`
	RequestID string          `json:"requestId"`
}

func (host *server) officeAPI(w http.ResponseWriter, r *http.Request) {
	fail := func(text string) { host.json(w, 400, map[string]string{"error": text}) }
	var input officeInput
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 17<<20)).Decode(&input) != nil || len(input.Text) > 128<<10 {
		fail("内容过长或附件超过 12 MB")
		return
	}
	switch input.Action {
	case "url", "send", "list", "get", "permission", "cancel", "folder":
	default:
		fail("未知操作")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 50*time.Second)
	defer cancel()
	if input.Action == "url" && input.Provider == "" {
		connection := host.connection(ctx)
		if len(connection.Choices) > 0 {
			input.Provider = connection.Choices[0].ID
		}
	}
	account := host.account.snapshot()
	var masked string
	config, err := host.gatewayConfig(ctx, input.Provider, &masked)
	if err != nil {
		fail(err.Error())
		return
	}
	host.office.setGateway(config.BaseURL)
	home, err := os.UserConfigDir()
	if err != nil {
		fail("无法打开本地对话目录")
		return
	}
	// Login identity distinguishes sessions. Manual-key accounts have no cloud identity.
	scope := fmt.Sprintf("%x", sha256.Sum256([]byte(account.Identity+"\x00"+input.Provider+"\x00"+masked)))[:32]
	root := filepath.Join(home, "ACURuntime", "office-v1", scope)
	host.kernel.mu.Lock()
	exe := host.kernel.exe
	host.kernel.mu.Unlock()
	if exe == "" {
		exe = os.Getenv("ACU_KERNEL_PATH")
	}
	if input.Action == "send" && exe == "" {
		fail("请先连接内置 ACU 内核")
		return
	}
	result, err := host.office.call(ctx, root, scope)
	if err != nil {
		fail(err.Error())
		return
	}
	if account.Identity != host.account.snapshot().Identity {
		host.office.close()
		fail("请在当前账户重新打开对话")
		return
	}
	if input.Action == "folder" && result["error"] == nil {
		folder, _ := result["folder"].(string)
		dir := filepath.Join(root, "work", folder)
		info, err := os.Lstat(dir)
		if len(folder) != 36 || filepath.Base(folder) != folder || err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || openTapnowDirectory(ctx, dir) != nil {
			fail("无法打开本次对话的文件夹")
			return
		}
		result = map[string]any{"ok": true}
	}
	w.Header().Set("Cache-Control", "no-store")
	host.json(w, 200, result)
}

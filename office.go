package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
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
	"sync/atomic"
	"time"
)

type officeBridge struct {
	revision    atomic.Uint64
	mu          sync.Mutex
	scope       string
	stdin       io.WriteCloser
	done        chan struct{}
	cmd         *exec.Cmd
	proxy       *http.Server
	listener    net.Listener
	url         string
	frameToken  string
	gateway     string
	models      []string
	codexPath   string
	configHash  string
	startedHash string
}

const paseoCompatibilityInjection = `<script>
(() => {
  // The fragment never reaches an HTTP server. This capability belongs to
  // the local proxy only, not to the daemon or any remote Paseo connection.
  const fragment = new URLSearchParams(location.hash.slice(1));
  if (fragment.has('acu')) {
    sessionStorage.setItem('acu-frame', fragment.get('acu'));
    history.replaceState(null, '', location.pathname + location.search);
  }
  const frameToken = sessionStorage.getItem('acu-frame');
  if (frameToken) {
    window.WebSocket = class extends WebSocket {
      constructor(url, protocols) {
        const target = new URL(url, location.href);
        // Paseo normalizes 127.0.0.1 to localhost. Pin the socket back to our listener.
        if (target.hostname === 'localhost') target.hostname = location.hostname;
        const local = target.origin === 'ws://' + location.host && target.pathname === '/ws';
        super(local ? target.href : url, local ? ['acu', frameToken] : protocols);
      }
    };
  }
  if (window.parent !== window && window.name === 'acu-chat') {
    document.documentElement.inert = true;
    window.addEventListener('message', event => {
      if (event.source === window.parent && event.data?.type === 'acu:chat-visibility') {
        document.documentElement.inert = !event.data.visible;
      }
    });
  }
  // Paseo's Electron-only project host exposes Browse through a desktop
  // adapter. Runtime keeps the official form and forwards only that action to
  // its trusted local parent, which opens the OS directory chooser.
  const localCall = (type, detail = {}) => {
    const requestId = crypto.randomUUID();
    window.parent.postMessage({type, requestId, ...detail}, '*');
    return requestId;
  };
  window.__ACU_RUNTIME_LOCAL__ = {
    chooseFolder: initial => localCall('acu:office-folder-picker', {initial: initial || ''}),
    discoverHistory: () => localCall('acu:office-history-discover'),
    importHistory: sourceId => localCall('acu:office-history-import', {sourceId}),
  };
  const locationInput = () => [...document.querySelectorAll('input')].find(input => {
    const text = [input.getAttribute('aria-label'), input.getAttribute('placeholder'), input.getAttribute('name'), input.getAttribute('id'), input.closest('label')?.textContent, input.parentElement?.textContent].join(' ').toLowerCase();
    return /location|path|folder|目录|路径|位置/.test(text);
  });
  const folderPickerRequests = new Map();
  const requestFolder = (initial, target) => {
    const requestId = localCall('acu:office-folder-picker', {initial: initial || '', target});
    folderPickerRequests.set(requestId, target);
  };
  const selectLocationPath = path => {
    const flow = document.querySelector('[data-testid="add-project-flow"]');
    const trigger = flow?.querySelector('[data-testid="add-project-flow-location"]');
    if (!trigger) return;
    trigger.click();
    const deadline = Date.now() + 3000;
    const choose = () => {
      const search = [...document.querySelectorAll('input')].find(input => /Search folders|搜索文件夹/.test(input.getAttribute('placeholder') || ''));
      if (!search) {
        if (Date.now() < deadline) setTimeout(choose, 50);
        return;
      }
      const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')?.set;
      setter?.call(search, path);
      search.dispatchEvent(new Event('input', {bubbles: true}));
      search.dispatchEvent(new Event('change', {bubbles: true}));
      const pick = () => {
        const row = [...document.querySelectorAll('[data-testid^="add-project-flow-folder-"]')].find(item => (item.textContent || '').includes(path));
        if (row) row.click();
        else if (Date.now() < deadline) setTimeout(pick, 50);
      };
      setTimeout(pick, 80);
    };
    choose();
  };
  document.addEventListener('click', event => {
    const button = event.target?.closest?.('button,[role="button"]');
    if (button?.matches?.('[data-acu-folder-browse-location],[data-testid="add-project-flow-browse"]')) return;
    const input = locationInput();
    if (!button || !input) return;
    const label = (button.textContent || '').trim().toLowerCase();
    if (!/browse|浏览|选择文件夹|选择目录/.test(label)) return;
    event.preventDefault();
    event.stopImmediatePropagation();
    localCall('acu:office-folder-picker', {initial: input.value || ''});
  }, true);
  window.addEventListener('message', event => {
    if (event.source !== window.parent || !event.data?.type?.startsWith('acu:office-') || !event.data.requestId) return;
    if (event.data.type === 'acu:office-folder-picked') {
      const target = folderPickerRequests.get(event.data.requestId) || 'existing';
      folderPickerRequests.delete(event.data.requestId);
      if (!event.data.path) return;
      if (target === 'location') {
        selectLocationPath(event.data.path);
      } else {
        const input = locationInput();
        if (!input) return;
        const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')?.set;
        setter?.call(input, event.data.path);
        input.dispatchEvent(new Event('input', {bubbles: true}));
        input.dispatchEvent(new Event('change', {bubbles: true}));
        input.dispatchEvent(new Event('blur', {bubbles: true}));
      }
    }
    if (event.data.type === 'acu:office-history-discover-result') {
      const old = document.querySelector('[data-acu-local-history]');
      old?.remove();
      const panel = document.createElement('section');
      panel.dataset.acuLocalHistory = '1';
      panel.style.cssText = 'position:fixed;z-index:2147483647;right:18px;bottom:18px;width:min(460px,calc(100vw - 36px));max-height:70vh;overflow:auto;padding:16px;background:var(--color-background,#fff);color:var(--color-foreground,#222);border:1px solid currentColor;border-radius:8px;box-shadow:0 12px 40px #0004';
      const sources = Array.isArray(event.data.sources) ? event.data.sources : [];
      const title = document.createElement('strong');
      title.textContent = '本机历史';
      panel.append(title);
      if (!sources.length) {
        const empty = document.createElement('p');
        empty.textContent = '没有发现可用的本机历史目录。';
        panel.append(empty);
      }
      for (const source of sources) {
        const row = document.createElement('div');
        row.style.cssText = 'display:flex;gap:8px;align-items:center;margin-top:10px';
        const label = document.createElement('span');
        const state = source.state === 'available' ? String(source.records || 0) + ' 条记录' : source.state === 'empty' ? '目录为空' : source.state === 'authorization-required' ? '等待授权' : '未找到目录';
        label.textContent = (source.agent || source.origin) + ' · ' + state + (source.readOnly ? ' · 只读' : '');
        label.style.flex = '1';
        row.append(label);
        if (source.canAuthorize && ['available', 'authorization-required'].includes(source.state)) {
          const button = document.createElement('button');
          button.type = 'button';
          button.textContent = '授权此目录';
          button.addEventListener('click', () => localCall('acu:office-history-authorize', {sourceId: source.id}));
          row.append(button);
        } else if (source.authorized && ['available', 'empty', 'missing'].includes(source.state)) {
          const button = document.createElement('button');
          button.type = 'button';
          button.textContent = '取消授权';
          button.addEventListener('click', () => localCall('acu:office-history-revoke', {sourceId: source.id}));
          row.append(button);
        } else if (source.canImport && source.state === 'available') {
          const button = document.createElement('button');
          button.type = 'button';
          button.textContent = '接回本机';
          button.addEventListener('click', () => localCall('acu:office-history-import', {sourceId: source.id}));
          row.append(button);
        }
        panel.append(row);
      }
      const close = document.createElement('button');
      close.type = 'button';
      close.textContent = '关闭';
      close.style.marginTop = '14px';
      close.addEventListener('click', () => panel.remove());
      panel.append(close);
      document.body.append(panel);
    }
    if (event.data.type === 'acu:office-history-import-result') {
      const message = document.querySelector('[data-acu-local-history]');
      if (message) {
        const note = document.createElement('p');
        note.textContent = event.data.error || '已接回 ' + (event.data.imported || 0) + ' 项本机记录。';
        message.prepend(note);
      }
    }
    if (event.data.type === 'acu:office-history-authorize-result') {
      const message = document.querySelector('[data-acu-local-history]');
      if (message) {
        const note = document.createElement('p');
        note.textContent = event.data.error || '已授权，Runtime 正在重新打开 Paseo 原生导入会话。';
        message.prepend(note);
      }
    }
    if (event.data.type === 'acu:office-history-revoke-result') {
      const message = document.querySelector('[data-acu-local-history]');
      if (message) {
        const note = document.createElement('p');
        note.textContent = event.data.error || '已取消授权，Runtime 正在关闭外部 Agent 目录。';
        message.prepend(note);
      }
    }
  });
  const installHistoryEntry = () => {
    if (document.querySelector('[data-acu-history-entry]')) return;
    const trigger = [...document.querySelectorAll('button,[role="button"]')].find(button => /import session|导入会话/i.test(button.textContent || ''));
    if (!trigger?.parentElement) return;
    const button = document.createElement('button');
    button.type = 'button';
    button.dataset.acuHistoryEntry = '1';
    button.textContent = '发现本机历史';
    button.addEventListener('click', () => localCall('acu:office-history-discover'));
    trigger.parentElement.append(button);
  };
  new MutationObserver(installHistoryEntry).observe(document.documentElement, {subtree: true, childList: true});
  installHistoryEntry();
  // The browser build omits Paseo's Electron-only Browse control even for the
  // local host. Keep the official form and add the same local-only action so
  // Runtime can delegate it to the trusted desktop parent.
  const installFolderBrowse = () => {
    const flow = document.querySelector('[data-testid="add-project-flow"]');
    if (!flow) return;
    const location = flow.querySelector('[data-testid="add-project-flow-location"]');
    if (location) {
      if (flow.querySelector('[data-acu-folder-browse-location]')) return;
      const button = document.createElement('button');
      button.type = 'button';
      button.dataset.acuFolderBrowseLocation = '1';
      button.setAttribute('aria-label', '浏览父目录');
      button.textContent = '浏览';
      button.style.cssText = 'flex:0 0 auto;width:auto;min-width:4.5rem;padding:0 0.65rem;white-space:nowrap';
      button.addEventListener('click', () => requestFolder(location.innerText || '', 'location'));
      const row = document.createElement('div');
      row.dataset.acuFolderBrowseLocationRow = '1';
      row.style.cssText = 'display:flex;align-items:stretch;gap:0.5rem;width:100%;min-width:0';
      location.replaceWith(row);
      location.style.flex = '1 1 auto';
      location.style.minWidth = '0';
      row.append(location, button);
      return;
    }
    const input = flow.querySelector('[data-testid="add-project-flow-input"]');
    if (!input || flow.querySelector('[data-testid="add-project-flow-browse"]')) return;
    const button = document.createElement('button');
    button.type = 'button';
    button.dataset.testid = 'add-project-flow-browse';
    button.setAttribute('aria-label', '浏览文件夹');
    button.textContent = '浏览';
    button.style.cssText = 'flex:0 0 auto;width:auto;min-width:4.5rem;padding:0 0.65rem;white-space:nowrap';
    button.addEventListener('click', () => requestFolder(input.value || '', 'existing'));
    input.style.flex = '1 1 auto';
    input.parentElement?.append(button);
  };
  new MutationObserver(installFolderBrowse).observe(document.documentElement, {subtree: true, childList: true});
  installFolderBrowse();
  const localizeFolderFlow = () => {
    const flow = document.querySelector('[data-testid="add-project-flow"]');
    if (!flow) return;
    const labels = new Map([['Add project', '添加项目'], ['Existing', '已有项目'], ['Clone', '克隆'], ['New folder', '新建文件夹'], ['Name', '名称'], ['Location', '位置'], ['Create project', '创建项目'], ['Open project', '打开项目'], ['Search folders and enter a path', '搜索文件夹或输入路径'], ['No folders yet', '暂无文件夹'], ['Use this folder', '使用此文件夹']]);
    const walker = document.createTreeWalker(flow, NodeFilter.SHOW_TEXT);
    while (walker.nextNode()) {
      const node = walker.currentNode;
      const replacement = labels.get(node.nodeValue.trim());
      if (replacement) node.nodeValue = node.nodeValue.replace(node.nodeValue.trim(), replacement);
    }
  };
  new MutationObserver(localizeFolderFlow).observe(document.documentElement, {subtree: true, childList: true, characterData: true});
  localizeFolderFlow();
  const settingsKey = "@paseo:app-settings";
  const onboardingKey = "@paseo:onboarding";
  try {
    const stored = JSON.parse(localStorage.getItem(settingsKey) || "{}");
    if (!stored.language || stored.language === "system") {
      stored.language = "zh-CN";
    }
    if (!stored.theme) stored.theme = "system";
    localStorage.setItem(settingsKey, JSON.stringify(stored));
  } catch (_) {
    localStorage.setItem(settingsKey, JSON.stringify({language: "zh-CN", theme: "system"}));
  }
  try {
    if (!localStorage.getItem(onboardingKey)) localStorage.setItem(onboardingKey, JSON.stringify({completedAt: new Date().toISOString()}));
  } catch (_) {}
  document.documentElement.lang = "zh-CN";
  window.__ACU_RUNTIME_NATIVE__ = true;
  window.__PASEO_INITIAL_DAEMON_CONNECTION__ = {listen: window.location.host, useTls: window.location.protocol === "https:"};
  // Never rewrite links, project names or conversation content.
  const labels = [
    ['devices-relay-row', '中继', 'Paseo 中继（第三方，重启后关闭）'],
    ['pair-or-invite-enable-relay', '启用中继', '启用 Paseo 中继（第三方）'],
    ['devices-password-row', '由 PASEO_PASSWORD 设置', '由 ACU 管理，配对请用“连接其他设备”'],
  ];
  const brand = () => {
    if (document.title !== "ACU 对话") document.title = "ACU 对话";
    for (const [id, from, to] of labels) {
      const row = document.querySelector('[data-testid="' + id + '"]');
      if (!row) continue;
      const walker = document.createTreeWalker(row, NodeFilter.SHOW_TEXT);
      while (walker.nextNode()) {
        const node = walker.currentNode;
        if (node.nodeValue === from) node.nodeValue = to;
      }
    }
  };
  let scheduled = false;
  new MutationObserver(() => {
    if (scheduled) return;
    scheduled = true;
    requestAnimationFrame(() => { scheduled = false; brand(); });
  }).observe(document.documentElement, {subtree: true, childList: true, characterData: true});
  brand();
})();
</script>
<style id="acu-runtime-compat">
[data-testid="settings-host-section-mcp-server"], [data-testid="settings-host-section-daemon"],
[data-testid="settings-host-section-api-keys"] { display: none !important; }
</style>`

func (b *officeBridge) close() {
	b.revision.Add(1)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stop()
}
func (b *officeBridge) stop() {
	if b.proxy != nil {
		_ = b.proxy.Close()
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
		_ = b.cmd.Process.Kill()
		<-b.done
	}
	b.cmd = nil
}
func officeDir() string {
	if dir := os.Getenv("ACU_OFFICE_DIR"); filepath.IsAbs(dir) {
		return dir
	}
	if officePackageSHA != "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			return ""
		}
		return filepath.Join(cache, "ACURuntime", "office", officePackageSHA)
	}
	exe, _ := os.Executable()
	if runtime.GOOS == "darwin" {
		return filepath.Join(filepath.Dir(exe), "..", "Resources", "office")
	}
	return filepath.Join(filepath.Dir(exe), "office")
}

func officeCodexPath(dir string) (string, error) {
	names := []string{"codex"}
	if runtime.GOOS == "windows" {
		names = []string{"codex.exe", "codex.cmd", "codex"}
	}
	if configured := strings.TrimSpace(os.Getenv("ACU_CODEX_PATH")); configured != "" {
		if validCodexExecutable(configured) {
			return configured, nil
		}
		return "", fmt.Errorf("Magpie 管理的 Codex CLI 不可用: %s", configured)
	}
	for _, name := range names {
		if system, err := exec.LookPath(name); err == nil {
			return system, nil
		}
	}
	for _, name := range names {
		for _, candidate := range officeCodexCandidates(dir, name) {
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return candidate, nil
			}
		}
	}
	return "", fmt.Errorf("未找到可用的 Codex CLI。请先在 Magpie 中安装或更新 Codex CLI 后重试")
}

func officeClaudePath(dir string) string {
	names := []string{"claude"}
	if runtime.GOOS == "windows" {
		names = []string{"claude.exe", "claude"}
	}
	for _, name := range names {
		if system, err := exec.LookPath(name); err == nil {
			return system
		}
	}
	platform, architecture := runtime.GOOS, runtime.GOARCH
	if platform == "windows" {
		platform = "win32"
	}
	if architecture == "amd64" {
		architecture = "x64"
	}
	for _, name := range names {
		for _, candidate := range []string{
			filepath.Join(dir, "node_modules", "@anthropic-ai", "claude-agent-sdk-"+platform+"-"+architecture, name),
			filepath.Join(dir, "node_modules", "@anthropic-ai", "claude-agent-sdk-"+platform+"-"+architecture+"-musl", name),
		} {
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return candidate
			}
		}
	}
	return ""
}

func officeCodexCandidates(dir, name string) []string {
	home, _ := os.UserHomeDir()
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		local = filepath.Join(home, "AppData", "Local")
	}
	var candidates []string
	if runtime.GOOS == "windows" {
		for _, base := range []string{
			filepath.Join(local, "Programs", "Codex"),
			filepath.Join(local, "Programs", "OpenAI", "Codex"),
			filepath.Join(local, "Microsoft", "WinGet", "Packages"),
			filepath.Join(os.Getenv("APPDATA"), "npm"),
		} {
			candidates = append(candidates, filepath.Join(base, name), filepath.Join(base, "codex.cmd"))
		}
	} else {
		candidates = append(candidates,
			filepath.Join(home, ".local", "bin", name),
			filepath.Join(home, ".npm-global", "bin", name),
			filepath.Join(home, ".volta", "bin", name),
			filepath.Join("/opt", "homebrew", "bin", name),
			filepath.Join("/usr", "local", "bin", name),
		)
	}
	return candidates
}

// officeCodexBridgeScript is a deliberately small app-server transport shim.
// Paseo 0.23.2 does not expose sourceKinds on its thread/list request, while
// Codex defaults that request to only cli/vscode sources.  Keep the workaround
// outside Paseo and Codex: the shim changes only that request's selection
// parameters and forwards every other byte and process argument unchanged.
const officeCodexBridgeScript = `import { spawn } from "node:child_process";

const executable = process.env.ACU_CODEX_REAL_PATH;
if (!executable) {
  console.error("ACU_CODEX_REAL_PATH is required");
  process.exit(127);
}

const child = spawn(executable, process.argv.slice(2), {
  env: process.env,
  shell: process.platform === "win32",
  stdio: ["pipe", "pipe", "inherit"],
});
child.on("error", error => {
  console.error(error?.message || String(error));
  process.exitCode = 127;
});
child.stdout.on("data", chunk => process.stdout.write(chunk));
child.on("close", (code, signal) => {
  if (signal) process.kill(process.pid, signal);
  else process.exitCode = code ?? 0;
});

let pending = "";
const sourceKinds = ["cli", "vscode", "exec", "appServer"];
process.stdin.setEncoding("utf8");
process.stdin.on("data", chunk => {
  pending += chunk;
  for (;;) {
    const newline = pending.indexOf("\n");
    if (newline < 0) break;
    const line = pending.slice(0, newline);
    pending = pending.slice(newline + 1);
    let outgoing = line;
    try {
      const request = JSON.parse(line);
      if (request?.method === "thread/list" && request.params && typeof request.params === "object" && !Array.isArray(request.params)) {
        const params = { ...request.params };
        const existing = Array.isArray(params.sourceKinds) ? params.sourceKinds : [];
        params.sourceKinds = [...new Set([...existing, ...sourceKinds])];
        // An empty list is Codex's documented "default provider only" mode;
        // an explicit empty array asks for every configured model provider.
        params.modelProviders = [];
        outgoing = JSON.stringify({ ...request, params });
      }
    } catch (_) {
      // App-server uses JSONL. Preserve unknown/non-JSON lines for forwards
      // compatibility with older CLIs and diagnostics.
    }
    child.stdin.write(outgoing + "\n");
  }
});
process.stdin.on("end", () => {
  if (pending) child.stdin.write(pending);
  child.stdin.end();
});
`

func officePrepareCodexBridge(root, realPath string) (string, error) {
	if strings.TrimSpace(realPath) == "" {
		return "", nil
	}
	directory := filepath.Join(root, ".acu-codex-bridge")
	if err := os.MkdirAll(directory, 0700); err != nil {
		return "", fmt.Errorf("创建 Codex 本机会话兼容目录失败: %w", err)
	}
	script := filepath.Join(directory, "codex-bridge.mjs")
	if err := officeWriteIfMissing(script, []byte(officeCodexBridgeScript), 0700); err != nil {
		return "", fmt.Errorf("写入 Codex 本机会话兼容脚本失败: %w", err)
	}
	if runtime.GOOS == "windows" {
		launcher := filepath.Join(directory, "codex.cmd")
		content := []byte("@echo off\r\n\"%ACU_OFFICE_NODE%\" \"%~dp0codex-bridge.mjs\" %*\r\n")
		if err := officeWriteIfMissing(launcher, content, 0700); err != nil {
			return "", fmt.Errorf("写入 Codex 本机启动器失败: %w", err)
		}
	} else {
		launcher := filepath.Join(directory, "codex")
		content := []byte("#!/bin/sh\nexec \"$ACU_OFFICE_NODE\" \"$(dirname \"$0\")/codex-bridge.mjs\" \"$@\"\n")
		if err := officeWriteIfMissing(launcher, content, 0700); err != nil {
			return "", fmt.Errorf("写入 Codex 本机启动器失败: %w", err)
		}
	}
	return directory, nil
}

func officeConfigHash(config piConfig) string {
	return officeReceipt(config.BaseURL + "\x00" + config.CodexPath + "\x00" + strings.Join(config.Models, "\x00"))
}

type officeStartupOutput struct {
	mu   sync.Mutex
	tail bytes.Buffer
}

func (output *officeStartupOutput) Write(data []byte) (int, error) {
	const limit = 12 << 10
	output.mu.Lock()
	defer output.mu.Unlock()
	if len(data) >= limit {
		output.tail.Reset()
		output.tail.Write(data[len(data)-limit:])
	} else {
		output.tail.Next(max(0, output.tail.Len()+len(data)-limit))
		output.tail.Write(data)
	}
	return len(data), nil
}

func (output *officeStartupOutput) failure(cause error, password string) error {
	output.mu.Lock()
	defer output.mu.Unlock()
	detail := strings.TrimSpace(strings.ToValidUTF8(output.tail.String(), "�"))
	if detail == "" {
		return cause
	}
	return fmt.Errorf("%w\n%s", cause, strings.ReplaceAll(detail, password, "[redacted]"))
}

func (b *officeBridge) start(ctx context.Context, root, scope string) error {
	revision := b.revision.Load()
	b.stop()
	if err := os.MkdirAll(root, 0700); err != nil {
		return fmt.Errorf("创建 ACU 对话工作区失败: %w", err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("读取用户目录失败: %w", err)
	}
	workspace, err := prepareOfficeProfile(root, home, b.gateway, b.models)
	if err != nil {
		return err
	}
	dir := officeDir()
	name := "node"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	nodePath := filepath.Join(dir, "bin", name)
	if _, statErr := os.Stat(nodePath); statErr != nil {
		return fmt.Errorf("启动 ACU 对话运行环境失败: %w", statErr)
	}
	searchPath := os.Getenv("PATH")
	codexBridge, err := officePrepareCodexBridge(root, b.codexPath)
	if err != nil {
		return err
	}
	pathEntries := make([]string, 0, 3)
	if codexBridge != "" {
		pathEntries = append(pathEntries, codexBridge)
	}
	if validCodexExecutable(b.codexPath) {
		pathEntries = append(pathEntries, filepath.Dir(b.codexPath))
	}
	if claudePath := officeClaudePath(dir); claudePath != "" {
		pathEntries = append(pathEntries, filepath.Dir(claudePath))
	}
	if searchPath != "" {
		pathEntries = append(pathEntries, searchPath)
	}
	searchPath = strings.Join(pathEntries, string(os.PathListSeparator))
	codexHome, claudeConfig := officeAgentConfigDirs(root)
	destination, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("分配 ACU 对话服务端口失败: %w", err)
	}
	daemonURL := "http://" + destination.Addr().String()
	_ = destination.Close()
	proxyListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("打开 ACU 对话本地代理失败: %w", err)
	}
	started := false
	defer func() {
		if !started {
			b.stop()
			_ = proxyListener.Close()
		}
	}()
	passwordBytes := make([]byte, 32)
	if _, err := rand.Read(passwordBytes); err != nil {
		return fmt.Errorf("初始化 ACU 对话本地认证失败: %w", err)
	}
	password := hex.EncodeToString(passwordBytes)
	frameToken := secret()
	proxyHost := proxyListener.Addr().String()
	gateway := b.gateway
	target, _ := url.Parse(daemonURL)
	proxy := httputil.NewSingleHostReverseProxy(target)
	originalDirector := proxy.Director
	proxy.Director = func(request *http.Request) {
		originalDirector(request)
		request.Header.Del("Authorization")
		if request.URL.Path == "/ws" && strings.EqualFold(request.Header.Get("Upgrade"), "websocket") {
			request.Header.Del("Sec-WebSocket-Protocol")
			request.Header.Set("Authorization", "Bearer "+password)
		}
		request.Header.Del("Cookie")
		request.Header.Del("Accept-Encoding")
		request.Host = target.Host
		request.Header.Set("Origin", target.Scheme+"://"+target.Host)
	}
	proxy.ModifyResponse = func(response *http.Response) error {
		if response.StatusCode == http.StatusSwitchingProtocols {
			response.Header.Set("Sec-WebSocket-Protocol", "acu")
			return nil
		}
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
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if r.Host != proxyHost || (origin != "" && origin != "http://"+proxyHost) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			http.Error(w, "invalid local origin", http.StatusForbidden)
			return
		}
		protocol, token, _ := strings.Cut(r.Header.Get("Sec-WebSocket-Protocol"), ",")
		if r.Header.Get("Upgrade") != "" && (r.URL.Path != "/ws" || origin == "" || protocol != "acu" || strings.TrimSpace(token) != frameToken) {
			http.Error(w, "invalid local session", http.StatusForbidden)
			return
		}
		proxy.ServeHTTP(w, r)
	})}
	cmd := exec.Command(nodePath, filepath.Join(dir, "paseo.mjs"))
	cmd.Dir = root
	cmd.Env = append(cmd.Environ(),
		"HOME="+root, "USERPROFILE="+root, "CODEX_HOME="+codexHome,
		"ACU_CODEX_REAL_PATH="+b.codexPath, "ACU_OFFICE_NODE="+nodePath,
		"PI_CODING_AGENT_DIR="+filepath.Join(root, ".pi"),
		"CLAUDE_CONFIG_DIR="+claudeConfig,
		"PATH="+searchPath,
		"PASEO_HOME="+root, "PASEO_LISTEN="+destination.Addr().String(),
		"PASEO_WEB_UI_ENABLED=1", "PASEO_MCP_ENABLED=0",
		"PASEO_DEFAULT_WORKSPACE="+workspace,
		"OPENAI_BASE_URL="+gateway, "OPENAI_API_KEY="+piToken,
		"ANTHROPIC_BASE_URL="+strings.TrimSuffix(gateway, "/v1"), "ANTHROPIC_API_KEY="+piToken,
	)
	var output officeStartupOutput
	cmd.Stdout, cmd.Stderr = &output, &output
	cmd.WaitDelay = time.Second
	hideProcess(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("打开 ACU 对话进程输入失败: %w", err)
	}
	if err = cmd.Start(); err != nil {
		stdin.Close()
		return fmt.Errorf("启动 ACU 对话运行环境失败: %w", err)
	}
	done := make(chan struct{})
	var exitErr error
	go func() {
		exitErr = cmd.Wait()
		close(done)
	}()
	b.scope, b.cmd, b.stdin, b.done = scope, cmd, stdin, done
	if _, err := io.WriteString(stdin, password+"\n"); err != nil {
		return fmt.Errorf("初始化 ACU 对话本地认证失败: %w", err)
	}
	// A cold launch initializes the bundled terminal worker, database and
	// native providers before /api/status starts listening.
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	client := &http.Client{Timeout: 500 * time.Millisecond}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	var probeErr error
	for {
		if revision != b.revision.Load() {
			return context.Canceled
		}
		request, _ := http.NewRequestWithContext(ctx, http.MethodGet, daemonURL+"/api/status", nil)
		request.Header.Set("Authorization", "Bearer "+password)
		response, requestErr := client.Do(request)
		if requestErr == nil {
			response.Body.Close()
			if response.StatusCode == http.StatusOK {
				b.proxy, b.listener, b.url, b.frameToken = server, proxyListener, "http://"+proxyHost, frameToken
				b.startedHash = b.configHash
				go server.Serve(proxyListener)
				started = true
				return nil
			}
			probeErr = fmt.Errorf("本地状态接口返回 HTTP %d", response.StatusCode)
		} else if ctx.Err() == nil {
			probeErr = requestErr
		}
		select {
		case <-done:
			return output.failure(errors.Join(errors.New("Paseo 服务在启动期间退出"), exitErr), password)
		case <-ctx.Done():
			return output.failure(fmt.Errorf("等待 Paseo 本地服务就绪失败: %w", errors.Join(ctx.Err(), probeErr)), password)
		case <-ticker.C:
		}
	}
}

func (b *officeBridge) call(ctx context.Context, root, scope string, config piConfig, revision uint64) (map[string]any, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if revision != b.revision.Load() {
		return nil, context.Canceled
	}
	b.gateway, b.models, b.codexPath = config.BaseURL, config.Models, config.CodexPath
	b.configHash = officeConfigHash(config)
	if b.cmd != nil {
		select {
		case <-b.done:
			b.cmd = nil
		default:
		}
	}
	if b.cmd == nil || b.scope != scope || b.startedHash != b.configHash {
		if err := b.start(ctx, root, scope); err != nil {
			return nil, fmt.Errorf("ACU 对话启动失败: %w", err)
		}
		done := b.done
		go func() {
			<-done
			b.mu.Lock()
			defer b.mu.Unlock()
			if b.cmd != nil && b.done == done {
				b.revision.Add(1)
				b.stop()
			}
		}()
	}
	return map[string]any{"url": b.url, "frameToken": b.frameToken}, nil
}

type officeInput struct {
	Action    string          `json:"action"`
	Provider  string          `json:"provider"`
	Initial   string          `json:"initial"`
	SourceID  string          `json:"sourceId"`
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
	case "release":
		host.office.mu.Lock()
		if input.ID != "" && host.office.url == input.ID {
			host.office.stop()
		}
		host.office.mu.Unlock()
		host.json(w, http.StatusOK, map[string]bool{"ok": true})
		return
	case "pick-folder":
		if host.pickLocalDirectory == nil || !host.desktop {
			host.json(w, http.StatusNotImplemented, map[string]string{"error": "本机文件夹选择器仅在 Runtime 桌面窗口中可用"})
			return
		}
		initial := strings.TrimSpace(input.Initial)
		if !filepath.IsAbs(initial) {
			initial = ""
		} else if info, err := os.Stat(initial); err != nil || !info.IsDir() {
			initial = ""
		}
		folder, err := host.pickLocalDirectory(r.Context(), initial)
		if err != nil {
			host.json(w, http.StatusInternalServerError, map[string]string{"error": "无法打开本机文件夹选择器"})
			return
		}
		if folder == "" {
			host.json(w, http.StatusOK, map[string]any{"cancelled": true})
			return
		}
		if !filepath.IsAbs(folder) {
			host.json(w, http.StatusInternalServerError, map[string]string{"error": "文件夹路径无效"})
			return
		}
		host.json(w, http.StatusOK, map[string]string{"path": filepath.Clean(folder)})
		return
	case "url", "send", "list", "get", "permission", "cancel", "folder":
	default:
		fail("未知操作")
		return
	}
	if host.prepareOffice(w) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 75*time.Second)
	defer cancel()
	revision := host.office.revision.Load()
	account := host.account.snapshot()
	started := time.Now()
	connection := host.connection(ctx)
	localOnly := input.Action != "send"
	if input.Action == "url" && input.Provider == "" {
		input.Provider = connection.Provider
	}
	if !localOnly && (account.Pending || account.Restoring || account.ConnectingKey || account.KeyRequired || input.Provider == "") {
		fail("请先在工作台登录 ACU 或配置 API Key")
		return
	}
	type cliProbe struct {
		path     string
		duration time.Duration
	}
	cli := make(chan cliProbe, 1)
	go func() {
		probeStart := time.Now()
		probeCtx, stop := context.WithTimeout(ctx, 750*time.Millisecond)
		defer stop()
		path := host.nativeCodexPath(probeCtx)
		if path == "" {
			path, _ = officeCodexPath(officeDir())
		}
		cli <- cliProbe{path, time.Since(probeStart)}
	}()
	var masked string
	config := piConfig{}
	var err error
	if input.Provider != "" {
		config, err = host.gatewayConfig(ctx, input.Provider, &masked, connection)
	}
	configDuration := time.Since(started)
	if err != nil {
		fail(err.Error())
		return
	}
	probe := <-cli
	config.CodexPath = probe.path
	home, err := os.UserConfigDir()
	if err != nil {
		detail := fmt.Sprintf("无法打开本地对话目录: %v", err)
		log.Print(detail)
		fail(detail)
		return
	}
	// Local history belongs to this OS user. Credentials and request routing stay
	// in the current connection; they never participate in the profile path.
	root := officeLocalProfile(home)
	scope := "local"
	if err := officePrepareLocalProfile(root, filepath.Dir(root)); err != nil {
		fail(err.Error())
		return
	}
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
	daemonStart := time.Now()
	result, err := host.office.call(ctx, root, scope, config, revision)
	w.Header().Set("Server-Timing", fmt.Sprintf("magpie;dur=%d, cli;dur=%d, paseo;dur=%d", configDuration.Milliseconds(), probe.duration.Milliseconds(), time.Since(daemonStart).Milliseconds()))
	if err != nil {
		log.Print(err)
		host.json(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		return
	}
	current := host.account.snapshot()
	if (!localOnly && (account.Identity != current.Identity || account.Selected != current.Selected)) || revision != host.office.revision.Load() {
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

// officeProfileScope keeps cloud account data stable across Runtime restarts.
// A cloud account uses only the verified account ID; neither the temporary
// login nonce nor the API credential/mask/selected Key belongs in its scope.
// Manual-key profiles have no cloud identity, so retain their existing
// provider+mask isolation rather than merging unrelated local Keys.
func officeProfileScope(account accountView, provider, masked string) string {
	identity, key := account.OfficeIdentity, ""
	if identity == "" {
		identity, key = account.Identity, masked
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(identity+"\x00"+key+"\x00"+provider)))[:32]
}

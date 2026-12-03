package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

const nativeGPTProbeURL = "https://chatgpt.com/backend-api/codex/responses"

type nativeGPTProxyChange struct {
	Dir     string `json:"dir"`
	Account string `json:"account"`
	Before  string `json:"before"`
	Applied string `json:"applied"`
}

type nativeGPTProxyView struct {
	Enabled   bool   `json:"enabled"`
	Supported bool   `json:"supported"`
	Message   string `json:"message,omitempty"`
}

func nativeGPTProxyURL(raw string) *url.URL {
	u, ok := parseNetworkProxy(strings.TrimSpace(raw))
	if !ok || u.User != nil || u.ForceQuery || (u.Scheme != "http" && u.Scheme != "https") {
		return nil
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 {
		return nil
	}
	if strings.EqualFold(u.Hostname(), "localhost") {
		u.Host = "127.0.0.1:" + u.Port()
	}
	if !loopback(u.Hostname()) {
		return nil
	}
	u.Path, u.RawPath = "", ""
	return u
}

func clashProxyAddresses(root string) []string {
	if root == "" {
		return nil
	}
	const app = "io.github.clash-verge-rev.clash-verge-rev"
	var result []string
	for _, config := range []string{"verge.yaml", "clash-verge.yaml", "config.yaml"} {
		data, err := readNetworkFile(filepath.Join(root, app, config), 256<<10)
		if err != nil {
			continue
		}
		var ports struct {
			VergeMixed int  `yaml:"verge_mixed_port"`
			VergeHTTP  int  `yaml:"verge_port"`
			HTTPOn     bool `yaml:"verge_http_enabled"`
			Mixed      int  `yaml:"mixed-port"`
			HTTP       int  `yaml:"port"`
		}
		if yaml.Unmarshal(data, &ports) != nil {
			continue
		}
		if !ports.HTTPOn {
			ports.VergeHTTP = 0
		}
		for _, n := range []int{ports.VergeMixed, ports.VergeHTTP, ports.Mixed, ports.HTTP} {
			if n > 0 && n <= 65535 {
				result = append(result, "http://127.0.0.1:"+strconv.Itoa(n))
			}
		}
	}
	return result
}

func nativeGPTProxyCandidates(ctx context.Context, configured ...string) []*url.URL {
	if address, _, ok := systemNetworkProxy(ctx); ok {
		configured = append(configured, address)
	}
	for _, name := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy"} {
		configured = append(configured, os.Getenv(name))
	}
	if root, err := os.UserConfigDir(); err == nil {
		configured = append(configured, clashProxyAddresses(root)...)
	}
	var out []*url.URL
	seen := map[string]bool{}
	for _, raw := range configured {
		if u := nativeGPTProxyURL(raw); u != nil && !seen[u.String()] {
			out = append(out, u)
			seen[u.String()] = true
		}
	}
	return out
}

// Test the official origin through the candidate, without forwarding account
// data or following redirects. This checks transport, not model completion.
func probeNativeGPTProxy(ctx context.Context, proxy *url.URL) bool {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = http.ProxyURL(proxy)
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, nativeGPTProbeURL, nil)
	if err != nil {
		return false
	}
	res, err := client.Do(req)
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusMethodNotAllowed || res.StatusCode == http.StatusOK
}

type nativeGPTKernel struct {
	Version string `json:"version"`
	Dir     string `json:"dir"`
	Gateway string `json:"gateway"`
	Proxy   string `json:"proxy"`
}

func (host *server) nativeGPTKernel(ctx context.Context) (nativeGPTKernel, error) {
	var s nativeGPTKernel
	endpoint, err := host.kernel.target("/")
	if err != nil || !loopback(endpoint.Hostname()) || host.kernel.exchange(ctx, http.MethodGet, "/api/settings", nil, &s) != nil {
		return s, errors.New("本机 Magpie 未就绪，请重试")
	}
	version := strings.TrimPrefix(s.Version, "v")
	// An existing standalone copy can still be the last qualified kernel.
	if version != strings.TrimPrefix(kernelVersion, "v") && version != "0.1.5066" {
		return s, errors.New("当前 Magpie 版本未通过代理配置兼容验证")
	}
	if strings.HasPrefix(s.Dir, "~/") || strings.HasPrefix(s.Dir, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return s, errors.New("无法确认 Magpie 本地配置目录")
		}
		s.Dir = filepath.Join(home, s.Dir[2:])
	}
	if !filepath.IsAbs(s.Dir) {
		return s, errors.New("无法确认 Magpie 本地配置目录")
	}
	s.Dir, err = filepath.EvalSymlinks(s.Dir)
	if err != nil {
		return s, errors.New("无法确认 Magpie 本地配置目录")
	}
	return s, nil
}

type nativeGPTProvider struct {
	ID      string `json:"id"`
	Proxy   string `json:"proxy"`
	Account struct {
		Agent  string `json:"agent"`
		User   string `json:"user"`
		Logins []struct {
			User   string `json:"user"`
			Active bool   `json:"active"`
		} `json:"logins"`
	} `json:"account"`
}

func (p nativeGPTProvider) activeAccount() string {
	for _, l := range p.Account.Logins {
		if l.Active && strings.EqualFold(l.User, p.Account.User) {
			return strings.ToLower(strings.TrimSpace(l.User))
		}
	}
	return ""
}

func (host *server) nativeGPTProvider(ctx context.Context) (nativeGPTProvider, error) {
	var listing struct{ Providers []nativeGPTProvider }
	if err := host.kernel.exchange(ctx, http.MethodGet, "/api/providers", nil, &listing); err != nil {
		return nativeGPTProvider{}, err
	}
	for _, p := range listing.Providers {
		if p.ID == "codex" && p.Account.Agent == "codex" && p.Account.User != "" {
			return p, nil
		}
	}
	return nativeGPTProvider{}, errors.New("未找到 Magpie 中的原生 ChatGPT 登录")
}

// The native Save API accepts the existing stored subscription fields. Read
// those instead of rebuilding a provider from the catalog's display fields.
func nativeGPTProviderRecord(dir string) (map[string]json.RawMessage, map[string]string, error) {
	var stored struct{ Providers []map[string]json.RawMessage }
	data, err := readNetworkFile(filepath.Join(dir, "providers.json"), 16<<20)
	if err != nil && !os.IsNotExist(err) || err == nil && json.Unmarshal(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}), &stored) != nil {
		return nil, nil, errors.New("无法读取 Magpie 的代理配置，未修改")
	}
	for _, fields := range stored.Providers {
		if fieldString(fields, "id") != "codex" {
			continue
		}
		proxies := map[string]string{}
		if raw := fields["accountProxies"]; len(raw) != 0 && json.Unmarshal(raw, &proxies) != nil {
			return nil, nil, errors.New("无法读取 Codex 账号代理，未修改")
		}
		if proxies == nil {
			proxies = map[string]string{}
		}
		return fields, proxies, nil
	}
	return map[string]json.RawMessage{"id": json.RawMessage(`"codex"`)}, map[string]string{}, nil
}

func (host *server) setNativeGPTProxy(ctx context.Context, change nativeGPTProxyChange, from, to string) (bool, error) {
	s, err := host.nativeGPTKernel(ctx)
	if err != nil || s.Dir != change.Dir {
		return false, errors.New("当前 Magpie 实例与记录不一致，未修改")
	}
	fields, proxies, err := nativeGPTProviderRecord(s.Dir)
	if err != nil || proxies[change.Account] != from {
		return false, err
	}
	p, err := host.nativeGPTProvider(ctx)
	if err != nil {
		return false, err
	}
	if to == change.Applied && p.activeAccount() != change.Account {
		return false, errors.New("当前 ChatGPT 账号已切换，未修改")
	}
	fields, proxies, err = nativeGPTProviderRecord(s.Dir)
	if err != nil || proxies[change.Account] != from {
		return false, err
	}
	if to == "" {
		delete(proxies, change.Account)
	} else {
		proxies[change.Account] = to
	}
	fields["accountProxies"], _ = json.Marshal(proxies)
	saveErr := host.kernel.exchange(ctx, http.MethodPost, "/api/provider/save", fields, nil)
	_, saved, err := nativeGPTProviderRecord(s.Dir)
	if err == nil && saved[change.Account] == to {
		return true, nil
	}
	if saveErr != nil {
		return false, saveErr
	}
	return false, errors.New("未能确认 Magpie 已保存代理配置")
}

func (host *server) nativeGPTChange() (nativeGPTProxyChange, error) {
	var change nativeGPTProxyChange
	data, err := readNetworkFile(host.nativeGPTProxyFile, 16<<10)
	if os.IsNotExist(err) {
		return change, nil
	}
	if err != nil || json.Unmarshal(data, &change) != nil || !filepath.IsAbs(change.Dir) || change.Account == "" || nativeGPTProxyURL(change.Applied) == nil {
		return change, errors.New("无法读取代理撤回记录，未修改 Magpie")
	}
	return change, nil
}

func (host *server) nativeGPTProxySettings(w http.ResponseWriter, r *http.Request) {
	view := nativeGPTProxyView{Supported: host.desktop && host.nativeGPTProxyFile != ""}
	if !view.Supported {
		view.Message = "仅在受支持的桌面 Runtime 中可用"
		host.json(w, 200, view)
		return
	}
	host.nativeGPTProxyMu.Lock()
	defer host.nativeGPTProxyMu.Unlock()
	change, err := host.nativeGPTChange()
	view.Enabled = change.Applied != ""
	if err == nil && r.Method == http.MethodGet && view.Enabled {
		_, live, readErr := nativeGPTProviderRecord(change.Dir)
		if readErr == nil && live[change.Account] != change.Applied {
			view.Message = "Magpie 中的代理已更改；关闭开关不会覆盖现有设置"
		}
	}
	if err == nil && r.Method == http.MethodPost {
		var input struct{ Enabled *bool }
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 256)).Decode(&input) != nil || input.Enabled == nil {
			host.json(w, 400, map[string]string{"error": "无效的代理开关请求"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 18*time.Second)
		defer cancel()
		if *input.Enabled && !view.Enabled {
			view, err = host.enableNativeGPTProxy(ctx, view)
		} else if !*input.Enabled && view.Enabled {
			view, err = host.disableNativeGPTProxy(ctx, view, change)
		}
	}
	if err != nil {
		view.Message = err.Error()
	}
	host.json(w, 200, view)
}

func (host *server) enableNativeGPTProxy(ctx context.Context, view nativeGPTProxyView) (nativeGPTProxyView, error) {
	s, err := host.nativeGPTKernel(ctx)
	if err != nil {
		return view, err
	}
	state, err := host.kernel.readState(ctx)
	if err != nil {
		return view, err
	}
	a := setupAgentFrom(state, "codex")
	if !a.Wired {
		return view, errors.New("请先将 Codex 接入 ACU")
	}
	if a.Drift != nil && a.Drift.Kind == "proxied" {
		return view, errors.New("Codex 未能直连本机 Magpie；此开关只调整 Magpie 到 OpenAI 的连接")
	}
	p, err := host.nativeGPTProvider(ctx)
	if err != nil {
		return view, err
	}
	account := p.activeAccount()
	if account == "" {
		return view, errors.New("无法确认当前原生 ChatGPT 账号，未修改")
	}
	_, proxies, err := nativeGPTProviderRecord(s.Dir)
	if err != nil {
		return view, err
	}
	before := proxies[account]
	if before != "" && before != "direct" {
		return view, errors.New("账号已有自定义代理，已保留原设置")
	}
	gateway, _ := url.Parse(s.Gateway)
	probe := host.nativeGPTProxyProbe
	if probe == nil {
		probe = probeNativeGPTProxy
	}
	var applied string
	for _, u := range nativeGPTProxyCandidates(ctx, p.Proxy, s.Proxy) {
		if gateway == nil || gateway.Hostname() == "" || u.Port() == gateway.Port() {
			continue
		}
		if probe(ctx, u) {
			applied = u.String()
			break
		}
		if ctx.Err() != nil {
			break
		}
	}
	if applied == "" {
		return view, errors.New("未找到可访问 OpenAI 的本机 HTTP / Mixed 代理；没有修改配置")
	}
	change := nativeGPTProxyChange{Dir: s.Dir, Account: account, Before: before, Applied: applied}
	data, _ := json.Marshal(change)
	if os.MkdirAll(filepath.Dir(host.nativeGPTProxyFile), 0700) != nil || writeNetworkFile(host.nativeGPTProxyFile, data, nil) != nil {
		return view, errors.New("无法保存代理撤回记录，未修改")
	}
	changed, err := host.setNativeGPTProxy(ctx, change, before, applied)
	if !changed {
		// A failed response may still have committed the write. Keep ownership
		// if the result cannot be read, so a later off action can recover it.
		_, live, readErr := nativeGPTProviderRecord(s.Dir)
		if readErr == nil && live[account] != applied {
			if os.Remove(host.nativeGPTProxyFile) == nil {
				return view, errors.New("代理未应用：Magpie 配置已变化或保存失败")
			}
		}
		view.Enabled = true
		return view, errors.New("代理写入未获确认；撤回记录已保留")
	}
	view.Enabled = true
	view.Message = "已应用到当前 Codex 账号"
	return view, err
}

func (host *server) disableNativeGPTProxy(ctx context.Context, view nativeGPTProxyView, change nativeGPTProxyChange) (nativeGPTProxyView, error) {
	changed, err := host.setNativeGPTProxy(ctx, change, change.Applied, change.Before)
	if err != nil {
		return view, err
	}
	if os.Remove(host.nativeGPTProxyFile) != nil {
		return view, errors.New("无法清除代理撤回记录，请重试")
	}
	view.Enabled = false
	if changed {
		view.Message = "已撤回兼容代理"
	} else {
		view.Message = "保留 Magpie 中现有的代理设置"
	}
	return view, nil
}

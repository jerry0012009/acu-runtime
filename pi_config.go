package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const piVendor = "acu-runtime-magpie"
const piToken = "magpie-pi-desktop" // A loopback client identifier, never the cloud key.

type piConfig struct {
	BaseURL string
	Models  []string
}

func (host *server) piConfig(ctx context.Context, provider string) (piConfig, error) {
	return host.gatewayConfig(ctx, provider, nil)
}

func (host *server) gatewayConfig(ctx context.Context, provider string, masked *string) (piConfig, error) {
	a := host.account.snapshot()
	if a.ConnectingKey || a.KeyRequired || provider == "" {
		return piConfig{}, errors.New("请先在工作台登录 ACU 或配置 API Key")
	}
	view := host.connection(ctx)
	if view.Error != "" {
		return piConfig{}, errors.New(view.Error)
	}
	var config piConfig
	for _, choice := range view.Choices {
		if choice.ID != provider {
			continue
		}
		if masked != nil {
			*masked = choice.Masked
		}
		for _, model := range choice.Models {
			id := provider + "/" + model
			if model == "acu-auto" {
				config.Models = append([]string{id}, config.Models...)
			} else {
				config.Models = append(config.Models, id)
			}
		}
		break
	}
	if len(config.Models) == 0 {
		return piConfig{}, errors.New("请在工作台连接 ACU 并启用可用模型")
	}
	var settings struct{ Gateway string }
	if err := host.kernel.exchange(ctx, "GET", "/api/settings", nil, &settings); err != nil {
		return piConfig{}, err
	}
	u, err := url.Parse(settings.Gateway)
	if err != nil || u.Scheme != "http" || !loopback(u.Hostname()) || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return piConfig{}, errors.New("请检查工作台的 ACU 内核地址")
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 {
		return piConfig{}, errors.New("请检查工作台的 ACU 内核端口")
	}
	// Do not forward the management cookie or follow redirects from a local port.
	client := http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, _ := http.NewRequestWithContext(ctx, "GET", u.String()+"/", nil)
	res, err := client.Do(req)
	if err == nil {
		defer res.Body.Close()
		var info servingKernel
		if res.StatusCode == 200 && json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&info) == nil && info.Name == "magpie" && info.Version != "" {
			config.BaseURL = u.String() + "/v1"
			return config, nil
		}
	}
	return piConfig{}, errors.New("ACU 内核还未就绪，请在工作台检查连接后重试")
}

func piDataDir(home, configDir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(configDir, "PI-Desktop", "storage-location.json"))
	if os.IsNotExist(err) {
		return filepath.Join(home, ".pi-desktop"), nil
	}
	var prefs struct {
		Version int
		Roots   struct{ Data, Browser string }
		Pending json.RawMessage
	}
	if err == nil && json.Unmarshal(data, &prefs) == nil && prefs.Version == 1 && prefs.Pending == nil && filepath.IsAbs(prefs.Roots.Data) && filepath.IsAbs(prefs.Roots.Browser) {
		info, err := os.Stat(prefs.Roots.Data)
		if err == nil && info.IsDir() {
			return prefs.Roots.Data, nil
		}
	}
	return "", errors.New("请先从应用程序打开 PI-Desktop，检查数据目录或完成迁移，再退出并重试")
}

type piCall func(method string, params, result any) error

func ensureDefaultPiWorkspace(call piCall, home string) error {
	var workspace struct {
		Workspace *struct {
			Path string
		}
	}
	if err := call("workspace.get", map[string]any{}, &workspace); err != nil {
		return err
	}
	if workspace.Workspace != nil && strings.TrimSpace(workspace.Workspace.Path) != "" {
		return nil
	}
	var listed struct {
		Projects []json.RawMessage
	}
	if err := call("projects.list", map[string]any{}, &listed); err != nil {
		return err
	}
	if len(listed.Projects) > 0 {
		return nil
	}
	base := home
	documents := filepath.Join(home, "Documents")
	if info, err := os.Stat(documents); err == nil && info.IsDir() {
		base = documents
	}
	target := filepath.Join(base, "ACU对话")
	if err := os.MkdirAll(target, 0755); err != nil {
		return err
	}
	if err := call("workspace.set", map[string]any{"path": target}, nil); err != nil {
		return err
	}
	return nil
}

// Use the installed client's own protocol and secret store. Close stdin and
// wait for the writer to exit before handing the profile back to Electron.
func withPiCore(ctx context.Context, app piApp, dir string, use func(piCall) error) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, app.core)
	hideProcess(cmd)
	cmd.Env = appendEnvironment("PI_DESKTOP_DATA_DIR", dir)
	if app.plugins != "" {
		cmd.Env = append(cmd.Env, "PI_DESKTOP_BUILTIN_PLUGINS_DIR="+app.plugins)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	scan := bufio.NewScanner(out)
	scan.Buffer(make([]byte, 64<<10), 16<<20)
	var id int
	call := func(method string, params, result any) error {
		id++
		if err := json.NewEncoder(in).Encode(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
			return err
		}
		for scan.Scan() {
			var frame struct {
				ID            int
				Result, Error json.RawMessage
			}
			if err := json.Unmarshal(scan.Bytes(), &frame); err != nil {
				return err
			}
			if frame.ID != id {
				continue
			}
			if frame.Error != nil || frame.Result == nil {
				return errors.New("PI-Desktop 拒绝了配置请求：" + method)
			}
			if result == nil {
				return nil
			}
			return json.Unmarshal(frame.Result, result)
		}
		return io.ErrUnexpectedEOF
	}
	if err = call("app.handshake", map[string]int{"protocolVersion": 11}, nil); err == nil {
		err = use(call)
	}
	in.Close()
	if waitErr := cmd.Wait(); err == nil {
		err = waitErr
	}
	return err
}

type piProvider struct {
	ID, VendorKey, OwnerPluginID, BaseURL, APIStyle, AuthKind string
	Enabled, HasSecret                                        bool
	Models                                                    []map[string]any
}

func syncPiProvider(call piCall, config piConfig) error {
	var list struct{ Providers []piProvider }
	if err := call("providers.list", map[string]bool{"includeDisabled": true}, &list); err != nil {
		return err
	}
	var current piProvider
	for _, p := range list.Providers {
		if p.VendorKey == piVendor && p.OwnerPluginID == "" {
			if current.ID != "" || p.ID == "" {
				return errors.New("无法确认 ACU 配置归属")
			}
			current = p
		}
	}
	// Retain per-model customizations (aliases, context limits, thinking levels).
	existing := map[string]map[string]any{}
	var ids []string
	for _, m := range current.Models {
		id, _ := m["id"].(string)
		existing[id] = m
		ids = append(ids, id)
	}
	var key struct{ Value string }
	if current.HasSecret {
		if err := call("providers.getSecret", map[string]string{"id": current.ID}, &key); err != nil {
			return err
		}
	}
	if current.BaseURL != config.BaseURL || !current.Enabled || key.Value != piToken || current.APIStyle != "chat_completions" || current.AuthKind != "api_key_and_base_url" || !slices.Equal(ids, config.Models) {
		models := make([]map[string]any, 0, len(config.Models))
		for _, id := range config.Models {
			m := existing[id]
			if m == nil {
				m = map[string]any{"id": id}
			}
			models = append(models, m)
		}
		params := map[string]any{"baseUrl": config.BaseURL, "models": models, "defaultModelId": config.Models[0], "authKind": "api_key_and_base_url", "apiStyle": "chat_completions"}
		if key.Value != piToken {
			params["secretValue"] = piToken
		}
		method := "providers.create"
		if current.ID == "" {
			params["name"], params["vendorKey"] = "ACU", piVendor
		} else {
			method = "providers.update"
			params["id"], params["enabled"] = current.ID, true
		}
		var saved struct{ Provider piProvider }
		if err := call(method, params, &saved); err != nil {
			return err
		}
		current = saved.Provider
		if current.ID == "" || !current.Enabled || !current.HasSecret || current.BaseURL != config.BaseURL || len(current.Models) != len(config.Models) {
			return errors.New("PI-Desktop 未保存 ACU 模型")
		}
	}
	var settings struct{ DefaultProviderID, DefaultModelID string }
	if err := call("settings.get", struct{}{}, &settings); err != nil {
		return err
	}
	if (settings.DefaultProviderID == "" && settings.DefaultModelID == "") || (settings.DefaultProviderID == current.ID && !slices.Contains(config.Models, settings.DefaultModelID)) {
		return call("settings.set", map[string]string{"defaultProviderId": current.ID, "defaultModelId": config.Models[0]}, nil)
	}
	return nil
}

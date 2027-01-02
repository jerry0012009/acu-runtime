package main

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed web/*
var assets embed.FS

var supportedAgents = []struct{ ID, Name, Config string }{
	{"codex", "Codex", ".codex/config.toml"},
	{"claude", "Claude Code", ".claude/settings.json"},
	{"workbuddy", "WorkBuddy", ".workbuddy/models.json"},
	{"hermes", "Hermes", ".hermes/config.yaml"},
}

type agentView struct {
	ID              string             `json:"id"`
	Name            string             `json:"name"`
	Detected        bool               `json:"detected"`
	Config          bool               `json:"configFound"`
	Connected       bool               `json:"connected"`
	Model           string             `json:"model"`
	Source          string             `json:"source"`
	Path            string             `json:"path,omitempty"`
	CanConnect      bool               `json:"canConnect"`
	NeedsRepair     bool               `json:"needsRepair"`
	DriftKind       string             `json:"driftKind,omitempty"`
	RestartRequired bool               `json:"restartRequired"`
	RestartKinds    []string           `json:"restartKinds,omitempty"`
	ModelOptions    []agentModelOption `json:"modelOptions,omitempty"`
	Roles           []agentRole        `json:"roles,omitempty"`
	Catalog         *agentCatalog      `json:"catalog,omitempty"`
	CatalogError    string             `json:"catalogError,omitempty"`
	// LoginMode is a pointer so an explicit empty value (the kernel's default
	// ChatGPT mode) is serialized as "" while a missing field stays absent.
	LoginMode    *string           `json:"loginMode,omitempty"`
	LoginOptions []loginModeOption `json:"loginOptions,omitempty"`
}

// loginModeOption is one of the kernel's own Codex login modes. Value is the
// kernel identifier and must reach /api/set unchanged; Label is display text.
type loginModeOption struct {
	Value string `json:"value"`
	Label string `json:"label,omitempty"`
}

type agentModelOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Ref   string `json:"ref,omitempty"`
	Group string `json:"group,omitempty"`
}

type kernelState struct {
	onReady         func(context.Context)
	stopRequested   bool
	mu              sync.Mutex
	exe             string
	endpoint        *url.URL
	key             string
	client          *http.Client
	stream          *http.Client
	process         *exec.Cmd
	processDone     chan struct{}
	enforceVersion  bool
	externalUpdate  string
	externalVersion string
	starting        bool

	lastErr    string
	phase      string
	downloaded int64
	total      int64
}

type server struct {
	office                 officeBridge
	officePackage          officeDownload
	pickLocalDirectory     func(context.Context, string) (string, error)
	kernel                 *kernelState
	token                  string
	host                   string
	web                    http.Handler
	desktop                bool
	background             bool
	quitRequests           chan struct{}
	desktopActions         chan desktopAction
	lifecycle              context.Context
	account                accountState
	accountFile            string
	accountFileMu          sync.Mutex
	networkMu              sync.Mutex
	networkFile            string
	networkChecked         bool
	networkChecking        bool
	networkRevision        uint64
	networkMessage         string
	nativeGPTProxyMu       sync.Mutex
	nativeGPTProxyFile     string
	nativeGPTProxyProbe    func(context.Context, *url.URL) bool
	prices                 priceCache
	modelProbes            billingProbeCache
	loginRequests          chan loginTicket
	cloudTransport         http.RoundTripper
	update                 updateState
	capabilityMu           sync.Mutex
	toolSetup              toolSetupState
	videoPreparation       videoPreparationState
	recommendationMu       sync.Mutex
	recommendationEvidence map[string]map[string]map[string]bool
	recommendationDropped  map[string]map[string]bool
	recommendationFile     string
	setKernelSetting       func(context.Context, string, string) error
	imageSkillSource       func() (string, error)
	videoToolPath          func(context.Context) (string, error)
	agentInstall           agentInstallState
	agentVersions          agentVersionCache
	pi                     piDesktop
	tapnow                 tapnowState
}

func secret() string {
	buffer := make([]byte, 32)
	if _, err := rand.Read(buffer); err != nil {
		panic(err)
	}
	return hex.EncodeToString(buffer)
}

func findKernel() string {
	if configured := os.Getenv("ACU_KERNEL_PATH"); configured != "" {
		if info, err := os.Stat(configured); err == nil && !info.IsDir() {
			return configured
		}
	}
	// The packaged CLI is the tested engine; a separately installed GUI can
	// be older even after Runtime's package was updated.
	if release, err := releaseFor(runtime.GOOS, runtime.GOARCH); err == nil {
		if executable, err := os.Executable(); err == nil {
			name := "acu-kernel"
			if runtime.GOOS == "windows" {
				name += ".exe"
			}
			bundled := filepath.Join(filepath.Dir(executable), "kernel", name)
			if verifyBundledKernel(bundled, release) {
				return bundled
			}
		}
		if verifyKernel(managedKernelPath(), release.sha256) {
			return managedKernelPath()
		}
	}
	home, _ := os.UserHomeDir()
	candidates := []string{}
	if runtime.GOOS == "windows" {
		candidates = append(candidates, filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "magpie", "magpie.exe"))
		registry := exec.Command("reg", "query", `HKCU\Software\Microsoft\Windows\CurrentVersion\App Paths\magpie.exe`, "/ve")
		hideProcess(registry)
		if output, err := registry.Output(); err == nil {
			if match := regexp.MustCompile(`REG_SZ\s+(.+)`).FindStringSubmatch(string(output)); len(match) == 2 {
				candidates = append(candidates, strings.TrimSpace(match[1]))
			}
		}
	} else if runtime.GOOS == "darwin" {
		for _, base := range []string{"/Applications", filepath.Join(home, "Applications")} {
			for _, name := range []string{"Magpie.app", "magpie.app"} {
				candidates = append(candidates, filepath.Join(base, name, "Contents", "MacOS", "magpie"))
			}
		}
	}
	if binary, err := exec.LookPath("magpie"); err == nil {
		candidates = append(candidates, binary)
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	if release, err := releaseFor(runtime.GOOS, runtime.GOARCH); err == nil && verifyKernel(managedKernelPath(), release.sha256) {
		return managedKernelPath()
	}
	return ""
}

func newKernel(endpoint string) (*kernelState, error) {
	jar, _ := cookiejar.New(nil)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.ResponseHeaderTimeout = 20 * time.Second
	state := &kernelState{exe: findKernel(), client: &http.Client{Jar: jar, Transport: transport, Timeout: 20 * time.Second}}
	state.client.CheckRedirect = func(request *http.Request, previous []*http.Request) error {
		if len(previous) > 4 || request.URL.Host != previous[0].URL.Host {
			return errors.New("refusing redirect outside local kernel")
		}
		return nil
	}
	streamTransport := transport.Clone()
	streamTransport.ResponseHeaderTimeout = 2 * time.Minute
	state.stream = &http.Client{Jar: jar, Transport: streamTransport, CheckRedirect: state.client.CheckRedirect}
	if endpoint != "" {
		parsed, err := url.Parse(endpoint)
		if err != nil || parsed.Scheme != "http" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") || !loopback(parsed.Hostname()) {
			return nil, errors.New("kernel URL must be a loopback HTTP origin")
		}
		state.endpoint, state.key = parsed, os.Getenv("ACU_KERNEL_KEY")
	}
	return state, nil
}

func loopback(host string) bool {
	address := net.ParseIP(host)
	return address != nil && address.IsLoopback()
}

func (kernel *kernelState) target(path string) (*url.URL, error) {
	kernel.mu.Lock()
	defer kernel.mu.Unlock()
	if kernel.endpoint == nil {
		return nil, errors.New("请先启动或连接内核控制通道")
	}
	result := *kernel.endpoint
	result.Path, result.RawQuery = path, ""
	return &result, nil
}

func (kernel *kernelState) authenticate(ctx context.Context) error {
	endpoint, err := kernel.target("/")
	if err != nil {
		return err
	}
	kernel.mu.Lock()
	key := kernel.key
	kernel.mu.Unlock()
	if key == "" {
		return nil
	}
	query := endpoint.Query()
	query.Set("k", key)
	endpoint.RawQuery = query.Encode()
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	response, err := kernel.client.Do(request)
	if err != nil {
		return errors.New("内核控制通道尚未就绪")
	}
	defer response.Body.Close()
	if response.StatusCode >= 400 {
		return fmt.Errorf("内核鉴权失败（HTTP %d）", response.StatusCode)
	}
	return nil
}

func (kernel *kernelState) readState(ctx context.Context) (map[string]json.RawMessage, error) {
	endpoint, err := kernel.target("/api/state")
	if err != nil {
		return nil, err
	}
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	response, err := kernel.client.Do(request)
	if err != nil {
		return nil, errors.New("无法读取内核；控制通道可能未启动")
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return nil, fmt.Errorf("内核状态读取失败（HTTP %d）", response.StatusCode)
	}
	var result map[string]json.RawMessage
	if err := json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(&result); err != nil {
		return nil, errors.New("内核接口不兼容：未返回可识别的状态")
	}
	if _, ok := result["agents"]; !ok {
		return nil, errors.New("内核状态缺少 agents 字段，请核对兼容版本")
	}
	if err := expandKernelOptions(result); err != nil {
		return nil, err
	}
	return result, nil
}

func (kernel *kernelState) begin(ctx context.Context) {
	kernel.mu.Lock()
	if kernel.starting {
		kernel.mu.Unlock()
		return
	}
	kernel.starting, kernel.lastErr, kernel.phase = true, "", "正在连接已有内核"
	kernel.mu.Unlock()
	go func() {
		startup, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		err := kernel.start(startup)
		kernel.mu.Lock()
		kernel.starting = false
		if err != nil {
			kernel.lastErr, kernel.phase = err.Error(), "连接未完成"
		} else {
			kernel.lastErr, kernel.phase = "", "已连接"
		}
		kernel.mu.Unlock()
		if err == nil && kernel.onReady != nil {
			go kernel.onReady(ctx)
		}
		if err == nil {
			kernel.scheduleNativeUpdate(ctx)
		}
	}()
}

func (kernel *kernelState) start(ctx context.Context) error {
	kernel.mu.Lock()
	if kernel.process != nil {
		kernel.mu.Unlock()
		return kernel.authenticate(ctx)
	}
	if kernel.endpoint != nil {
		kernel.mu.Unlock()
		return kernel.authenticate(ctx)
	}
	executable := kernel.exe
	kernel.mu.Unlock()
	if kernel.attachBrowserRecord(ctx, executable) {
		if kernel.enforceVersion {
			kernel.rememberExternalVersion(kernelVersion)
		}
		return nil
	}
	info, _ := readServingKernel(ctx)
	if executable == "" {
		installed, err := kernel.install(ctx)
		if err != nil {
			return err
		}
		executable = installed
		kernel.mu.Lock()
		kernel.exe = executable
		kernel.mu.Unlock()
	}
	if info.Version == "" && runtimeOwnedKernel(executable) {
		policy, cancelPolicy := context.WithTimeout(ctx, 20*time.Second)
		err := pauseKernelUpdates(policy, executable)
		if err == nil {
			err = prepareKernelDetection(policy, executable)
		}
		cancelPolicy()
		if err != nil {
			log.Print("Magpie startup preferences not applied; continuing with native defaults")
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	kernel.mu.Lock()
	kernel.phase = "正在启动控制通道"
	kernel.mu.Unlock()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	address := listener.Addr().String()
	listener.Close()
	endpoint, _ := url.Parse("http://" + address)
	key := secret()
	command := exec.Command(executable, "web", "--addr", address, "--no-open")
	hideProcess(command)
	command.Env = append(os.Environ(), "MAGPIE_WEB_KEY="+key)
	output := &kernelOutput{}
	command.Stdout, command.Stderr = output, io.Discard
	kernel.mu.Lock()
	if err := ctx.Err(); err != nil {
		kernel.mu.Unlock()
		return err
	}
	if kernel.stopRequested {
		kernel.mu.Unlock()
		return context.Canceled
	}
	if err := command.Start(); err != nil {
		kernel.mu.Unlock()
		return errors.New("无法启动已有内核的控制通道")
	}
	done := make(chan struct{})
	kernel.endpoint, kernel.key, kernel.process, kernel.processDone = endpoint, key, command, done
	kernel.lastErr = ""
	kernel.mu.Unlock()
	go func() {
		defer close(done)
		err := command.Wait()
		kernel.mu.Lock()
		if kernel.process == command {
			kernel.process, kernel.processDone = nil, nil
			if kernel.endpoint != nil && kernel.endpoint.Host == address {
				kernel.endpoint, kernel.key = nil, ""
			}
			if err != nil {
				kernel.lastErr = "控制通道进程已退出；未停止原有内核进程"
			}
		}
		kernel.mu.Unlock()
	}()
	for attempt := 0; attempt < 24; attempt++ {
		for _, link := range output.links() {
			probe, cancel := context.WithTimeout(ctx, time.Second)
			attached := kernel.attachExisting(probe, link)
			cancel()
			if attached {
				if kernel.enforceVersion {
					kernel.rememberExternalVersion(kernelVersion)
				}
				return nil
			}
		}
		probe, cancel := context.WithTimeout(ctx, time.Second)
		err := kernel.authenticate(probe)
		if err == nil {
			_, err = kernel.readState(probe)
		}
		cancel()
		if err == nil {
			if info.Version != "" && desktopVersionNewer(kernelVersion, info.Version) {
				kernel.noteNativeUpdate(nativeUpdateUnavailable)
			}
			return nil
		}
		select {
		case <-ctx.Done():
			kernel.close()
			return ctx.Err()
		case <-time.After(400 * time.Millisecond):
		}
	}
	kernel.close()
	return errors.New("控制通道启动超时；请检查内核版本或已有进程，不会切换 Agent")
}

func (kernel *kernelState) shutdown() {
	kernel.mu.Lock()
	kernel.stopRequested = true
	kernel.mu.Unlock()
	kernel.close()
}

func (kernel *kernelState) close() {
	kernel.mu.Lock()
	process, done := kernel.process, kernel.processDone
	kernel.mu.Unlock()
	if process != nil && process.Process != nil {
		if err := process.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			log.Print("未能停止 Runtime 启动的 ACU内核控制进程")
		}
		// Wait for our own waiter, never an attached external gateway. Do
		// not hand the installer an image still being torn down on Windows.
		if done != nil {
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				log.Print("等待 ACU内核控制进程退出超时")
			}
		}
	}
}

func (host *server) json(response http.ResponseWriter, status int, value any) {
	response.Header().Set("Content-Type", "application/json; charset=utf-8")
	response.Header().Set("Cache-Control", "no-store")
	response.WriteHeader(status)
	json.NewEncoder(response).Encode(value)
}

func (host *server) status(response http.ResponseWriter, request *http.Request) {
	home, _ := os.UserHomeDir()
	agents := make([]agentView, 0, len(supportedAgents))
	for _, agent := range supportedAgents {
		path := filepath.Join(home, filepath.FromSlash(agent.Config))
		if agent.ID == "hermes" && runtime.GOOS == "windows" {
			path = filepath.Join(os.Getenv("LOCALAPPDATA"), "hermes", "config.yaml")
		}
		_, err := os.Stat(path)
		agents = append(agents, agentView{ID: agent.ID, Name: agent.Name, Config: err == nil, Path: path})
	}
	kernel := host.kernel
	kernel.mu.Lock()
	exe, starting, lastErr := kernel.exe, kernel.starting, kernel.lastErr
	phase, downloaded, total := kernel.phase, kernel.downloaded, kernel.total
	externalUpdate := kernel.externalUpdate
	attached := kernel.endpoint != nil
	kernel.mu.Unlock()
	ready := false
	if attached && !starting {
		ctx, cancel := context.WithTimeout(request.Context(), 12*time.Second)
		defer cancel()
		if state, err := kernel.readState(ctx); err == nil {
			var current []struct {
				ID          string          `json:"id"`
				Wired       bool            `json:"wired"`
				Source      string          `json:"source"`
				Path        string          `json:"path"`
				CLIMissing  bool            `json:"cliMissing"`
				Import      string          `json:"import"`
				Drift       json.RawMessage `json:"drift"`
				Stale       int             `json:"stale"`
				AppRestart  json.RawMessage `json:"appRestart"`
				StaleCopies []struct {
					Kind string `json:"kind"`
				} `json:"staleCopies"`
				Models *struct {
					Listed int `json:"listed"`
				} `json:"models"`
				Fields []struct {
					Key     string `json:"key"`
					Value   string `json:"value"`
					Options []struct {
						Ref   string `json:"ref"`
						Value string `json:"value"`
						Label string `json:"label"`
						Group string `json:"group"`
					} `json:"options"`
				} `json:"fields"`
			}
			if json.Unmarshal(state["agents"], &current) == nil && current != nil {
				ready = true
				lastErr = ""
				// The login value is read again with presence, because the struct above
				// cannot tell a missing value from an explicit "".
				var loginProbe []struct {
					ID     string `json:"id"`
					Fields []struct {
						Key   string  `json:"key"`
						Value *string `json:"value"`
					} `json:"fields"`
				}
				_ = json.Unmarshal(state["agents"], &loginProbe)
				for index := range agents {
					for _, native := range current {
						if native.ID == agents[index].ID {
							agents[index].Detected, agents[index].Connected, agents[index].Source, agents[index].Path = !native.CLIMissing, native.Wired, native.Source, native.Path
							var drift agentDrift
							hasDrift := len(native.Drift) > 0 && string(native.Drift) != "null"
							_ = json.Unmarshal(native.Drift, &drift)
							agents[index].DriftKind = drift.Kind
							agents[index].NeedsRepair = hasDrift && drift.Kind != "bypassed"
							agents[index].RestartRequired = native.Stale > 0 || len(native.AppRestart) > 0 && string(native.AppRestart) != "null"
							if drift.Kind == "bypassed" {
								agents[index].RestartRequired = true
								agents[index].RestartKinds = append(agents[index].RestartKinds, "app")
							}
							if len(native.AppRestart) > 0 && string(native.AppRestart) != "null" {
								agents[index].RestartKinds = append(agents[index].RestartKinds, "app")
							}
							for _, copy := range native.StaleCopies {
								switch copy.Kind {
								case "app", "ide", "daemon", "embedded", "cli":
									agents[index].RestartKinds = append(agents[index].RestartKinds, copy.Kind)
								}
							}
							connectable := native.Models != nil && native.Models.Listed > 0
							for _, field := range native.Fields {
								if field.Key == "login" {
									for _, probe := range loginProbe {
										if probe.ID != native.ID {
											continue
										}
										for _, item := range probe.Fields {
											if item.Key == "login" && item.Value != nil {
												value := *item.Value
												agents[index].LoginMode = &value
											}
										}
									}
									for _, option := range field.Options {
										agents[index].LoginOptions = append(agents[index].LoginOptions, loginModeOption{Value: option.Value, Label: option.Label})
									}
								}
								switch field.Key {
								case "model", "small", "opus", "sonnet", "haiku", "fable", "subagent", "subagent_model", "memories":
									if field.Value != "" {
										role := agentRole{Key: field.Key, Value: field.Value}
										for _, option := range field.Options {
											if option.Value == field.Value {
												role.Ref, role.Name, role.Group = option.Ref, option.Label, option.Group
											}
										}
										agents[index].Roles = append(agents[index].Roles, role)
									}
								}
								if field.Key == "model" {
									agents[index].Model = field.Value
									for _, option := range field.Options {
										agents[index].ModelOptions = append(agents[index].ModelOptions, agentModelOption{Value: option.Value, Label: option.Label, Ref: option.Ref, Group: option.Group})
									}
								}
								for _, option := range field.Options {
									connectable = connectable || option.Ref != "" || option.Value == "magpie"
								}
							}
							agents[index].CanConnect = connectable && !native.CLIMissing && native.Import == ""
						}
					}
				}
			} else {
				lastErr = "内核未返回可识别的 Agent 列表，请检查配套内核版本后重试。"
			}
		} else {
			lastErr = err.Error()
		}
	}
	connection := connectionView{}
	var groups []routingGroupView
	if ready {
		ctx, cancel := context.WithTimeout(request.Context(), 12*time.Second)
		connection = host.connection(ctx)
		groups = host.modelInventory(ctx, agents)
		cancel()
	}
	host.json(response, 200, map[string]any{"version": appVersion, "pid": os.Getpid(), "platform": runtime.GOOS, "arch": runtime.GOARCH, "desktop": host.desktop, "kernelFound": exe != "", "kernelPath": exe, "ready": ready, "starting": starting, "phase": phase, "kernelUpdate": externalUpdate, "downloaded": downloaded, "downloadTotal": total, "error": lastErr, "agents": agents, "routingGroups": groups, "connection": connection, "account": host.account.snapshot(), "officeRevision": host.office.revision.Load(), "update": host.update.snapshot(host.desktop), "agentInstall": host.agentInstall.snapshot()})
}

func (host *server) proxy(response http.ResponseWriter, request *http.Request) {
	path := strings.TrimPrefix(request.URL.Path, "/kernel")
	if path == "" {
		path = "/"
	}
	if strings.Contains(path, "..") || strings.HasPrefix(path, "//") {
		http.Error(response, "invalid kernel path", 400)
		return
	}
	endpoint, err := host.kernel.target(path)
	if err != nil {
		http.Error(response, err.Error(), 503)
		return
	}
	endpoint.RawQuery = request.URL.RawQuery
	if endpoint.Query().Has("k") {
		http.Error(response, "kernel credentials cannot be supplied through the browser", 400)
		return
	}
	ctx := request.Context()
	upstream, err := http.NewRequestWithContext(ctx, request.Method, endpoint.String(), http.MaxBytesReader(response, request.Body, 8<<20))
	if err != nil {
		http.Error(response, "invalid request", 400)
		return
	}
	for _, name := range []string{"Content-Type", "Accept"} {
		if value := request.Header.Get(name); value != "" {
			upstream.Header.Set(name, value)
		}
	}
	upstream.Header.Set("Accept-Encoding", "identity")
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		upstream.Header.Set("Origin", endpoint.Scheme+"://"+endpoint.Host)
	}
	result, err := host.kernel.stream.Do(upstream)
	if err != nil {
		http.Error(response, "内核控制通道不可用", 502)
		return
	}
	defer result.Body.Close()
	for _, name := range []string{"Content-Type", "Content-Disposition"} {
		if value := result.Header.Get(name); value != "" {
			response.Header().Set(name, value)
		}
	}
	response.Header().Set("Cache-Control", "no-store")
	if request.Method == http.MethodPost && result.StatusCode == http.StatusOK && (strings.HasPrefix(path, "/api/provider/") || path == "/api/settings" || path == "/api/agents/cli/codex") {
		host.office.close()
	}
	if path == "/" && strings.Contains(result.Header.Get("Content-Type"), "text/html") {
		content, err := io.ReadAll(io.LimitReader(result.Body, (4<<20)+1))
		if err != nil || len(content) > 4<<20 {
			http.Error(response, "无法读取内核界面", 502)
			return
		}
		injection := `<script src="/ui/theme.js"></script><script src="/ui/kernel-host.js"></script><link rel="stylesheet" href="/ui/theme.css"><link rel="stylesheet" href="/ui/kernel-embed.css"><script src="/ui/kernel-bridge.js" defer></script>`
		html := strings.Replace(string(content), "</head>", injection+"</head>", 1)
		response.WriteHeader(result.StatusCode)
		io.WriteString(response, html)
		return
	}
	response.WriteHeader(result.StatusCode)
	if strings.HasPrefix(result.Header.Get("Content-Type"), "text/event-stream") {
		buffer := make([]byte, 32<<10)
		for {
			count, readErr := result.Body.Read(buffer)
			if count > 0 {
				if _, err := response.Write(buffer[:count]); err != nil {
					return
				}
				if flusher, ok := response.(http.Flusher); ok {
					flusher.Flush()
				}
			}
			if readErr != nil {
				return
			}
		}
	}
	io.Copy(response, result.Body)
}

func (host *server) ServeHTTP(response http.ResponseWriter, request *http.Request) {
	if request.Host != host.host {
		http.Error(response, "invalid host", 403)
		return
	}
	response.Header().Set("X-Content-Type-Options", "nosniff")
	response.Header().Set("Referrer-Policy", "no-referrer")
	response.Header().Set("X-Frame-Options", "SAMEORIGIN")
	response.Header().Set("Content-Security-Policy", "frame-ancestors 'self'")
	if origin := request.Header.Get("Origin"); origin != "" && origin != "http://"+host.host {
		http.Error(response, "cross-origin requests are forbidden", 403)
		return
	}
	if request.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(response, "cross-site requests are forbidden", 403)
		return
	}
	if strings.HasPrefix(request.URL.Path, "/runtime/") {
		if request.URL.Path == "/runtime/tapnow/native" {
			host.tapnowNativeAPI(response, request)
			return
		}
		if request.Method != http.MethodGet && request.Header.Get("X-ACU-Token") != host.token {
			host.json(response, 403, map[string]string{"error": "invalid local session"})
			return
		}
		switch {
		case request.URL.Path == "/runtime/office/local" && (request.Method == http.MethodGet || request.Method == http.MethodPost):
			host.officeLocalAPI(response, request)
		case request.Method == http.MethodPost && request.URL.Path == "/runtime/office":
			host.officeAPI(response, request)
		case host.desktop && request.Method == http.MethodPost && strings.HasPrefix(request.URL.Path, "/runtime/pi/"):
			host.piAPI(response, request)
		case strings.HasPrefix(request.URL.Path, "/runtime/tapnow"):
			host.tapnowAPI(response, request)
		case host.desktop && (request.Method == http.MethodGet || request.Method == http.MethodPost) && request.URL.Path == "/runtime/startup":
			host.startupSettings(response, request)
		case request.Method == http.MethodGet && request.URL.Path == "/runtime/agents/versions":
			host.agentVersionStatus(response, request)
		case (request.Method == http.MethodGet || request.Method == http.MethodPut || request.Method == http.MethodPost) && strings.HasPrefix(request.URL.Path, "/runtime/preferences/"):
			host.accountPreferences(response, request)
		case request.Method == http.MethodGet && request.URL.Path == "/runtime/billing/prices":
			host.modelPrices(response, request)
		case request.Method == http.MethodGet && request.URL.Path == "/runtime/billing/model-probe-summary":
			host.modelProbeSummary(response, request)
		case request.Method == http.MethodGet && request.URL.Path == "/runtime/billing/account":
			host.accountBilling(response, request)
		case request.Method == http.MethodPost && request.URL.Path == "/runtime/billing/redeem":
			host.redeemAccountCode(response, request)
		case request.Method == http.MethodPost && request.URL.Path == "/runtime/billing/store":
			host.openBillingStore(response, request)
		case request.Method == http.MethodPost && request.URL.Path == "/runtime/account/logout":
			if identity := request.Header.Get("X-ACU-Account-Identity"); identity != "" {
				if err := host.revokeAccountSession(request.Context(), identity); err != nil {
					host.json(response, http.StatusConflict, map[string]string{"error": err.Error()})
					return
				}
			} else {
				host.forgetAccount()
			}
			host.json(response, 200, map[string]bool{"ok": true})
		case (request.URL.Path == "/runtime/agents/install" && (request.Method == http.MethodGet || request.Method == http.MethodPost)) || (request.URL.Path == "/runtime/agents/install/cancel" && request.Method == http.MethodPost):
			host.agentInstaller(response, request)
		case request.URL.Path == "/runtime/capabilities" && (request.Method == http.MethodGet || request.Method == http.MethodPost):
			host.capabilities(response, request)
		case request.URL.Path == "/runtime/capabilities/refresh" && request.Method == http.MethodPost:
			host.refreshCapabilityModels(response, request)
		case request.URL.Path == "/runtime/capabilities/prepare" && (request.Method == http.MethodPost || request.Method == http.MethodGet):
			host.prepareCapabilities(response, request)
		case (request.Method == http.MethodGet && request.URL.Path == "/runtime/update") || (request.Method == http.MethodPost && (request.URL.Path == "/runtime/update/check" || request.URL.Path == "/runtime/update/install" || request.URL.Path == "/runtime/update/open-installer")):
			host.updates(response, request)
		case request.Method == http.MethodPost && request.URL.Path == "/runtime/desktop/action":
			host.desktopAction(response, request)
		case request.Method == http.MethodGet && request.URL.Path == "/runtime/status":
			host.status(response, request)
		case request.Method == http.MethodPost && request.URL.Path == "/runtime/account/login":
			host.beginAccountLogin(response, request)
		case request.Method == http.MethodPost && request.URL.Path == "/runtime/account/cancel":
			host.account.mu.Lock()
			host.account.ticket = loginTicket{}
			host.account.mu.Unlock()
			host.json(response, 200, map[string]bool{"ok": true})
		case request.Method == http.MethodPost && request.URL.Path == "/runtime/connection":
			host.configureACU(response, request)
		case (request.Method == http.MethodGet || request.Method == http.MethodPost) && request.URL.Path == "/runtime/network":
			host.networkSettings(response, request)
		case (request.Method == http.MethodGet || request.Method == http.MethodPost) && request.URL.Path == "/runtime/native-gpt-proxy":
			host.nativeGPTProxySettings(response, request)
		case request.Method == http.MethodPost && request.URL.Path == "/runtime/agents/configure":
			host.configureAgent(response, request)
		case request.Method == http.MethodPost && request.URL.Path == "/runtime/agents/configure-roles":
			host.configureRoles(response, request)
		case request.Method == http.MethodPost && request.URL.Path == "/runtime/models/prepare":
			host.prepareModels(response, request)
		case request.Method == http.MethodPost && request.URL.Path == "/runtime/models/recommendations/sync":
			host.syncRecommendations(response, request)
		case request.Method == http.MethodPost && request.URL.Path == "/runtime/agents/models":
			host.syncAgentModels(response, request)
		case request.Method == http.MethodPost && request.URL.Path == "/runtime/agents/workbuddy/reenable-models":
			host.reenableWorkBuddyModels(response, request)
		case request.Method == http.MethodPost && request.URL.Path == "/runtime/kernel/start":
			lifecycle := host.lifecycle
			if lifecycle == nil {
				lifecycle = context.Background()
			}
			host.kernel.begin(lifecycle)
			host.status(response, request)
		case request.Method == http.MethodPost && request.URL.Path == "/runtime/desktop/quit" && host.desktop:
			host.json(response, 200, map[string]bool{"ok": true})
			select {
			case host.quitRequests <- struct{}{}:
			default:
			}
		default:
			http.NotFound(response, request)
		}
		return
	}
	if request.URL.Path == "/" || request.URL.Path == "/panel" {
		if request.Method != http.MethodGet {
			response.WriteHeader(405)
			return
		}
		page := "web/index.html"
		if request.URL.Path == "/panel" {
			page = "web/panel.html"
		}
		body, _ := assets.ReadFile(page)
		response.Header().Set("Content-Type", "text/html; charset=utf-8")
		response.Header().Set("Cache-Control", "no-store")
		io.WriteString(response, strings.Replace(string(body), "__ACU_TOKEN__", host.token, 1))
		return
	}
	if strings.HasPrefix(request.URL.Path, "/ui/") {
		host.web.ServeHTTP(response, request)
		return
	}
	host.proxy(response, request)
}

func main() {
	os.Setenv("DO_NOT_TRACK", "1")
	os.Setenv("MAGPIE_NO_STATS", "1")
	if len(os.Args) == 3 && os.Args[1] == "--apply-mac-update" {
		if err := applyMacUpdate(os.Args[2]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if isTapnowNativeInvocation(os.Args) {
		_ = runTapnowNative(os.Args[1], os.Stdin, os.Stdout)
		return
	}
	address := flag.String("listen", "", "local interface address; a random port in the desktop app")
	endpoint := flag.String("kernel-url", "", "existing loopback kernel management origin")
	webMode := flag.Bool("web", !desktopEnabled, "developer browser mode instead of the native desktop window")
	tapnowReleaseCheck := flag.Bool("tapnow-release-check", false, "validate fixed TapNow ZIP identities")
	inspectPort := flag.Int("inspect-port", 0, "developer WebView inspection port; disabled by default")
	background := flag.Bool("background", false, "start in the tray at sign-in")
	installTo := flag.String("install-to", "", "installer-only destination directory")
	agentPackagesFrom := flag.String("agent-packages-from", "", "optional offline vendor packages beside the installer")
	agentPackagesJSON := flag.Bool("agent-packages-json", false, "print official desktop package metadata")
	releaseJSON := flag.Bool("kernel-release-json", false, "print the pinned kernel package metadata")
	flag.Parse()
	if *tapnowReleaseCheck {
		if err := checkTapnowRelease(); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *agentPackagesJSON {
		workbuddy, _ := workBuddyPackage(runtime.GOOS, runtime.GOARCH)
		chatgpt, _ := chatGPTPackage(runtime.GOOS, runtime.GOARCH)
		json.NewEncoder(os.Stdout).Encode(map[string]agentPackage{"workbuddy": workbuddy, "chatgpt": chatgpt})
		return
	}
	if *releaseJSON {
		release, err := releaseFor(runtime.GOOS, runtime.GOARCH)
		if err != nil {
			log.Fatal(err)
		}
		json.NewEncoder(os.Stdout).Encode(map[string]string{"version": kernelVersion, "name": release.name, "sha256": release.sha256})
		return
	}
	if *installTo != "" {
		if runtime.GOOS != "windows" {
			log.Fatal("this installer target is Windows-only")
		}
		executable, err := os.Executable()
		if err != nil {
			log.Fatal(err)
		}
		release, err := releaseFor(runtime.GOOS, runtime.GOARCH)
		if err != nil {
			log.Fatal(err)
		}
		if err := prepareInstallation(filepath.Dir(executable), *installTo, release); err != nil {
			log.Fatal(err)
		}
		if *agentPackagesFrom != "" {
			if err := copyOfflineAgentPackages(*agentPackagesFrom, *installTo); err != nil {
				log.Fatal(err)
			}
		}
		return
	}
	if *address == "" {
		*address = "127.0.0.1:0"
		if *webMode {
			*address = "127.0.0.1:4317"
		}
	}
	listenHost, _, err := net.SplitHostPort(*address)
	if err != nil || !loopback(listenHost) {
		log.Fatal("listen address must use a loopback IP")
	}
	kernel, err := newKernel(*endpoint)
	if err != nil {
		log.Fatal(err)
	}
	kernel.enforceVersion = desktopEnabled && *endpoint == "" && os.Getenv("ACU_KERNEL_PATH") == ""
	defer kernel.shutdown()
	if *endpoint != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := kernel.authenticate(ctx)
		cancel()
		if err != nil {
			log.Fatal(err)
		}
	}
	web, _ := fs.Sub(assets, "web")
	host := &server{kernel: kernel, token: secret(), host: *address, desktop: !*webMode, background: *background, quitRequests: make(chan struct{}, 1), desktopActions: make(chan desktopAction, 16), loginRequests: make(chan loginTicket, 1), web: http.StripPrefix("/ui/", http.FileServer(http.FS(web)))}
	listener, err := net.Listen("tcp", *address)
	if err != nil {
		log.Fatal(err)
	}
	host.host = listener.Addr().String()
	service := &http.Server{Handler: host, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 32 << 10}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	host.lifecycle = ctx
	if dataDirectory, err := os.UserConfigDir(); err == nil && kernel.enforceVersion {
		host.networkFile = filepath.Join(dataDirectory, "ACURuntime", "network.json")
		host.nativeGPTProxyFile = filepath.Join(dataDirectory, "ACURuntime", "native-gpt-proxy.json")
		host.recommendationFile = filepath.Join(dataDirectory, "ACURuntime", "recommendations.json")
		kernel.onReady = func(ctx context.Context) {
			host.refreshCodexDisplayName(ctx)
			if err := host.applyClaudeCompacts(ctx); err != nil {
				log.Print("ACU Claude compact recommendation not refreshed")
			}
			host.startNetworkCheck(ctx)
		}
	}
	defer stop()
	var shutdownOnce sync.Once
	shutdown := func() {
		shutdownOnce.Do(func() {
			stop()
			shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			service.Shutdown(shutdown)
			host.office.close()
			host.pi.mu.Lock()
			done := host.pi.done
			host.pi.mu.Unlock()
			if done != nil {
				select {
				case <-done:
				case <-shutdown.Done():
				}
			}
			kernel.close()
		})
	}
	defer shutdown()
	serviceErrors := make(chan error, 1)
	go func() { serviceErrors <- service.Serve(listener) }()
	if !*webMode {
		host.prepareOffice(nil)
		go host.maintainTapnowNative(ctx)
		if err := initializeStartup(); err != nil {
			log.Printf("开机自启动设置未完成：%v", err)
		}
		kernel.begin(ctx)
		if err := repairConnectedWorkBuddyPDF(); err != nil {
			log.Printf("WorkBuddy PDF 组件路径同步未完成：%v", err)
		}
		if err := runDesktop(ctx, host, "http://"+host.host, *inspectPort, host.quitRequests, shutdown); err != nil {
			log.Print(err)
		}
		return
	}
	log.Printf("ACU Runtime v%s developer web mode at http://%s", appVersion, host.host)
	select {
	case <-ctx.Done():
	case err := <-serviceErrors:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Print(err)
		}
	}
}

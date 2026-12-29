package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

type piStatus struct {
	Phase      string `json:"phase"`
	Installed  bool   `json:"installed"`
	Message    string `json:"message,omitempty"`
	Downloaded int64  `json:"downloaded"`
	Total      int64  `json:"total"`
}

type piDesktop struct {
	mu             sync.Mutex
	syncMu         sync.Mutex
	status         piStatus
	done           chan struct{}
	openAfter      bool
	queuedProvider string
	runTask        func(context.Context, string, string) (string, error)
}

func (host *server) piAPI(w http.ResponseWriter, r *http.Request) {
	action := strings.TrimPrefix(r.URL.Path, "/runtime/pi/")
	var input struct{ Provider string }
	switch action {
	case "status":
	case "open", "install", "sync":
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&input) != nil || input.Provider == "" {
			host.json(w, 400, map[string]string{"error": "请先在工作台登录 ACU 或配置 API Key"})
			return
		}
	default:
		http.NotFound(w, r)
		return
	}
	p := &host.pi
	p.mu.Lock()
	start := false
	if p.done == nil {
		installed := installedPi().core != ""
		if p.status.Installed != installed || p.status.Phase == "" {
			p.status = piStatus{Installed: installed, Phase: "idle"}
		}
		if action != "status" {
			start = true
		}
	} else if action == "open" || action == "install" || action == "sync" {
		if action != "sync" {
			p.openAfter = true
		}
		if input.Provider != "" {
			p.queuedProvider = input.Provider
		}
	}
	status := p.status
	p.mu.Unlock()
	if start {
		host.startPiTask(action, input.Provider)
		p.mu.Lock()
		status = p.status
		p.mu.Unlock()
	}
	host.json(w, 200, status)
}

func (host *server) startPiTask(action, provider string) bool {
	p := &host.pi
	p.mu.Lock()
	if p.done != nil {
		if action == "open" || action == "install" {
			p.openAfter = true
		}
		if provider != "" {
			p.queuedProvider = provider
		}
		p.mu.Unlock()
		return false
	}
	p.status = piStatus{Installed: installedPi().core != "", Phase: "checking"}
	p.done = make(chan struct{})
	p.openAfter = action == "open" || action == "install"
	p.queuedProvider = provider
	done := p.done
	p.mu.Unlock()
	go func() {
		ctx := host.lifecycle
		if ctx == nil {
			ctx = context.Background()
		}
		run := host.runPi
		p.mu.Lock()
		if p.runTask != nil {
			run = p.runTask
		}
		p.mu.Unlock()
		message, err := run(ctx, action, provider)
		p.mu.Lock()
		queuedProvider, queuedOpen := p.queuedProvider, p.openAfter
		p.mu.Unlock()
		if err == nil && queuedProvider != "" && provider == "" {
			followup := "sync"
			if queuedOpen {
				followup = "open"
			}
			message, err = run(ctx, followup, queuedProvider)
		}
		p.mu.Lock()
		p.status = piStatus{Installed: installedPi().core != "", Phase: "complete", Message: message}
		if err != nil {
			p.status.Phase, p.status.Message = "error", err.Error()
		}
		close(done)
		p.done = nil
		p.openAfter = false
		p.queuedProvider = ""
		p.mu.Unlock()
	}()
	return true
}

func (host *server) runPi(ctx context.Context, action, provider string) (string, error) {
	p := &host.pi
	phase := func(name string) { p.mu.Lock(); p.status.Phase = name; p.mu.Unlock() }
	app := installedPi()
	if app.core == "" {
		if action != "install" && action != "prepare" && action != "sync" && action != "open" {
			return "", errors.New("未找到 PI-Desktop，请先安装")
		}
		phase("downloading")
		archive, err := piInstaller(ctx, func(done, total int64) {
			p.mu.Lock()
			p.status.Downloaded, p.status.Total = done, total
			p.mu.Unlock()
		})
		if err != nil {
			return "", err
		}
		phase("installing")
		if app = installedPi(); app.core == "" {
			if running, err := piRunning(ctx); err != nil || running {
				return "", errors.New("请先完全退出 PI-Desktop 再安装")
			}
			if err := installPi(ctx, archive); err != nil {
				return "", err
			}
			app = installedPi()
			if app.core == "" {
				return "", errors.New("没有找到完整的 PI-Desktop，请检查安装后重新检测")
			}
		}
	}
	host.pi.mu.Lock()
	wantOpen := action == "open" || action == "install"
	if host.pi.queuedProvider != "" {
		provider = host.pi.queuedProvider
	}
	if host.pi.openAfter {
		wantOpen = true
	}
	host.pi.mu.Unlock()
	if provider == "" {
		return "对话工作区已准备", nil
	}
	host.pi.syncMu.Lock()
	defer host.pi.syncMu.Unlock()
	phase("syncing")
	config, err := host.piConfig(ctx, provider)
	if err != nil {
		return "", err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	root, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	if os.Getenv("PI_DESKTOP_DATA_DIR") != "" {
		return "", errors.New("检测到自定义 PI-Desktop 启动目录，请使用默认启动方式后重试")
	}
	dir, err := piDataDir(home, root)
	if err != nil {
		return "", err
	}
	running, err := piRunning(ctx)
	if err != nil {
		return "", errors.New("无法确认 PI-Desktop 是否已退出，请稍后重试")
	}
	// Never start a second host-core over the live profile. The receipt only
	// distinguishes a repeated activation from a pending configuration change.
	receipt := filepath.Join(root, "ACURuntime", "pi-desktop.sha256")
	data, _ := json.Marshal(config)
	want := fmt.Sprintf("%x", sha256.Sum256(append(data, dir...)))
	message := "已打开 PI-Desktop"
	if running {
		if action == "sync" {
			return "", errors.New("请先完全退出 PI-Desktop，再重新同步配置")
		}
		last, _ := os.ReadFile(receipt)
		if string(last) != want {
			message = "已切换到 PI-Desktop。请完全退出后再打开，以同步最新的 ACU 模型。"
		}
	} else {
		if err := withPiCore(ctx, app, dir, func(call piCall) error {
			if err := syncPiProvider(call, config); err != nil {
				return err
			}
			if err := ensureDefaultPiWorkspace(call, home); err != nil {
				log.Printf("PI-Desktop 默认工作区未设置：%v", err)
			}
			return nil
		}); err != nil {
			return "", errors.New("未能同步 ACU 模型，请确认 PI-Desktop 已完全退出且版本兼容，再重试")
		}
		if os.MkdirAll(filepath.Dir(receipt), 0700) == nil {
			_ = os.WriteFile(receipt, []byte(want), 0600)
		}
		if action == "sync" {
			return "ACU 模型已同步", nil
		}
	}
	if !wantOpen {
		return "ACU 模型已同步", nil
	}
	phase("opening")
	return message, openPi(ctx, app)
}

func (host *server) preparePiInBackground() {
	if !host.desktop || os.Getenv("ACU_PI_PREINSTALL") == "0" || os.Getenv("ACU_NATIVE_LOGIN_SMOKE") == "1" || slices.ContainsFunc(os.Args, func(arg string) bool { return strings.HasPrefix(arg, "-test.") }) {
		return
	}
	if installedPi().core == "" {
		host.startPiTask("prepare", "")
	}
}

// syncInstalledPi updates only the local PI provider. It deliberately refuses
// to install or open the client, so homepage setup never downloads a package
// or adds a second window to the user's flow.
func (host *server) syncInstalledPi(ctx context.Context, provider string) error {
	host.pi.syncMu.Lock()
	defer host.pi.syncMu.Unlock()
	app := installedPi()
	if app.core == "" {
		return errors.New("PI-Desktop 未就绪")
	}
	config, err := host.piConfig(ctx, provider)
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	root, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	dir, err := piDataDir(home, root)
	if err != nil {
		return err
	}
	if running, err := piRunning(ctx); err != nil || running {
		return errors.New("PI-Desktop 正在运行")
	}
	if err := withPiCore(ctx, app, dir, func(call piCall) error {
		if err := syncPiProvider(call, config); err != nil {
			return err
		}
		if err := ensureDefaultPiWorkspace(call, home); err != nil {
			log.Printf("PI-Desktop 默认工作区未设置：%v", err)
		}
		return nil
	}); err != nil {
		return err
	}
	data, _ := json.Marshal(config)
	receipt := filepath.Join(root, "ACURuntime", "pi-desktop.sha256")
	if os.MkdirAll(filepath.Dir(receipt), 0700) == nil {
		_ = os.WriteFile(receipt, []byte(fmt.Sprintf("%x", sha256.Sum256(append(data, dir...)))), 0600)
	}
	return nil
}

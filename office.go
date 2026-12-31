package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

type officeBridge struct {
	mu      sync.Mutex
	scope   string
	stdin   io.WriteCloser
	decoder *json.Decoder
	done    chan struct{}
	cmd     *exec.Cmd
}

func (b *officeBridge) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stop()
}
func (b *officeBridge) stop() {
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
	cmd := exec.Command(filepath.Join(dir, "bin", name), filepath.Join(dir, "worker.mjs"))
	cmd.Dir = root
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
	b.scope, b.cmd, b.stdin, b.decoder, b.done = scope, cmd, stdin, json.NewDecoder(stdout), done
	return nil
}

func (b *officeBridge) call(ctx context.Context, root, scope string, q any) (map[string]any, error) {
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
			return nil, errors.New("未找到内置对话组件，请使用完整的 ACU 对话预览包")
		}
	}
	in, out := b.stdin, b.decoder
	var data map[string]any
	result := make(chan error, 1)
	go func() {
		err := json.NewEncoder(in).Encode(q)
		if err == nil {
			err = out.Decode(&data)
		}
		result <- err
	}()
	select {
	case err := <-result:
		if err == nil {
			return data, nil
		}
	case <-ctx.Done():
	}
	b.stop()
	return nil, errors.New("对话组件连接中断，请重新打开历史对话查看进度")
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
	case "send", "list", "get", "permission", "cancel", "folder":
	default:
		fail("未知操作")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 50*time.Second)
	defer cancel()
	account := host.account.snapshot()
	var masked string
	config, err := host.gatewayConfig(ctx, input.Provider, &masked)
	if err != nil {
		fail(err.Error())
		return
	}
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
	q := struct {
		officeInput
		Kernel  string   `json:"kernel"`
		Gateway string   `json:"gateway"`
		Models  []string `json:"models"`
	}{input, exe, strings.TrimSuffix(config.BaseURL, "/v1"), config.Models}
	if input.Action == "send" && exe == "" {
		fail("请先连接内置 ACU 内核")
		return
	}
	result, err := host.office.call(ctx, root, scope, q)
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

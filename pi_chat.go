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
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

type piStatus struct {
	Phase      string `json:"phase"`
	Message    string `json:"message,omitempty"`
	Downloaded int64  `json:"downloaded"`
	Total      int64  `json:"total"`
	Folder     string `json:"folder,omitempty"`
}

type piChat struct {
	mu     sync.Mutex
	status piStatus
	pick   func() (string, error)
	input  io.WriteCloser
	turn   chan []byte
	done   chan struct{}
}

func (p *piChat) start(ctx context.Context) {
	dir, err := preparePi(ctx, func(done, total int64) {
		p.mu.Lock()
		p.status.Phase, p.status.Downloaded, p.status.Total = "downloading", done, total
		p.mu.Unlock()
	})
	if err == nil {
		if dir != os.Getenv("ACU_PI_CHAT_DIR") {
			defer os.RemoveAll(dir)
		}
		p.mu.Lock()
		p.status.Phase = "starting"
		p.mu.Unlock()
		p.run(ctx, dir)
		err = errors.New("本地对话服务未能运行，请重试")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.status.Phase, p.status.Message = "error", err.Error()
	p.input = nil
	close(p.done)
}

func (p *piChat) run(ctx context.Context, dir string) {
	base, err := os.UserConfigDir()
	if err != nil {
		return
	}
	data := filepath.Join(base, "ACURuntime", "pi-chat")
	folder := filepath.Join(data, "workspace")
	if os.MkdirAll(folder, 0700) != nil {
		return
	}
	node := "node"
	if runtime.GOOS == "windows" {
		node += ".exe"
	}
	cmd := exec.CommandContext(ctx, filepath.Join(dir, "bin", node), filepath.Join(dir, "pi-chat.mjs"))
	cmd.Dir = data
	hideProcess(cmd)
	for _, key := range []string{"PATH", "HOME", "USERPROFILE", "SystemRoot", "SystemDrive", "ComSpec", "PATHEXT", "APPDATA", "LOCALAPPDATA", "ProgramFiles", "TEMP", "TMP", "TMPDIR", "LANG", "SHELL"} {
		if val := os.Getenv(key); val != "" {
			cmd.Env = append(cmd.Env, key+"="+val)
		}
	}
	cmd.Env = append(cmd.Env, "PI_DESKTOP_DATA_DIR="+data, "PI_CODING_AGENT_DIR="+filepath.Join(data, "agent"), "NO_PROXY=*")
	in, err := cmd.StdinPipe()
	if err != nil {
		return
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return
	}
	cmd.Cancel = in.Close
	cmd.WaitDelay = 4 * time.Second
	if cmd.Start() != nil {
		return
	}
	defer cmd.Wait()
	defer cmd.Process.Kill()
	deadline := time.AfterFunc(45*time.Second, func() { cmd.Process.Kill() })
	defer deadline.Stop()
	scan := bufio.NewScanner(out)
	scan.Buffer(make([]byte, 64<<10), 16<<20)
	if !scan.Scan() {
		return
	}
	var health struct {
		Method string
		Params struct{ OK bool }
	}
	if json.Unmarshal(scan.Bytes(), &health) != nil || health.Method != "sidecar.health" || !health.Params.OK {
		return
	}
	deadline.Stop()
	p.mu.Lock()
	p.input = in
	p.status = piStatus{Phase: "ready", Folder: folder}
	p.mu.Unlock()
	for scan.Scan() {
		p.mu.Lock()
		turn := p.turn
		p.mu.Unlock()
		if turn == nil {
			continue
		}
		select {
		case turn <- []byte(scan.Text()):
		case <-ctx.Done():
			return
		}
	}
}

type piRequest struct {
	Provider     string     `json:"provider"`
	Model        string     `json:"model"`
	Content      string     `json:"content"`
	Conversation string     `json:"conversation"`
	RequestID    string     `json:"requestId"`
	Decision     string     `json:"decision"`
	Answers      [][]string `json:"answers"`
}

func (host *server) piPrompt(ctx context.Context, input piRequest) (map[string]any, error) {
	a := host.account.snapshot()
	if a.ConnectingKey || a.KeyRequired {
		return nil, errors.New("请先在工作台连接 ACU")
	}
	if strings.TrimSpace(input.Content) == "" || input.Conversation == "" {
		return nil, errors.New("请输入消息")
	}
	view := host.connection(ctx)
	for _, choice := range view.Choices {
		if choice.ID != input.Provider || !slices.Contains(choice.Models, input.Model) {
			continue
		}
		var settings struct{ Gateway string }
		if host.kernel.exchange(ctx, "GET", "/api/settings", nil, &settings) != nil {
			break
		}
		gateway, err := url.Parse(settings.Gateway)
		if err != nil || gateway.Scheme != "http" || !loopback(gateway.Hostname()) || gateway.Port() == "" || gateway.User != nil || gateway.Path != "" || gateway.RawQuery != "" || gateway.Fragment != "" {
			break
		}
		return map[string]any{"provider": choice.ID, "modelId": choice.ID + "/" + input.Model, "baseUrl": gateway.String() + "/v1", "content": input.Content, "conversation": input.Conversation}, nil
	}
	return nil, errors.New("请检查工作台的 ACU 连接和可用模型")
}

func (host *server) piAPI(w http.ResponseWriter, r *http.Request) {
	p := &host.pi
	endpoint := strings.TrimPrefix(r.URL.Path, "/runtime/pi/")
	fail := func(msg string) { host.json(w, 409, map[string]string{"error": msg}) }
	if endpoint == "prepare" || endpoint == "status" {
		p.mu.Lock()
		if endpoint == "prepare" && (p.status.Phase == "" || p.status.Phase == "error") {
			p.status = piStatus{Phase: "starting"}
			p.done = make(chan struct{})
			go p.start(host.lifecycle)
		}
		status := p.status
		p.mu.Unlock()
		host.json(w, 200, status)
		return
	}
	if endpoint == "folder" {
		p.mu.Lock()
		pick := p.pick
		p.mu.Unlock()
		if pick == nil {
			fail("无法选择文件夹")
			return
		}
		folder, err := pick()
		if err != nil {
			fail("未能选择文件夹")
			return
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.turn != nil {
			fail("请先停止当前对话")
			return
		}
		if folder != "" {
			p.status.Folder = folder
		}
		host.json(w, 200, map[string]string{"folder": folder})
		return
	}
	var input piRequest
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&input) != nil {
		fail("无效的对话请求")
		return
	}
	if endpoint == "prompt" {
		params, err := host.piPrompt(r.Context(), input)
		if err != nil {
			fail(err.Error())
			return
		}
		p.stream(w, r, params)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.turn == nil || p.input == nil {
		fail("对话已结束")
		return
	}
	var err error
	switch {
	case endpoint == "abort":
		err = p.send("agent.abort", nil)
	case endpoint == "permission" && (input.Decision == "allow-once" || input.Decision == "deny"):
		err = p.send("permissions.resolve", map[string]string{"requestId": input.RequestID, "decision": input.Decision})
	case endpoint == "answer":
		err = p.send("asktool.resolve", map[string]any{"requestId": input.RequestID, "answers": input.Answers})
	default:
		fail("无效的对话操作")
		return
	}
	if err != nil {
		fail("对话服务不可用")
		return
	}
	host.json(w, 200, map[string]bool{"ok": true})
}

func (p *piChat) send(method string, params any) error {
	return json.NewEncoder(p.input).Encode(map[string]any{"jsonrpc": "2.0", "id": method, "method": method, "params": params})
}

func (p *piChat) stream(w http.ResponseWriter, r *http.Request, params map[string]any) {
	p.mu.Lock()
	if p.input == nil || p.turn != nil {
		p.mu.Unlock()
		http.Error(w, `{"error":"本地对话服务尚未就绪或正在回复"}`, 409)
		return
	}
	turn, done := make(chan []byte, 16), p.done
	p.turn = turn
	params["projectPath"] = p.status.Folder
	err := p.send("agent.prompt", params)
	p.mu.Unlock()
	defer func() { p.mu.Lock(); p.turn = nil; p.mu.Unlock() }()
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		return
	}
	disconnected := r.Context().Done()
	for {
		select {
		case <-done:
			return
		case <-disconnected:
			disconnected = nil
			p.mu.Lock()
			if p.input != nil {
				p.send("agent.abort", nil)
			}
			p.mu.Unlock()
			// Drain until the original turn settles. Its events must never be
			// delivered to a later request, even if the webview reloads.
		case line := <-turn:
			var frame struct {
				Method string
				ID     string
				Error  json.RawMessage
			}
			if json.Unmarshal(line, &frame) != nil {
				continue
			}
			if disconnected != nil && (frame.Method == "agent.event" || frame.Method == "turn.end" || frame.Error != nil) {
				w.Write(append(line, '\n'))
				http.NewResponseController(w).Flush()
			}
			if frame.Method == "turn.end" || (frame.ID == "agent.prompt" && frame.Error != nil) {
				return
			}
		}
	}
}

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
	"strings"
	"time"
)

// Match the exact current gateway, allowing equivalent loopback spellings.
func workBuddyLocalEndpoint(raw string, gateway *url.URL) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == gateway.Scheme && u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" &&
		u.Port() == gateway.Port() && strings.TrimRight(u.Path, "/") == "/v1/chat/completions" &&
		workBuddyLoopback(u.Hostname())
}

func workBuddyLoopback(name string) bool {
	return strings.EqualFold(name, "localhost") || loopback(name)
}

// This explicit repair leaves the catalog and unrelated settings in Magpie's ownership.
func clearWorkBuddyDisabled(data []byte, gateway *url.URL) ([]byte, int, error) {
	bom := []byte{0xef, 0xbb, 0xbf}
	payload := bytes.TrimSpace(bytes.TrimPrefix(data, bom))
	var rows []json.RawMessage
	var obj map[string]json.RawMessage
	if bytes.HasPrefix(payload, []byte("[")) {
		if err := json.Unmarshal(payload, &rows); err != nil {
			return nil, 0, err
		}
	} else if err := json.Unmarshal(payload, &obj); err != nil || json.Unmarshal(obj["models"], &rows) != nil || rows == nil {
		return nil, 0, errors.New("unrecognized WorkBuddy models")
	}
	changed := 0
	for i, raw := range rows {
		var model map[string]json.RawMessage
		if json.Unmarshal(raw, &model) != nil || fieldString(model, "vendor") != "magpie" || fieldString(model, "id") == "" ||
			!bytes.Equal(model["disabled"], []byte("true")) || !workBuddyLocalEndpoint(fieldString(model, "url"), gateway) {
			continue
		}
		delete(model, "disabled")
		encoded, err := json.Marshal(model)
		if err != nil {
			return nil, 0, err
		}
		rows[i] = encoded
		changed++
	}
	if changed == 0 {
		return nil, 0, nil
	}
	var document any = rows
	if obj != nil {
		encoded, err := json.Marshal(rows)
		if err != nil {
			return nil, 0, err
		}
		obj["models"] = encoded
		document = obj
	}
	out, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return nil, 0, err
	}
	if bytes.HasPrefix(data, bom) {
		out = append(bom, out...)
	}
	return append(out, '\n'), changed, nil
}

func localWorkBuddyModelsPath(home, configured, reported string) (string, bool) {
	dir := filepath.Join(home, ".workbuddy")
	if filepath.IsAbs(configured) {
		dir = configured
	}
	if strings.HasPrefix(reported, "~/") || strings.HasPrefix(reported, `~\`) {
		reported = filepath.Join(home, reported[2:])
	}
	if !filepath.IsAbs(reported) || filepath.Base(reported) != "models.json" {
		return "", false
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", false
	}
	actual, err := os.Stat(filepath.Dir(reported))
	if err != nil {
		return "", false
	}
	expected, err := os.Stat(dir)
	return filepath.Join(dir, "models.json"), err == nil && os.SameFile(actual, expected)
}

func (host *server) reenableWorkBuddyModels(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, message string) { host.json(w, status, map[string]string{"error": message}) }
	endpoint, err := host.kernel.target("/")
	if !host.desktop || err != nil || !loopback(endpoint.Hostname()) {
		fail(409, "请先连接本机 Magpie")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	host.recommendationMu.Lock()
	defer host.recommendationMu.Unlock()
	state, err := host.kernel.readState(ctx)
	if err != nil {
		fail(409, "无法确认 WorkBuddy 接入状态")
		return
	}
	var settings struct{ Gateway string }
	if err := host.kernel.exchange(ctx, http.MethodGet, "/api/settings", nil, &settings); err != nil {
		fail(409, "无法确认本机网关地址")
		return
	}
	gateway, err := url.Parse(settings.Gateway)
	if err != nil || gateway.Scheme != "http" || !workBuddyLoopback(gateway.Hostname()) || gateway.Port() == "" {
		fail(409, "当前不是本机 WorkBuddy 网关，未修改")
		return
	}
	a := setupAgentFrom(state, "workbuddy")
	home, err := os.UserHomeDir()
	if err != nil || !a.Wired {
		fail(409, "WorkBuddy 尚未接入，未修改")
		return
	}
	path, ok := localWorkBuddyModelsPath(home, os.Getenv("WORKBUDDY_CONFIG_DIR"), a.Path)
	if !ok {
		fail(409, "无法确认当前 WorkBuddy 模型文件，未修改")
		return
	}
	before, err := readNetworkFile(path, 8<<20)
	if err != nil {
		fail(409, "无法读取 WorkBuddy 模型文件，未修改")
		return
	}
	after, changed, err := clearWorkBuddyDisabled(before, gateway)
	if err != nil {
		fail(409, "WorkBuddy 模型文件格式无法识别，未修改")
		return
	}
	if changed > 0 {
		if ctx.Err() != nil || writeNetworkFile(path, after, before) != nil {
			fail(409, "未能保存，WorkBuddy 配置可能已变化，请重试")
			return
		}
		saved, err := readNetworkFile(path, 8<<20)
		if err != nil || !bytes.Equal(saved, after) {
			fail(409, "配置已写入，但无法确认保留结果，请重试")
			return
		}
	}
	host.json(w, 200, map[string]int{"changed": changed})
}

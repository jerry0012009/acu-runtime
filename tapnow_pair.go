package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// Chrome keeps an opaque profile receipt, never the provider credential. A
// receipt alone cannot authorize an HTTP request or select another account.
type tapnowPair struct {
	Receipt, Owner, Provider, KeyHash, Version string
	Settings                                   tapnowConfigSettings
}

func tapnowHash(value string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(value))) }

func (host *server) tapnowOwner() string {
	a := &host.account
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.view.LoggedIn {
		return ""
	}
	if a.userID <= 0 || a.view.KeyRequired || a.view.ConnectingKey || a.view.Selected <= 0 || a.bearer == "" || a.expires <= time.Now().Unix() || (a.ticket.State != "" && time.Now().Before(a.ticket.Expires)) {
		return "pending"
	}
	for _, k := range a.view.Keys {
		if k.ID == a.view.Selected && k.Available {
			return tapnowHash(fmt.Sprintf("%s/%d/%d", a.view.Site, a.userID, k.ID))
		}
	}
	return "pending"
}

// A previous login may have left its key in the kernel when the new login's
// provider update failed. Verify the selected account's key before binding.
func (host *server) tapnowVerifyOwner(ctx context.Context, owner, key string) bool {
	a := &host.account
	a.mu.Lock()
	url := a.view.Site + "/api/token/" + strconv.Itoa(a.view.Selected) + "/key"
	bearer := a.bearer
	a.mu.Unlock()
	var selected struct {
		Key string `json:"key"`
	}
	return digestPattern.MatchString(owner) && host.cloudJSON(ctx, http.MethodPost, url, bearer, &selected) == nil &&
		subtle.ConstantTimeCompare([]byte(selected.Key), []byte(key)) == 1 && host.tapnowOwner() == owner
}

// The rendezvous stays short-lived. Refresh it only while the desktop is
// running, including after a restart without another install/configure action.
func (host *server) maintainTapnowNative(ctx context.Context) {
	s := &host.tapnow
	root, err := s.directory()
	if err != nil {
		return
	}
	s.Lock()
	if s.nativeToken == "" {
		s.nativeToken = secret()
	}
	token := s.nativeToken
	s.Unlock()
	registered := false
	ticker := time.NewTicker(4 * time.Minute)
	defer ticker.Stop()
	for {
		if !registered {
			registered = registerTapnowHost() == nil
		}
		if registered {
			_ = writeTapnowPrivateJSON(filepath.Join(root, "native-session.json"), tapnowNativeSession{"http://" + host.host, token, time.Now().Add(10 * time.Minute)})
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *tapnowState) pairPath() string {
	root, err := s.directory()
	if err != nil {
		return ""
	}
	return filepath.Join(root, "companion-pair.json")
}

func (s *tapnowState) savedPair(owner string) *tapnowPair {
	if !digestPattern.MatchString(owner) {
		return nil
	}
	var pair tapnowPair
	data, err := os.ReadFile(s.pairPath())
	if err != nil || len(data) > 4096 || json.Unmarshal(data, &pair) != nil || pair.Owner != owner ||
		!releaseVersionPattern.MatchString(pair.Version) || !digestPattern.MatchString(pair.Receipt) ||
		!digestPattern.MatchString(pair.KeyHash) || pair.Settings.Model == "" {
		return nil
	}
	return &pair
}

func (host *server) tapnowPairConfig(ctx context.Context, provider, model string) (*tapnowCredentialConfig, error) {
	if model == "" {
		p, err := host.configuredProvider(ctx)
		if err != nil || p.ID == "" {
			return nil, errors.New("请在 Runtime 选择当前账号的可用 Key")
		}
		priority := map[string]int{"gpt-6.3-astra": 3, "gpt-6.1-sol": 2, "acu-auto": 1}
		for _, m := range p.Models {
			if m.On && (model == "" || priority[m.ID] > priority[model]) {
				model = m.ID
			}
		}
	}
	return host.tapnowCredentialFromCatalog(ctx, provider, model, false)
}

func (msg tapnowNativeMessage) advancesPair(prepared, previous string) bool {
	// 0.1.38 sends the existing receipt on detection, but not on popup restore.
	legacyRequest := msg.Action == "request" && previous == "0.1.37" && msg.Version == "0.1.38"
	return (msg.Action == "restore" || legacyRequest) && prepared == msg.Version && newerVersion(prepared, previous)
}

func (host *server) tapnowManaged(w http.ResponseWriter, r *http.Request, msg tapnowNativeMessage) {
	fail := func(text string) { host.json(w, 409, tapnowNativeReply{Error: text}) }
	if !host.desktop {
		fail("请打开 ACU Runtime 桌面应用")
		return
	}
	s := &host.tapnow
	owner := host.tapnowOwner()
	s.Lock()
	g := s.grants["companion"]
	if s.busy {
		s.Unlock()
		fail("Runtime 正在更新插件，请稍后重试")
		return
	}
	root, err := s.directory()
	prepared := filepath.Join(root, "companion")
	version := readTapnowManifest(prepared)
	upgrading := g != nil && g.Phase == "configured" && g.Pair != nil && msg.advancesPair(version, g.Version)
	if err != nil || (version != "" && (!tapnowPreparedIdentity(prepared, "companion") || version != msg.Version)) ||
		(g != nil && g.RequiredVersion != "" && g.RequiredVersion != msg.Version && !upgrading) {
		s.Unlock()
		fail("请在 chrome://extensions/ 重新加载 Runtime 准备的副驾驶目录")
		return
	}
	if msg.Action == "commit" || msg.Action == "reject" {
		defer s.Unlock()
		if g == nil || g.Pair == nil || g.ID != msg.Grant || g.Version != msg.Version || g.Owner != owner || (g.Phase != "configured" && (g.Phase != "saving" || time.Now().After(g.Expires))) {
			fail("账号或连接已改变，请点击连接当前账号")
			return
		}
		if msg.Action == "reject" {
			if g.Phase != "saving" {
				fail("已完成的接入不可撤回")
				return
			}
			g.Phase, g.Error = "error", "Chrome 未能保存配置，请检查存储空间后在插件点击连接"
		} else if g.Phase != "configured" {
			if writeTapnowPrivateJSON(s.pairPath(), g.Pair) != nil {
				fail("无法保存本机绑定，请检查 Runtime 配置目录权限")
				return
			}
			g.Phase, g.Confirmed, g.ReloadRequired = "configured", time.Now(), false
		}
		host.json(w, 200, tapnowNativeReply{OK: true})
		return
	}
	if !digestPattern.MatchString(owner) {
		s.Unlock()
		if owner == "pending" {
			fail("当前账号的 Key 尚未就绪，请在 Runtime 工作台选择可用 Key 后再连接")
		} else {
			fail("请先登录 ACU Runtime")
		}
		return
	}
	preparedGrant := g != nil && g.Phase == "waiting" && g.Owner == owner && time.Now().Before(g.Expires)
	var saved *tapnowPair
	if msg.Action != "pair" && !preparedGrant && (g == nil || (g.Pair != nil && g.Phase == "configured")) && digestPattern.MatchString(msg.Grant) {
		pair := s.savedPair(owner)
		if pair != nil && pair.Receipt == tapnowHash(msg.Grant) && (pair.Version == msg.Version || msg.advancesPair(version, pair.Version)) {
			saved = pair
		}
	}
	provider, model := networkProviderID, ""
	if saved != nil {
		provider, model = saved.Provider, saved.Settings.Model
	} else if preparedGrant && (msg.Action == "pair" || (msg.Action == "restore" && msg.Grant == "" && g.FirstInstall)) {
		provider, model = g.Provider, g.Model
	} else if msg.Action != "pair" {
		s.Unlock()
		fail("请点击连接，使用 Runtime 当前账号")
		return
	}
	if msg.Model != "" {
		// Settings edits can only replace a confirmed binding on this account.
		pair := s.savedPair(owner)
		if msg.Action != "pair" || preparedGrant || pair == nil || pair.Version != msg.Version || pair.Receipt != tapnowHash(msg.Grant) || (g != nil && (g.Phase != "configured" || g.ID != msg.Grant)) {
			s.Unlock()
			fail("账号或连接已改变，请先在插件中连接当前账号")
			return
		}
		provider, model = pair.Provider, msg.Model
	}
	if msg.Action == "request" && saved == nil {
		s.Unlock()
		fail("账号或连接已改变，请点击连接当前账号")
		return
	}
	s.Unlock()
	config, err := host.tapnowPairConfig(r.Context(), provider, model)
	if err != nil {
		fail("请在 Runtime 确认当前账号的 Key 和可用模型")
		return
	}
	keyHash := tapnowHash(config.APIKey)
	verifyOwner := saved == nil || g == nil || saved.Version != msg.Version
	if (saved != nil && (keyHash != saved.KeyHash || config.Settings != saved.Settings)) || (preparedGrant && keyHash != g.KeyHash) || (verifyOwner && !host.tapnowVerifyOwner(r.Context(), owner, config.APIKey)) {
		fail("当前账号与已选 Key 或模型不匹配，请在 Runtime 选择此账号的 Key 后点击连接")
		return
	}
	s.Lock()
	current := s.grants["companion"]
	// Concurrent cold restores can confirm the same receipt. A replacement,
	// cancellation or logout during the unlocked kernel lookup must still win.
	sameReceipt := saved != nil && current != nil && current.Phase == "configured" && current.ID == msg.Grant && current.Version == msg.Version && current.Owner == owner
	if (current != g && !sameReceipt) || s.busy || host.tapnowOwner() != owner || (preparedGrant && (g.Phase != "waiting" || time.Now().After(g.Expires))) {
		s.Unlock()
		fail("账号或连接已改变，请点击连接当前账号")
		return
	}
	if s.grants == nil {
		s.grants = map[string]*tapnowGrant{}
	}
	if msg.Model != "" {
		pair := s.savedPair(owner)
		if pair == nil || pair.Receipt != tapnowHash(msg.Grant) || pair.KeyHash != keyHash || pair.Version != msg.Version || pair.Provider != provider {
			s.Unlock()
			fail("账号或连接已改变，请重新连接")
			return
		}
	}
	if saved != nil {
		stored := s.savedPair(owner)
		previous := *saved
		saved.Version = msg.Version
		if stored == nil || (*stored != previous && *stored != *saved) || readTapnowManifest(prepared) != version || (previous.Version != msg.Version && !tapnowPreparedIdentity(prepared, "companion")) {
			s.Unlock()
			fail("账号或连接已改变，请点击连接当前账号")
			return
		}
		if stored.Version != msg.Version && writeTapnowPrivateJSON(s.pairPath(), saved) != nil {
			s.Unlock()
			fail("无法保存本机绑定，请检查 Runtime 配置目录权限")
			return
		}
		if !sameReceipt {
			s.grants["companion"] = &tapnowGrant{ID: msg.Grant, Owner: owner, Version: msg.Version, Pair: saved, Phase: "configured", Confirmed: time.Now()}
		}
		s.Unlock()
		if msg.Action == "request" {
			host.tapnowForward(w, r, msg, config, owner)
			return
		}
		host.json(w, 200, tapnowNativeReply{OK: true, Grant: msg.Grant, Confirmed: true, Settings: &config.Settings})
		return
	}
	id := secret()
	pair := &tapnowPair{tapnowHash(id), owner, provider, keyHash, msg.Version, config.Settings}
	s.grants["companion"] = &tapnowGrant{ID: id, Owner: owner, Version: msg.Version, RequiredVersion: msg.Version, Pair: pair, Phase: "saving", Expires: time.Now().Add(time.Minute)}
	s.Unlock()
	host.json(w, 200, tapnowNativeReply{OK: true, Grant: id, Settings: &config.Settings})
}

package main

import (
	"crypto/subtle"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"time"
)

func (host *server) accountRestoreError(windowName, sender, top, message string) error {
	ticket, err := host.accountWindowTicket(windowName, sender, top)
	if err != nil {
		return err
	}
	var input struct {
		State   string `json:"state"`
		Expired bool   `json:"expired"`
	}
	if !ticket.Restore || json.Unmarshal([]byte(message), &input) != nil || subtle.ConstantTimeCompare([]byte(input.State), []byte(ticket.State)) != 1 {
		return os.ErrPermission
	}
	if input.Expired {
		host.forgetAccount()
	}
	host.account.mu.Lock()
	if input.Expired {
		host.account.view.NeedsLogin = true
		host.account.view.Error = "官网登录已过期，请重新登录；已配置的 API Key 不受影响。"
	} else {
		host.account.view.Error = "正在重试恢复官网登录；请检查网络，或点击登录完成验证。"
	}
	host.account.mu.Unlock()
	return nil
}

// Authentication cookies stay in the system WebView. This file contains no
// access/refresh token or model API Key; it only pins the identity to restore.
type rememberedAccount struct {
	Site        string `json:"site"`
	UserID      int    `json:"userId"`
	SessionID   string `json:"sessionId"`
	Selected    int    `json:"selected"`
	KeyRequired bool   `json:"keyRequired,omitempty"`
}

func (host *server) rememberAccount() {
	host.accountFileMu.Lock()
	defer host.accountFileMu.Unlock()
	if host.accountFile == "" {
		return
	}
	host.account.mu.Lock()
	value := rememberedAccount{Site: host.account.view.Site, UserID: host.account.userID, SessionID: host.account.sessionID,
		Selected: host.account.view.Selected, KeyRequired: host.account.view.KeyRequired}
	valid := host.account.view.LoggedIn
	host.account.mu.Unlock()
	if !valid {
		return
	}
	encoded, err := json.Marshal(value)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(host.accountFile), 0700)
	}
	if err == nil {
		err = os.WriteFile(host.accountFile, encoded, 0600)
	}
	if err != nil {
		host.account.mu.Lock()
		host.account.view.Error = "账号已连接，但无法保存自动登录设置；下次启动请重新登录。"
		host.account.mu.Unlock()
	}
}

func (host *server) forgetAccount() {
	host.account.keyOperation.Lock()
	defer host.account.keyOperation.Unlock()
	host.forgetAccountLocked(false)
}

func (host *server) forgetAccountLocked(keepTicket bool) {
	host.office.close()
	var remoteAccessErr error
	if configDir, err := os.UserConfigDir(); err == nil {
		remoteAccessErr = officeRevokeRemoteAccess(officeLocalProfile(configDir))
	}
	if remoteAccessErr != nil {
		// Keep the local history and make the failed security cleanup observable;
		// callers can retry logout or revoke the device in Paseo's settings.
		log.Printf("ACU 对话远程设备授权撤销失败: %v", remoteAccessErr)
	}
	host.accountFileMu.Lock()
	defer host.accountFileMu.Unlock()
	host.account.mu.Lock()
	host.account.view = accountView{}
	host.account.bearer, host.account.sessionID = "", ""
	host.account.session = loginTicket{}
	if !keepTicket {
		host.account.ticket = loginTicket{}
	}
	host.account.userID, host.account.expires = 0, 0
	host.account.renewalError = false
	if remoteAccessErr != nil {
		host.account.view.NeedsLogin = true
		host.account.view.Error = "ACU 对话远程设备授权未能撤销，请重试退出或在设置中撤销设备。"
	}
	host.account.mu.Unlock()
	host.tapnow.Lock()
	delete(host.tapnow.grants, "companion")
	if host.desktop {
		_ = os.Remove(host.tapnow.pairPath())
	}
	host.tapnow.Unlock()
	if host.accountFile != "" {
		_ = os.Remove(host.accountFile)
	}
}

func (host *server) restoreAccount() {
	if host.accountFile == "" {
		return
	}
	encoded, err := os.ReadFile(host.accountFile)
	var saved rememberedAccount
	if err != nil || len(encoded) > 4096 || json.Unmarshal(encoded, &saved) != nil || saved.UserID <= 0 {
		return
	}
	site, err := accountSite(saved.Site)
	if err != nil {
		return
	}
	ticket := loginTicket{Site: site, State: secret(), Restore: true, SessionID: saved.SessionID, Expires: time.Now().Add(10 * time.Minute)}
	host.account.mu.Lock()
	host.account.userID, host.account.sessionID = saved.UserID, saved.SessionID
	host.account.view = accountView{Site: site, Selected: saved.Selected, KeyRequired: saved.KeyRequired}
	host.account.ticket = ticket
	host.account.mu.Unlock()
	select {
	case host.loginRequests <- ticket:
	default:
		host.account.cancel(ticket.State)
	}
}

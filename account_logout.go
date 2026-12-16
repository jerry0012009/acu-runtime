package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

func (host *server) revokeAccountSession(ctx context.Context, identity string) error {
	account := &host.account
	account.keyOperation.Lock()
	defer account.keyOperation.Unlock()
	account.mu.Lock()
	matches := account.view.LoggedIn && identity != "" && identity == account.loginIdentity()
	pending := account.ticket.State != "" && time.Now().Before(account.ticket.Expires)
	site, sid, bearer, expires := account.view.Site, account.sessionID, account.bearer, account.expires
	account.mu.Unlock()
	if !matches || pending {
		return errors.New("登录状态已变化，请查看当前账号后重试。")
	}
	if err := host.revokeCloudAccountSession(ctx, site, sid, bearer, expires); err != nil {
		return err
	}
	host.forgetAccountLocked(false)
	return nil
}

func (host *server) revokeAccountForSwitch(ctx context.Context, windowName, sender, top, message string) error {
	account := &host.account
	account.keyOperation.Lock()
	defer account.keyOperation.Unlock()
	ticket, err := host.accountWindowTicket(windowName, sender, top)
	if err != nil {
		return err
	}
	var input struct {
		State string `json:"state"`
	}
	if !ticket.Switch || json.Unmarshal([]byte(message), &input) != nil || subtle.ConstantTimeCompare([]byte(input.State), []byte(ticket.State)) != 1 {
		return errors.New("切换登录已失效，请重新打开登录窗口。")
	}
	if ticket.SwitchRevoked {
		return nil
	}
	account.mu.Lock()
	matches := account.ticket.State == ticket.State && account.view.LoggedIn && account.view.Site == ticket.Site && account.sessionID == ticket.SwitchSessionID
	bearer, expires := account.bearer, account.expires
	account.mu.Unlock()
	if !matches {
		return errors.New("登录状态已变化，请查看当前账号后重试。")
	}
	if err := host.revokeCloudAccountSession(ctx, ticket.Site, ticket.SwitchSessionID, bearer, expires); err != nil {
		return err
	}
	host.forgetAccountLocked(true)
	account.mu.Lock()
	defer account.mu.Unlock()
	if account.ticket.State != ticket.State {
		return errors.New("切换登录已取消。")
	}
	account.ticket.SwitchRevoked = true
	return nil
}

func (host *server) revokeCloudAccountSession(ctx context.Context, site, sid, bearer string, expires int64) error {
	if sid == "" || bearer == "" || expires <= time.Now().Unix() {
		return errors.New("暂时无法确认当前会话，请等待续期或重新登录后重试。")
	}
	// The official endpoint can return success without a revocation. Use the
	// current bearer without cookies and require a receipt for the expected SID.
	headers := make(http.Header)
	headers.Set("Origin", site)
	headers.Set("X-Auth-Session", sid)
	var result struct {
		RevokedSID string `json:"revoked_sid"`
	}
	if err := host.cloudJSONWithHeaders(ctx, http.MethodPost, site+"/api/user/auth/logout", bearer, headers, &result); err != nil {
		return err
	}
	if result.RevokedSID != sid {
		return errors.New("ACU 未确认当前会话已退出，请重试。")
	}
	return nil
}

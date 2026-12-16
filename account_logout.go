package main

import (
	"context"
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
	if sid == "" || bearer == "" || expires <= time.Now().Unix() {
		return errors.New("暂时无法确认当前会话，请等待续期或重新登录后重试。")
	}
	// Reuse the same official logout endpoint as the login WebView. Go sends
	// the current bearer without cookies, and requires confirmation of its SID.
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
	host.forgetAccountLocked(false)
	return nil
}

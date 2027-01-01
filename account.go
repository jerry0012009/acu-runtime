package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type loginTicket struct {
	Preferences     bool      `json:"preferences,omitempty"`
	Site            string    `json:"site"`
	State           string    `json:"state"`
	Register        bool      `json:"register"`
	Switch          bool      `json:"switchAccount,omitempty"`
	SwitchSessionID string    `json:"-"`
	SwitchRevoked   bool      `json:"-"`
	Restore         bool      `json:"restore,omitempty"`
	SessionID       string    `json:"sessionId,omitempty"`
	Expires         time.Time `json:"-"`
}

type accountKey struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	Available bool   `json:"available"`
}

type accountView struct {
	ConnectingKey bool   `json:"connectingKey,omitempty"`
	KeyRequired   bool   `json:"keyRequired,omitempty"`
	Identity      string `json:"identity,omitempty"`
	// OfficeIdentity is a stable local-data owner ID. It deliberately excludes
	// the login ticket nonce used by Identity for session/authentication checks.
	OfficeIdentity string       `json:"-"`
	LoggedIn       bool         `json:"loggedIn"`
	Username       string       `json:"username,omitempty"`
	Site           string       `json:"site,omitempty"`
	Keys           []accountKey `json:"keys"`
	Total          int          `json:"total"`
	Selected       int          `json:"selected"`
	Pending        bool         `json:"pending"`
	WindowReady    bool         `json:"windowReady"`
	Refreshing     bool         `json:"refreshing"`
	Restoring      bool         `json:"restoring"`
	NeedsLogin     bool         `json:"needsLogin,omitempty"`
	Error          string       `json:"error,omitempty"`
}

type accountState struct {
	keyRevision  uint64
	keyOperation sync.Mutex
	mu           sync.Mutex
	view         accountView
	bearer       string
	expires      int64
	ticket       loginTicket
	session      loginTicket
	userID       int
	sessionID    string
	renewalError bool
}

func (account *accountState) snapshot() accountView {
	account.mu.Lock()
	defer account.mu.Unlock()
	view := account.view
	if view.LoggedIn {
		view.Identity = account.loginIdentity()
	}
	view.OfficeIdentity = account.officeIdentity()
	view.Refreshing = view.LoggedIn && account.expires <= time.Now().Unix()
	view.Pending = account.ticket.State != "" && time.Now().Before(account.ticket.Expires)
	view.Restoring = view.Pending && account.ticket.Restore
	if view.Refreshing || (!view.Pending && account.ticket.Restore) {
		view.NeedsLogin = true
		if view.Error == "" {
			view.Error = "官网登录已过期或暂未续期，可重新登录；已配置的 API Key 不受影响。"
		}
	}
	return view
}

// loginIdentity must be called with account.mu held.
func (account *accountState) loginIdentity() string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprint(account.userID)+"/"+account.session.State+"/"+account.sessionID)))
}

// officeIdentity is scoped to the verified ACU account, not its temporary
// browser/session ticket. userID comes from the official /api/user/self
// response, and site prevents collisions between official login origins.
func (account *accountState) officeIdentity() string {
	if account.userID <= 0 || account.view.Site == "" {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte("acu-runtime-office-v1\x00"+account.view.Site+"\x00"+fmt.Sprint(account.userID))))
}

func (account *accountState) sessionActive(state string) bool {
	account.mu.Lock()
	defer account.mu.Unlock()
	return state != "" && account.session.State == state
}

func (account *accountState) refreshDue(state string) bool {
	account.mu.Lock()
	defer account.mu.Unlock()
	return state != "" && account.session.State == state && account.expires <= time.Now().Add(2*time.Minute).Unix()
}

func (account *accountState) pending(state string) bool {
	account.mu.Lock()
	defer account.mu.Unlock()
	return account.ticket.State == state && time.Now().Before(account.ticket.Expires)
}

func (account *accountState) cancel(state string) {
	account.mu.Lock()
	defer account.mu.Unlock()
	if account.ticket.State == state {
		account.ticket = loginTicket{}
	}
}

func accountSite(site string) (string, error) {
	switch site {
	case "acu.best", "https://acu.best":
		return "https://acu.best", nil
	case "acucompute.com", "https://acucompute.com", "https://console.acucompute.com":
		return "https://console.acucompute.com", nil
	default:
		return "", errors.New("请选择 ACU 官方站点")
	}
}

func acuBase(value string) (string, error) {
	address, err := url.Parse(strings.TrimRight(strings.TrimSpace(value), "/"))
	if err != nil || address.Scheme != "https" || address.User != nil || address.RawQuery != "" || address.Fragment != "" || address.Port() != "" && address.Port() != "443" {
		return "", errors.New("ACU 地址须为官方域名下的 HTTPS API 地址")
	}
	hostname := strings.ToLower(address.Hostname())
	if hostname != "acu.best" && hostname != "acucompute.com" && !strings.HasSuffix(hostname, ".acu.best") && !strings.HasSuffix(hostname, ".acucompute.com") {
		return "", errors.New("这里仅连接 ACU；其他模型来源请使用高级配置")
	}
	switch address.Path {
	case "", "/v1", "/acu", "/acu/v1":
		address.Path = strings.TrimSuffix(address.Path, "/v1")
	default:
		return "", errors.New("请填写 API 根地址或以 /v1 结尾的地址")
	}
	return strings.TrimRight(address.String(), "/"), nil
}

type connectionView struct {
	Known      bool               `json:"known"`
	Configured bool               `json:"configured"`
	Provider   string             `json:"provider,omitempty"`
	Base       string             `json:"base,omitempty"`
	Masked     string             `json:"masked,omitempty"`
	Models     int                `json:"models"`
	Error      string             `json:"error,omitempty"`
	Choices    []connectionChoice `json:"choices"`
}

type connectionChoice struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Masked            string   `json:"masked"`
	Models            []string `json:"models"`
	TapnowUnavailable bool     `json:"tapnowUnavailable,omitempty"`
}

type localProvider struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Chat      string         `json:"chat"`
	Responses string         `json:"responses"`
	Anthropic string         `json:"anthropic"`
	ModelsURL string         `json:"modelsURL"`
	Proxy     string         `json:"proxy"`
	Off       bool           `json:"off"`
	Compacts  map[string]int `json:"compacts"`
	Contexts  map[string]int `json:"contexts"`
	Key       struct {
		Set    bool   `json:"set"`
		Masked string `json:"masked"`
	} `json:"key"`
	Models []struct {
		ID      string `json:"id"`
		On      bool   `json:"on"`
		Vendor  string `json:"vendor"`
		Context int    `json:"context"`
	} `json:"models"`
}

func (kernel *kernelState) exchange(ctx context.Context, method, path string, input, output any) error {
	endpoint, err := kernel.target(path)
	if err != nil {
		return err
	}
	var body io.Reader
	if input != nil {
		encoded, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, endpoint.String(), body)
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	if method != http.MethodGet {
		request.Header.Set("Origin", endpoint.Scheme+"://"+endpoint.Host)
	}
	response, err := kernel.client.Do(request)
	if err != nil {
		return errors.New("本机服务暂时不可用，请检查内核状态")
	}
	defer response.Body.Close()
	if response.StatusCode >= 400 {
		return fmt.Errorf("请登录ACU或配置api key（HTTP %d）", response.StatusCode)
	}
	encoded, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return errors.New("无法读取本机配置结果")
	}
	var failure struct {
		Error string `json:"error"`
	}
	if len(encoded) > 0 && json.Unmarshal(encoded, &failure) == nil && failure.Error != "" {
		return errors.New("内核拒绝了配置，请在高级配置中检查")
	}
	if output != nil && json.Unmarshal(encoded, output) != nil {
		return errors.New("无法识别内核配置结果")
	}
	return nil
}

func (host *server) connection(ctx context.Context) connectionView {
	var result struct {
		Providers []localProvider `json:"providers"`
	}
	if err := host.kernel.exchange(ctx, http.MethodGet, "/api/providers", nil, &result); err != nil {
		return connectionView{Error: "暂时无法读取 ACU 连接，点击重新检测。"}
	}
	view := connectionView{Known: true, Choices: []connectionChoice{}}
	for _, provider := range result.Providers {
		if provider.Off || !provider.Key.Set {
			continue
		}
		for _, address := range []string{provider.Chat, provider.Responses, provider.Anthropic} {
			base, err := acuBase(address)
			if err != nil {
				continue
			}
			current := connectionView{Known: true, Configured: true, Provider: provider.ID, Base: base + "/v1", Masked: provider.Key.Masked}
			tapnowBase, _ := tapnowEndpoint(provider)
			choice := connectionChoice{ID: provider.ID, Name: provider.Name, Masked: provider.Key.Masked, Models: []string{}, TapnowUnavailable: tapnowBase == ""}
			for _, model := range provider.Models {
				if model.On {
					current.Models++
					if model.ID != "" {
						choice.Models = append(choice.Models, model.ID)
					}
				}
			}
			choices := append(view.Choices, choice)
			if !view.Configured || provider.ID == "acu-runtime" {
				view = current
			}
			view.Choices = choices
			break
		}
	}
	return view
}

func (host *server) cloudJSON(ctx context.Context, method, address, bearer string, output any) error {
	return host.cloudJSONWithHeaders(ctx, method, address, bearer, nil, output)
}

func (host *server) cloudJSONWithHeaders(ctx context.Context, method, address, bearer string, headers http.Header, output any) error {
	parsed, err := url.Parse(address)
	if err != nil {
		return errors.New("无效的 ACU 请求")
	}
	if _, err := acuBase(parsed.Scheme + "://" + parsed.Host); err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, method, address, nil)
	if err != nil {
		return errors.New("无效的 ACU 请求")
	}
	if headers != nil {
		request.Header = headers.Clone()
	}
	if bearer != "" {
		request.Header.Set("Authorization", "Bearer "+bearer)
	}
	request.Header.Set("Accept", "application/json")
	client := http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("ACU 认证请求不跟随重定向") }}
	if host.cloudTransport != nil {
		client.Transport = host.cloudTransport
	}
	response, err := client.Do(request)
	if err != nil {
		return errors.New("暂时无法连接 ACU，请重试或切换官方站点")
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnauthorized {
		return errors.New("登录会话或 API Key 已失效，请重新连接")
	}
	if response.StatusCode >= 400 {
		return fmt.Errorf("ACU 请求未完成（HTTP %d），请检查权限或在网站完成验证", response.StatusCode)
	}
	var envelope map[string]json.RawMessage
	if json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(&envelope) != nil {
		return errors.New("请在 ACU 登录窗口完成网站验证，或直接使用 API Key")
	}
	if success, exists := envelope["success"]; exists && string(success) != "true" {
		return errors.New("ACU 未接受该请求，请检查登录状态与 Key 权限")
	}
	if _, exists := envelope["error"]; exists {
		return errors.New("ACU 未接受该请求，请检查 Key 权限")
	}
	if json.Unmarshal(envelope["data"], output) != nil {
		return errors.New("ACU 返回的数据暂时无法识别")
	}
	return nil
}

func (host *server) beginAccountLogin(response http.ResponseWriter, request *http.Request) {
	var input struct {
		Site        string `json:"site"`
		Register    bool   `json:"register"`
		Switch      bool   `json:"switchAccount"`
		Preferences bool   `json:"preferences"`
	}
	if json.NewDecoder(http.MaxBytesReader(response, request.Body, 4096)).Decode(&input) != nil {
		host.json(response, 400, map[string]string{"error": "请选择登录站点"})
		return
	}
	site, err := accountSite(input.Site)
	if err != nil {
		host.json(response, 400, map[string]string{"error": err.Error()})
		return
	}
	if !host.desktop || host.loginRequests == nil {
		host.json(response, 400, map[string]string{"error": "请在 ACU Runtime 桌面应用中登录"})
		return
	}
	ticket := loginTicket{Site: site, State: secret(), Register: input.Register, Switch: input.Switch, Preferences: input.Preferences, Expires: time.Now().Add(10 * time.Minute)}
	host.account.keyOperation.Lock()
	defer host.account.keyOperation.Unlock()
	host.account.mu.Lock()
	if ticket.Switch && host.account.view.Site == site {
		ticket.SwitchSessionID = host.account.sessionID
	}
	host.account.ticket = ticket
	host.account.keyRevision++
	host.account.view.Error = ""
	host.account.view.WindowReady = false
	host.account.mu.Unlock()
	select {
	case host.loginRequests <- ticket:
		host.json(response, 200, map[string]bool{"ok": true})
	default:
		host.account.cancel(ticket.State)
		host.json(response, 409, map[string]string{"error": "登录窗口正在准备，请稍后重试"})
	}
}

func (host *server) accountWindowTicket(windowName, sender, top string) (loginTicket, error) {
	host.account.mu.Lock()
	ticket := host.account.ticket
	host.account.mu.Unlock()
	if ticket.State == "" || time.Now().After(ticket.Expires) || windowName != "acu-login-"+ticket.State {
		return loginTicket{}, errors.New("登录请求已失效，请重新打开登录窗口")
	}
	for _, source := range []string{sender, top} {
		address, err := url.Parse(source)
		if err != nil || address.User != nil || address.Scheme+"://"+address.Host != ticket.Site {
			return loginTicket{}, errors.New("仅接受 ACU 官方登录窗口的连接请求")
		}
	}
	return ticket, nil
}

func (host *server) acknowledgeAccountWindow(windowName, sender, top, message string) error {
	ticket, err := host.accountWindowTicket(windowName, sender, top)
	if err != nil {
		return err
	}
	var input struct {
		Type  string `json:"type"`
		State string `json:"state"`
	}
	if json.Unmarshal([]byte(message), &input) != nil || input.Type != "acu-account-ready" || subtle.ConstantTimeCompare([]byte(input.State), []byte(ticket.State)) != 1 {
		return errors.New("登录窗口连接信息不匹配")
	}
	host.account.mu.Lock()
	defer host.account.mu.Unlock()
	if host.account.ticket.State != ticket.State {
		return errors.New("登录已取消")
	}
	host.account.view.WindowReady = true
	return nil
}

func (host *server) completeAccountLogin(ctx context.Context, windowName, sender, top, message string) error {
	ticket, err := host.accountWindowTicket(windowName, sender, top)
	if err != nil {
		return err
	}
	var input struct {
		Type        string `json:"type"`
		State       string `json:"state"`
		AccessToken string `json:"accessToken"`
		Expires     int64  `json:"expiresAt"`
		SessionID   string `json:"sessionId"`
	}
	if len(message) > 32768 || json.Unmarshal([]byte(message), &input) != nil || input.Type != "acu-account-login" || subtle.ConstantTimeCompare([]byte(input.State), []byte(ticket.State)) != 1 || input.AccessToken == "" || len(input.AccessToken) > 16384 || input.Expires <= time.Now().Unix() {
		return errors.New("登录信息不完整或已失效，请重新登录")
	}
	if ticket.Switch && (!ticket.SwitchRevoked || input.SessionID == "" || input.SessionID == ticket.SwitchSessionID) {
		return errors.New("请先确认退出原会话，再登录要切换的账号")
	}
	var user struct {
		ID       int    `json:"id"`
		Username string `json:"username"`
	}
	if err := host.cloudJSON(ctx, http.MethodGet, ticket.Site+"/api/user/self", input.AccessToken, &user); err != nil {
		return err
	}
	if user.ID <= 0 || user.Username == "" {
		return errors.New("无法确认 ACU 账号")
	}
	if ticket.Restore {
		host.account.mu.Lock()
		matches := host.account.userID == user.ID && (host.account.sessionID == "" || host.account.sessionID == input.SessionID)
		host.account.mu.Unlock()
		if !matches {
			host.forgetAccount()
			return errors.New("官网会话已切换，请重新登录 ACU")
		}
	}
	var listed struct {
		Total int `json:"total"`
		Items []struct {
			ID        int    `json:"id"`
			Name      string `json:"name"`
			Status    int    `json:"status"`
			Expired   int64  `json:"expired_time"`
			Remaining int64  `json:"remain_quota"`
			Unlimited bool   `json:"unlimited_quota"`
		} `json:"items"`
	}
	keyError := host.cloudJSON(ctx, http.MethodGet, ticket.Site+"/api/token/?p=1&page_size=100", input.AccessToken, &listed)
	view := accountView{LoggedIn: true, Username: user.Username, Site: ticket.Site, Total: listed.Total, Keys: []accountKey{}}
	if ticket.Restore {
		host.account.mu.Lock()
		view.Selected = host.account.view.Selected
		view.KeyRequired = host.account.view.KeyRequired
		host.account.mu.Unlock()
	}
	autoConnect := !ticket.Restore && !ticket.Preferences
	defaultID := 0
	for _, key := range listed.Items {
		available := key.ID > 0 && key.Status == 1 && (key.Expired <= 0 || key.Expired > time.Now().Unix()) && (key.Unlimited || key.Remaining > 0)
		view.Keys = append(view.Keys, accountKey{ID: key.ID, Name: key.Name, Available: available})
		if autoConnect && available && defaultID == 0 {
			defaultID = key.ID
		}
	}
	if ticket.Switch && autoConnect {
		for _, key := range view.Keys {
			name := strings.ToLower(strings.Join(strings.Fields(key.Name), ""))
			if key.Available && (name == "defaultapikey" || name == "默认key" || name == "默认apikey" || name == "defaultkey") {
				defaultID = key.ID
				break
			}
		}
	}
	if keyError != nil {
		defaultID = 0
		view.Error = "账号已登录，但 Key 列表读取失败；可重试登录或直接使用 API Key。"
	} else if autoConnect && defaultID == 0 {
		view.Error = "账号下没有可用 Key，请在网站创建后重新登录。"
	}
	// Finish any old account provider write before the new identity becomes active.
	host.account.keyOperation.Lock()
	host.account.mu.Lock()
	if host.account.ticket.State != ticket.State || time.Now().After(ticket.Expires) {
		host.account.mu.Unlock()
		host.account.keyOperation.Unlock()
		return errors.New("此登录已取消，请使用最新的登录窗口")
	}
	view.ConnectingKey = defaultID > 0
	if !ticket.Restore {
		view.KeyRequired = ticket.Switch && autoConnect
	}
	host.account.keyRevision++
	revision := host.account.keyRevision
	previousView, previousBearer, previousExpires := host.account.view, host.account.bearer, host.account.expires
	previousSession, previousUserID, previousSessionID := host.account.session, host.account.userID, host.account.sessionID
	host.account.bearer, host.account.expires, host.account.view, host.account.ticket = input.AccessToken, input.Expires, view, loginTicket{}
	host.account.session, host.account.userID, host.account.sessionID = ticket, user.ID, input.SessionID
	host.account.renewalError = false
	host.account.mu.Unlock()
	if defaultID > 0 {
		if err := host.applyAccountKeyLocked(ctx, defaultID, revision); err != nil {
			host.account.mu.Lock()
			if host.account.session.State == ticket.State && host.account.view.Selected == 0 && host.account.keyRevision == revision {
				host.account.view.ConnectingKey = false
				host.account.view.Error = "已登录，但默认 Key 未连接，请在工作台选择可用 Key：" + err.Error()
			}
			host.account.mu.Unlock()
			if disableErr := host.disableAccountProvider(ctx); disableErr != nil {
				host.account.mu.Lock()
				host.account.view = previousView
				host.account.view.Error = "切换未完成：默认 Key 未连接，且旧 ACU 线路无法暂停；原账号保持不变。"
				if ticket.SwitchRevoked {
					host.account.view.Error = "切换未完成：默认 Key 未连接，且旧 ACU 线路无法暂停。原账号已退出。"
				}
				host.account.bearer, host.account.expires = previousBearer, previousExpires
				host.account.session, host.account.userID, host.account.sessionID = previousSession, previousUserID, previousSessionID
				host.account.ticket = loginTicket{}
				host.account.keyRevision++
				host.account.mu.Unlock()
				host.account.keyOperation.Unlock()
				return disableErr
			}
		}
	} else if ticket.Switch && autoConnect {
		if err := host.disableAccountProvider(ctx); err != nil {
			host.account.mu.Lock()
			host.account.view = previousView
			host.account.view.Error = "切换未完成：新账号没有可用 Key，且旧 ACU 线路无法暂停。原账号已退出。"
			host.account.bearer, host.account.expires = previousBearer, previousExpires
			host.account.session, host.account.userID, host.account.sessionID = previousSession, previousUserID, previousSessionID
			host.account.ticket = loginTicket{}
			host.account.keyRevision++
			host.account.mu.Unlock()
			host.account.keyOperation.Unlock()
			return err
		}
	}
	host.account.keyOperation.Unlock()
	host.rememberAccount()
	return nil
}

func (host *server) useAccountKey(ctx context.Context, selected int) error {
	host.account.keyOperation.Lock()
	err := host.applyAccountKeyLocked(ctx, selected, 0)
	host.account.keyOperation.Unlock()
	return err
}

func (host *server) applyAccountKeyLocked(ctx context.Context, selected int, revision uint64) error {
	a := &host.account
	a.mu.Lock()
	view := a.view
	available := false
	for _, key := range view.Keys {
		if key.ID == selected && key.Available {
			available = true
		}
	}
	if !view.LoggedIn || !available || (revision != 0 && revision != a.keyRevision) || (a.ticket.State != "" && time.Now().Before(a.ticket.Expires)) {
		a.mu.Unlock()
		return errors.New("请登录后选择一个可用的 API Key")
	}
	if revision == 0 {
		a.keyRevision++
		revision = a.keyRevision
		a.view.ConnectingKey = false
	}
	identity := a.loginIdentity()
	bearer, site := host.account.bearer, host.account.view.Site
	expires := host.account.expires
	host.account.mu.Unlock()
	if expires <= time.Now().Unix() {
		return errors.New("账号正在自动续期，请稍后再切换 Key；已配置的 API Key 不受影响。")
	}
	var revealed struct {
		Key string `json:"key"`
	}
	if err := host.cloudJSON(ctx, http.MethodPost, site+"/api/token/"+strconv.Itoa(selected)+"/key", bearer, &revealed); err != nil {
		return err
	}
	current := func() bool {
		return a.view.LoggedIn && a.keyRevision == revision && a.loginIdentity() == identity && a.expires > time.Now().Unix()
	}
	guard := func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return current()
	}
	if err := host.saveConnection(ctx, site, revealed.Key, guard); err != nil {
		var saved *connectionSavedError
		if errors.As(err, &saved) {
			host.account.mu.Lock()
			if current() {
				a.view.Selected = selected
				a.view.ConnectingKey = false
				a.view.KeyRequired = true
				a.view.Error = "Key 已写入，但模型列表尚未同步；请重新选择此 Key 后再连接。"
			}
			host.account.mu.Unlock()
			host.rememberAccount()
		}
		return err
	}
	host.account.mu.Lock()
	if !current() {
		a.mu.Unlock()
		return errors.New("账号或 Key 已切换，请重新确认")
	}
	a.view.ConnectingKey, a.view.KeyRequired = false, false
	host.account.view.Selected = selected
	host.account.view.Error = ""
	host.account.mu.Unlock()
	host.rememberAccount()
	return nil
}

func (host *server) disableAccountProvider(ctx context.Context) error {
	host.networkMu.Lock()
	defer host.networkMu.Unlock()
	p, err := host.configuredProvider(ctx)
	if err != nil || p.ID == "" || p.Off {
		return err
	}
	return host.kernel.exchange(ctx, http.MethodPost, "/api/provider/off", map[string]string{"id": networkProviderID}, nil)
}

func acuConnectionFields(route networkRoute, key string) map[string]any {
	base := route.Base
	// ACU's public Responses API serves HTTP/SSE. This does not change
	// WebSocket transport from ChatGPT Desktop to the local gateway.
	return map[string]any{"id": "acu-runtime", "name": "ACU", "key": key, "chat": base + "/v1", "responses": base + "/v1", "anthropic": base, "modelsURL": base + "/v1/models", "socket": "off", "proxy": route.Proxy}
}

func (host *server) listConnectionModels(ctx context.Context, route networkRoute, key string) ([]string, error) {
	var listed struct {
		Models []struct {
			ID string `json:"id"`
		} `json:"models"`
	}
	if err := host.kernel.exchange(ctx, http.MethodPost, "/api/provider/list", acuConnectionFields(route, key), &listed); err != nil {
		return nil, err
	}
	ids := []string{}
	seen := map[string]bool{}
	for _, model := range listed.Models {
		if model.ID != "" && len(model.ID) <= 256 && !strings.ContainsAny(model.ID, "\r\n\t") && !seen[model.ID] {
			ids = append(ids, model.ID)
			seen[model.ID] = true
		}
	}
	if len(ids) == 0 {
		return nil, errors.New("此 Key 没有可用模型，请在 ACU 网站检查权限")
	}
	return ids, nil
}

func (host *server) saveACUConnection(ctx context.Context, address, key string) error {
	host.account.keyOperation.Lock()
	defer host.account.keyOperation.Unlock()
	host.account.mu.Lock()
	host.account.keyRevision++
	host.account.view.ConnectingKey = false
	host.account.mu.Unlock()
	return host.saveConnection(ctx, address, key, nil)
}

func validConnectionKey(key string) bool {
	return key != "" && len(key) <= 4096 && !strings.ContainsAny(key, "\r\n\t ,")
}

type connectionSavedError struct{ err error }

func (err *connectionSavedError) Error() string { return err.err.Error() }
func (err *connectionSavedError) Unwrap() error { return err.err }

func (host *server) saveConnection(ctx context.Context, address, key string, accountCurrent func() bool) error {
	base, err := acuBase(address)
	if err != nil {
		return err
	}
	key = strings.TrimSpace(key)
	if !validConnectionKey(key) {
		return errors.New("请输入完整的 ACU API Key")
	}
	host.networkMu.Lock()
	var checkAfterSave bool
	defer func() {
		host.networkMu.Unlock()
		if checkAfterSave && host.lifecycle != nil {
			host.startNetworkCheck(host.lifecycle)
		}
	}()
	existing, err := host.configuredProvider(ctx)
	if err != nil {
		return err
	}
	route := networkRoute{base, existing.Proxy}
	found := existing.ID != ""
	if found {
		existingBase, err := acuBase(existing.Chat)
		if err != nil {
			return errors.New("已有同名模型来源，请先在高级配置中检查，未覆盖原配置")
		}
		if accountCurrent != nil {
			route.Base = existingBase
		}
	}
	ids, err := host.listConnectionModels(ctx, route, key)
	if err != nil {
		return err
	}
	body := acuConnectionFields(route, key)
	if found {
		delete(body, "proxy")
	}
	body["models"], body["new"] = ids, !found
	var before map[string]agentCatalog
	if !found && host.recommendationFile != "" {
		host.recommendationMu.Lock()
		defer host.recommendationMu.Unlock()
		before = map[string]agentCatalog{}
		for _, agent := range supportedAgents {
			if catalog, err := host.readAgentCatalog(ctx, agent.ID); err == nil {
				before[agent.ID] = catalog
			}
		}
	}
	if accountCurrent != nil && !accountCurrent() {
		return errors.New("账号或 Key 已切换，未应用旧设置")
	}
	if err := host.kernel.exchange(ctx, http.MethodPost, "/api/provider/save", body, nil); err != nil {
		return err
	}
	host.office.close()
	host.networkRevision++
	if existing.Off {
		if err := host.kernel.exchange(ctx, http.MethodPost, "/api/provider/on", map[string]string{"id": "acu-runtime"}, nil); err != nil {
			return &connectionSavedError{err}
		}
	}
	// The add-form list is chat-only and does not persist the native media
	// catalog. Refresh the saved provider as the native editor does.
	if err := host.kernel.exchange(ctx, http.MethodPost, "/api/provider/models", map[string]string{"id": "acu-runtime"}, nil); err != nil {
		return &connectionSavedError{err}
	}
	if len(before) > 0 {
		// The connection is already saved. A failed receipt leaves its
		// models of unknown origin, so later sync will preserve them.
		_ = host.recordNewConnection(ctx, networkProviderID, before)
	}
	if err := host.applyClaudeCompactsLocked(ctx); err != nil {
		return &connectionSavedError{err}
	}
	if !found && supportedNetworkBase(route.Base) && host.networkFile != "" {
		_ = host.saveNetworkPrefs(networkPrefs{"auto", route})
		host.networkChecked = false
		checkAfterSave = true
	}
	return nil
}

func (host *server) configureACU(response http.ResponseWriter, request *http.Request) {
	var input struct {
		Base string `json:"base"`
		Key  string `json:"key"`
		ID   int    `json:"id"`
	}
	if json.NewDecoder(http.MaxBytesReader(response, request.Body, 8192)).Decode(&input) != nil {
		host.json(response, 400, map[string]string{"error": "无法读取连接配置"})
		return
	}
	if input.ID > 0 {
		ctx, cancel := context.WithTimeout(request.Context(), 45*time.Second)
		defer cancel()
		if err := host.useAccountKey(ctx, input.ID); err != nil {
			host.json(response, 400, map[string]string{"error": err.Error()})
			return
		}
		host.json(response, 200, map[string]bool{"ok": true})
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), 45*time.Second)
	defer cancel()
	if err := host.saveACUConnection(ctx, input.Base, input.Key); err != nil {
		host.json(response, 400, map[string]string{"error": err.Error()})
		return
	}
	host.json(response, 200, map[string]bool{"ok": true})
}

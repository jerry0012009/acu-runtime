(() => {
  const frame = document.getElementById('panel');
  const loading = document.getElementById('loading');
  const error = document.getElementById('panel-error');
  const token = document.querySelector('meta[name="acu-token"]').content;
  let visible = !document.hidden;
  let fitTimer;
  const report = message => { error.textContent = message; error.hidden = false; };
  const send = message => frame.contentWindow?.postMessage(message, location.origin);
  const { identity, retainFields, metrics } = globalThis.acuBillingAccount;
  const days = 7;
  let usageTab = false, billingFlight = false, billingIdentity, billingData, billingStatus = '', billingAttempt = 0;
  const showBilling = (status, data) => send({ type: 'acu:tray-billing', status, metrics: data ? metrics(data, days) : '' });

  async function refreshBilling() {
    if (!visible || !usageTab || billingFlight) return;
    billingFlight = true;
    let verified = false;
    try {
      const response = await fetch('/runtime/status');
      if (!response.ok) throw new Error();
      const { account } = await response.json();
      const current = identity(account);
      if (current !== billingIdentity) {
        billingIdentity = current;
        billingData = null;
        billingStatus = '';
        billingAttempt = 0;
      }
      if (!visible || !usageTab) return;
      if (account?.restoring || !account?.loggedIn || account.needsLogin) {
        billingData = null;
        billingAttempt = 0;
        showBilling(account?.restoring ? '正在恢复 ACU 登录…' : '登录 ACU 后查看账户余额与消费');
        return;
      }
      verified = true;
      if (Date.now() - billingAttempt >= 60_000) {
        if (!billingData) showBilling('正在读取 ACU 账户账单…');
        billingAttempt = Date.now();
        const response = await fetch(`/runtime/billing/account?days=${days}&page=1`, { headers: { 'X-ACU-Token': token } });
        if (response.status === 409) {
          billingData = null;
          billingAttempt = 0;
        }
        if (!response.ok) throw new Error();
        const result = await response.json();
        billingData = retainFields(result, billingData);
        billingStatus = result.loggedIn === false ? '登录 ACU 后查看账户余额与消费'
          : ['balance', 'currency', 'overview'].some(field => result.warnings?.[field]) || result.balanceQuota == null || !result.cnyPerQuota || !result.overview ? '部分账户账单暂不可用'
          : '';
      }
      if (visible && usageTab) showBilling(billingStatus, billingData?.loggedIn ? billingData : null);
    } catch {
      const cached = verified && billingData?.loggedIn ? billingData : null;
      const message = cached ? '账户账单刷新失败，显示上次数据' : '账户账单暂不可用';
      if (verified) billingStatus = message;
      if (visible && usageTab) showBilling(message, cached);
    } finally {
      billingFlight = false;
    }
  }
  const notifyVisibility = () => {
    send({ type: 'acu:visibility', visible });
    if (visible) refreshBilling();
    else if (usageTab) showBilling('正在读取 ACU 账户账单…');
  };
  setInterval(refreshBilling, 5000);
  const action = async command => {
    try {
      const response = await fetch('/runtime/desktop/action', { method: 'POST', headers: { 'Content-Type': 'application/json', 'X-ACU-Token': token }, body: JSON.stringify(command) });
      if (!response.ok) throw new Error((await response.json()).error);
      error.hidden = true;
    } catch (failure) { report(failure.message || '窗口操作失败，请重试'); }
  };
  window.addEventListener('message', event => {
    if (event.origin !== location.origin || event.source !== frame.contentWindow) return;
    if (event.data?.type === 'acu:tray-usage') {
      usageTab = event.data.active === true;
      if (usageTab) refreshBilling();
      return;
    }
    if (event.data?.type !== 'acu:window') return;
    const message = event.data;
    if (message.action === 'fit' && Number.isFinite(message.height) && message.height > 0) {
      clearTimeout(fitTimer);
      fitTimer = setTimeout(() => action({ action: 'fit', height: Math.ceil(message.height) }), 100);
    } else if (message.action === 'main' || message.action === 'hide') action({ action: message.action, query: String(message.query || '') });
  });
  window.addEventListener('acu:visibility', event => { visible = event.detail === true; notifyVisibility(); });
  document.addEventListener('visibilitychange', () => { visible = !document.hidden; notifyVisibility(); });
  window.addEventListener('focus', () => { visible = true; notifyVisibility(); });
  frame.addEventListener('load', notifyVisibility);
  const connect = async () => {
    try {
      const response = await fetch('/runtime/status');
      if (!response.ok) throw new Error('暂时无法连接 ACU');
      const status = await response.json();
      if (status.ready) {
        frame.src = '/kernel/?mode=panel&acu-surface=tray&acu-view=agents';
        frame.hidden = false;
        loading.hidden = true;
        return;
      }
      loading.textContent = status.routePhase || status.error || (status.starting ? status.phase : 'ACU 暂时无法连接，请在主窗口重试。');
    } catch (failure) { loading.textContent = failure.message; }
    setTimeout(connect, 2000);
  };
  const bridge = window.chrome?.webview || window.webkit?.messageHandlers?.external;
  bridge?.postMessage('wails:runtime:ready');
  connect();
})();

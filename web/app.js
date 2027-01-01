const app = document.getElementById('app');
const overlay = document.getElementById('overlay');
const token = document.querySelector('meta[name="acu-token"]').content;
const names = { codex: 'Codex', claude: 'Claude Code', workbuddy: 'WorkBuddy', hermes: 'Hermes' };
const icons = {
  copy: '<rect width="14" height="14" x="8" y="8" rx="2" ry="2"/><path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2"/>',
  grid: '<rect x="3" y="3" width="7" height="7" rx="2"/><rect x="14" y="3" width="7" height="7" rx="2"/><rect x="3" y="14" width="7" height="7" rx="2"/><rect x="14" y="14" width="7" height="7" rx="2"/>',
  link: '<path d="M10 13a5 5 0 0 0 7 .2l3-3a5 5 0 0 0-7-7l-2 2M14 11a5 5 0 0 0-7-.2l-3 3a5 5 0 0 0 7 7l2-2"/>',
  models: '<path d="m12 3 9 5-9 5-9-5 9-5ZM3 12l9 5 9-5M3 16l9 5 9-5"/>',
  settings: '<path d="M4 7h16M4 17h16"/><circle cx="8" cy="7" r="3"/><circle cx="16" cy="17" r="3"/>',
  arrow: '<path d="M5 12h14m-5-5 5 5-5 5"/>',
  refresh: '<path d="M20 7v5h-5M4 17v-5h5"/><path d="M6 7a7 7 0 0 1 12-1l2 3M4 15l2 3a7 7 0 0 0 12-1"/>',
  check: '<path d="m5 12 4 4 10-10"/>',
  close: '<path d="m6 6 12 12M6 18 18 6"/>',
  shield: '<path d="m12 3 8 3v6c0 5-8 9-8 9s-8-4-8-9V6l8-3Z"/><path d="m8 12 3 3 5-6"/>',
  terminal: '<path d="m4 6 5 6-5 6M13 18h7"/>',
  chat: '<path d="M21 15a4 4 0 0 1-4 4H8l-5 3V7a4 4 0 0 1 4-4h10a4 4 0 0 1 4 4z"/>',
  image: '<rect x="3" y="3" width="18" height="18" rx="3"/><circle cx="8" cy="8" r="2"/><path d="m21 15-5-5L5 21"/>',
  eye: '<path d="M2 12s4-7 10-7 10 7 10 7-4 7-10 7-10-7-10-7Z"/><circle cx="12" cy="12" r="3"/>',
  globe: '<circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3c5 5 5 13 0 18-5-5-5-13 0-18Z"/>',
  clock: '<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>',
  cpu: '<rect x="6" y="6" width="12" height="12" rx="3"/><path d="M9 2v4m6-4v4M9 18v4m6-4v4M2 9h4m-4 6h4m12-6h4m-4 6h4"/>',
  chevron: '<path d="m9 5 7 7-7 7"/>',
};
const icon = (name, className = '') => `<svg class="icon ${className}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${icons[name] || icons.grid}</svg>`;
const escapeHTML = (value = '') => String(value).replace(/[&<>"']/g, character => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[character]);
const ui = { page: 'overview', status: null, busy: false, frame: null, error: '', autoStarted: false, selected: null, applying: false, results: [], progress: '', accountBusy: false, keySelection: null, providerSelection: null, setup: null, disconnect: null, inventory: null, inventoryTab: 'all', inventoryBulk: null, inventorySaving: false, polling: false, connectionOpen: false };
try { ui.sidebarCollapsed = globalThis.localStorage?.getItem('acu-runtime.sidebar-collapsed') === '1'; } catch { ui.sidebarCollapsed = false; }
try {
  const width = Number(globalThis.localStorage?.getItem('acu-runtime.sidebar-width'));
  if (width) app.style.setProperty('--acu-sidebar-width', `${Math.max(180, Math.min(360, width))}px`);
} catch {}
const launchQuery = new URLSearchParams(globalThis.location?.search || '');
ui.agentInstall = null;
ui.agentVersions = {};
ui.agentUpdates = {};
if (launchQuery.get('page') === 'overview' || launchQuery.has('native')) ui.page = 'overview';
let pendingNative = launchQuery.get('native');
const nativeViews = new Set(['agents', 'providers', 'settings', 'library', 'usage', 'routing', 'plugins', 'masking']);
const billing = globalThis.createACUBilling?.({ app, ui, request, navigation, escapeHTML, icon });
const preferences = globalThis.createACUPreferences?.({ app, ui, request, navigation, escapeHTML });
const workReview = globalThis.createACUWorkReview?.({ app, ui, request, navigation, escapeHTML, icon });
const piChat = globalThis.createPiChat?.({ app, ui, request, navigation, icon, activeChoice, connectKernel });
const tapnow = globalThis.createACUTapnow?.({ app, ui, request, render: () => render(), activeChoice, escapeHTML, icon, toast, token });


// Display text only. Option values, refs and other identifiers never pass through this.
const kernelText = text => String(text ?? '').replace(/\bmagpie\b/gi, 'ACU内核');

async function request(path, options = {}) {
  const { allowProfileStateError, timeout, ...fetchOptions } = options;
  if (timeout && !fetchOptions.signal && typeof globalThis.AbortSignal?.timeout === 'function') fetchOptions.signal = AbortSignal.timeout(timeout);
  const response = await fetch(path, { ...fetchOptions, headers: { 'X-ACU-Token': token, ...options.headers } });
  const result = await response.json();
  const savedProfileState = allowProfileStateError && path === '/runtime/preferences/profile' && ['error','queued','generating'].includes(result.status) && (result.profile === null || Array.isArray(result.profile?.rays));
  const isStatus = path === '/runtime/status' || path === '/runtime/kernel/start';
  if (!response.ok || (result.error && !savedProfileState && !isStatus)) { const error = new Error(kernelText(result.error || `请求失败（${response.status}）`)); error.status = response.status; throw error; }
  return result;
}

async function requestKernel(path, options = {}) {
  const response = await fetch(path, { ...options, headers: { 'X-ACU-Token': token, ...options.headers } });
  const payload = typeof response.text === 'function' ? await response.text() : JSON.stringify(await response.json());
  let result = {};
  try { result = payload ? JSON.parse(payload) : {}; } catch { /* the proxy may return plain text for a transport error */ }
  if (!response.ok || result.error) throw new Error(kernelText(result.error || `内核请求失败（${response.status}）`));
  return result;
}

function pickerPriceText(label, snapshot, model, source) {
  const suffix = snapshot?.prices?.get(model);
  if (model && snapshot?.prices && nativeACUPriceTail.test(label)) return label.replace(nativeACUPriceTail, suffix ? ` · ACU · ${suffix}` : ' · ACU');
  return suffix ? `${label}${source ? ` · ${source}` : ''} · ${suffix}` : label;
}
const nativeACUPriceTail = / · ACU · <?x\d+\.\d{2}$/;

function pickerPriceAttrs(snapshot, model, source) {
  return model && !snapshot?.prices ? ` data-price-model="${escapeHTML(model)}" data-price-source="${escapeHTML(source)}"` : '';
}

function pickerPriceOption(value, label, selected, snapshot, model = '', source = '') {
  return `<option value="${escapeHTML(value)}"${selected ? ' selected' : ''}${pickerPriceAttrs(snapshot, model, source)}>${escapeHTML(pickerPriceText(label, snapshot, model, source))}</option>`;
}

async function loadPickerPrices(snapshot, containers) {
  try {
    const { models, warning } = await request('/runtime/billing/prices', { timeout: 10000 });
    const active = containers();
    if (!active.length || warning || !Array.isArray(models)) return;
    snapshot.prices = new Map(models.map(model => [model.model_name, globalThis.acuPickerPrice(model)]));
    // Keep an open picker, its current selection and focus intact.
    for (const label of active.flatMap(container => [...container.querySelectorAll('[data-price-model]')])) {
      label.textContent = pickerPriceText(label.textContent, snapshot, label.dataset.priceModel, label.dataset.priceSource);
      delete label.dataset.priceModel;
      delete label.dataset.priceSource;
    }
  } catch { /* Price information must not block selecting or configuring a model. */ }
}

function acuModelSource(ref) {
  return (ui.status?.connection?.choices || []).find(choice => ref.startsWith(choice.id + '/'));
}

function catalogPriceLabel(model, snapshot) {
  const label = model.name || model.id;
  const source = !model.own && acuModelSource(model.id);
  if (!source) return escapeHTML(label);
  const id = model.id.slice(source.id.length + 1);
  const name = source.name || 'ACU';
  const suffix = label.endsWith(` · ${name}`) ? '' : name;
  return `<span${pickerPriceAttrs(snapshot, id, suffix)}>${escapeHTML(pickerPriceText(label, snapshot, id, suffix))}</span>`;
}

function toast(message) {
  const target = document.getElementById('toast');
  target.textContent = message;
  target.classList.add('show');
  clearTimeout(toast.timer);
  toast.timer = setTimeout(() => target.classList.remove('show'), 4000);
}

async function refresh(rescan = false, quiet = false) {
  if (ui.inventorySaving) return;
  if (ui.polling) return ui.polling;
  ui.polling = refreshStatus(rescan, quiet);
  return ui.polling;
}

async function refreshStatus(rescan, quiet) {
  clearTimeout(refresh.timer);
  if (!quiet) { ui.busy = true; render(); }
  try {
    if (rescan && ui.status?.ready) {
      const response = await fetch('/api/agents/rescan', { method: 'POST', headers: { 'X-ACU-Token': token } });
      if (!response.ok) throw new Error(`内核扫描失败（${response.status}）`);
    }
    const previousAccount = ui.status?.account;
    const previousReady = ui.status?.ready;
    const previousState = JSON.stringify(ui.status);
    const previousUpdate = ui.status?.update;
    const status = await request('/runtime/status', {timeout: 28000});
    // A full status request can outlive several independent updater snapshots.
    if (ui.runtimeUpdatePolling || ui.status?.update !== previousUpdate) status.update = ui.status.update;
    if (status.ready) ui.lastAgents = status.agents;
    else if (ui.lastAgents) status.agents = ui.lastAgents;
    if (!status.connection?.known && (ui.status?.connection?.known || ui.status?.connection?.stale)) {
      status.connection = { ...ui.status.connection, ...status.connection, choices: ui.status.connection.choices, known: false, stale: true };
    }
    ui.status = status;
    if (ui.page === 'settings' && status.desktop && status.ready && (!previousReady || (!ui.network && !ui.networkError))) loadNetworkSettings();
    if (ui.page === 'settings' && status.desktop && !ui.nativeGPTProxy && !ui.nativeGPTProxyBusy) loadNativeGPTProxy();
    if(ui.status.desktop && !ui.startup && !ui.startupLoading){ui.startupLoading=true;try{ui.startup=await request('/runtime/startup');}catch{ui.startup={supported:false,error:'自启动状态暂时无法读取'};}finally{ui.startupLoading=false;}}
    billing?.syncAccount();
    preferences?.syncAccount();
    workReview?.syncAccount();
    if (ui.toolsPending) pollToolPreparation();
    else if (!ui.toolTaskRestored) {
      ui.toolTaskRestored = true;
      request('/runtime/capabilities/prepare').then(result=>{
        if (result.id && !ui.toolTask) {
          ui.toolTask=result.id;ui.toolRequest={provider:result.provider,agents:result.agents,videoOnly:false};showToolPreparation(result);
        }
      }).catch(()=>{});
    }
    if (ui.status.desktop && ui.status.update?.supported && !ui.startupUpdateChecked) {
      ui.startupUpdateChecked = true;
      // One read-only release check per window session. Installation is
      // always behind the visible confirmation, never the startup check.
      if (!['checking', 'available', 'downloading', 'restarting', 'manual'].includes(ui.status.update.phase)) {
        request('/runtime/update/check', { method: 'POST' }).catch(() => {});
      }
    }
    if (ui.status.ready && ui.status.desktop && !ui.agentVersionChecking && (!ui.agentVersionChecked || Date.now() - ui.agentVersionChecked > (ui.agentVersionsPending ? 5000 : 60000))) {
      checkAgentVersions();
    }
    if (ui.status.agentInstall?.phase && !(ui.status.agentInstall.update && ui.status.agentInstall.agent === 'codex')) {
      const install = ui.status.agentInstall;
      const info = ui.agentVersions[install.agent === 'codex' ? 'chatgpt' : 'workbuddy-desktop'];
      if (!(install.update && install.phase === 'complete' && info?.installed && info.latest && !info.update && !info.error)) ui.agentInstall = install;
    }
    if (ui.status.connection?.known && ui.providerSelection !== null && !(ui.status.connection.choices || []).some(choice => choice.id === ui.providerSelection)) ui.providerSelection = '';
    if (previousAccount?.username !== ui.status.account?.username || previousAccount?.site !== ui.status.account?.site) ui.keySelection = null;
    if (previousAccount && (previousAccount.identity !== ui.status.account?.identity || previousAccount.selected !== ui.status.account?.selected)) ui.providerSelection = null;
    if (ui.status.ready && ui.selected === null) ui.selected = new Set((ui.status.agents || []).filter(agent => agent.detected && !agent.connected).map(agent => agent.id));
    if (ui.status.desktop && !ui.autoStarted) {
      ui.autoStarted = true;
      if (!ui.status.ready && !ui.status.starting && !ui.status.routePhase) {
        const started = await request('/runtime/kernel/start', { method: 'POST' });
        ui.status = { ...started, update: ui.status.update };
      }
    }
    piChat?.syncAccount();
    ui.error = ui.status.error || '';
    if (ui.status.desktop && ui.status.ready && !ui.applying && !ui.setup && !ui.capabilities && !ui.toolsPending) {
      const choice = activeChoice();
      const agents = (ui.status.agents || []).filter(agent => agent.detected && agent.connected).map(agent => agent.id);
      const identity = choice && agents.length ? JSON.stringify([choice.id, choice.masked, agents]) : '';
      if (identity && ui.autoVideoReading !== identity) {
        ui.autoVideoReading = identity;
        request(`/runtime/capabilities?provider=${encodeURIComponent(choice.id)}`).then(view => {
          if (view.videoReadingEnabled === false || (view.videoReadingReady && agents.every(id => view.tools?.some(tool => tool.name === 'acu-video-reader' && tool.agents?.includes(id))))) return;
          return beginToolPreparation(choice.id,agents,true);
        }).catch(error => { ui.results = [...ui.results.filter(item => item.id !== 'tools'),
          {id:'tools',ok:false,message:`视频读取自动配置未完成：${error.message}`}]; render(); });
      }
    }
    if (ui.inventory && previousState !== JSON.stringify(ui.status)) {
      const scroll = overlay.querySelector('.recommendation-body')?.scrollTop || 0;
      const expanded = new Set([...(overlay.querySelectorAll?.('[data-flow-key][open]') || [])].map(detail => detail.dataset.flowKey));
      const searching = document.activeElement?.id === 'inventory-search';
      const caret = searching ? document.activeElement.selectionStart : null;
      openModelInventory(ui.inventory);
      for (const detail of overlay.querySelectorAll?.('[data-flow-key]') || []) detail.open = expanded.has(detail.dataset.flowKey);
      const body = overlay.querySelector('.recommendation-body');
      if (body) body.scrollTop = scroll;
      if (searching) {
        const search = overlay.querySelector('#inventory-search');
        search?.focus({ preventScroll: true });
        if (caret !== null) search?.setSelectionRange?.(caret, caret);
      }
    }
    if (quiet && previousState !== JSON.stringify(ui.status) && ['agents', 'overview', 'settings'].includes(ui.page)) render();
    if (ui.status.ready && pendingNative) {
      const view = pendingNative;
      pendingNative = null;
      if (nativeViews.has(view)) openNative(view, '', false, launchQuery.get('tab') || '', '', '', launchQuery);
    }
  } catch (error) {
    ui.error = error.message;
    if (ui.status) ui.status = { ...ui.status, ready: false, starting: false, connection: { ...ui.status.connection, known: false, stale: true } };
    if (quiet && ['agents', 'overview', 'settings'].includes(ui.page) && !ui.setup) render();
  }
  finally { ui.polling = false; ui.busy = false; if (!quiet) render(); pollRuntimeUpdate(); maybeNotifyUpdate(); refresh.timer = setTimeout(() => refresh(false, true), ui.applying || ui.status?.routePhase || ui.status?.starting || ui.status?.account?.pending ? 1500 : 4000); }
}

function navigation() {
  return `<aside class="sidebar${ui.sidebarCollapsed ? ' sidebar-collapsed' : ''}"><div class="brand-row"><a class="brand" href="#overview" data-page="overview" aria-label="ACU Runtime 首页"><span class="brand-symbol">A</span><span>ACU<span class="brand-sub">RUNTIME</span></span></a><button class="sidebar-toggle" type="button" data-action="toggle-sidebar" aria-label="${ui.sidebarCollapsed ? '展开侧边栏' : '折叠侧边栏'}" aria-expanded="${!ui.sidebarCollapsed}" title="${ui.sidebarCollapsed ? '展开侧边栏' : '折叠侧边栏'}">${ui.sidebarCollapsed ? '›' : '‹'}</button></div><div class="sidebar-resizer" data-sidebar-resizer role="separator" aria-label="调整侧栏宽度" title="拖动调整侧栏宽度"></div>
    <nav aria-label="主导航">${[['overview', 'grid', '工作台'], ['conversation', 'chat', 'ACU对话'], ['work-review', 'clock', '工作回顾'], ['preferences', 'shield', '我的偏好'], ['usage', 'clock', '用量与费用'], ['routing', 'link', '请求记录'], ['settings', 'settings', '设置']].map(([page, glyph, label]) => `<button class="nav-item ${ui.page === page ? 'active' : ''}" data-page="${page}" aria-label="${label}" title="${label}" ${ui.page === page ? 'aria-current="page"' : ''}>${icon(glyph)}<span>${label}</span></button>`).join('')}</nav>
    <div class="sidebar-bottom"></div></aside>`;
}

function header(eyebrow, title, subtitle, action = '') {
  return `<div class="page-heading"><div><div class="eyebrow">${eyebrow}</div><h1>${title}</h1><p>${subtitle}</p></div>${action}</div>`;
}

function kernelBanner() {
  const status = ui.status;
  if (status?.ready) {
    if (!status.kernelUpdate) return '';
    return `<section class="kernel-banner" role="status"><strong>${status.kernelUpdate === 'manual' ? '当前 ACU内核可继续使用' : 'ACU内核正在后台更新'}</strong>${status.kernelUpdate === 'manual' ? '<button class="button secondary" data-native-view="settings">打开 ACU内核更新设置</button>' : ''}</section>`;
  }
  if (status?.routePhase) return ui.setupProgress ? '' : `<section class="kernel-banner" role="status"><strong>${escapeHTML(status.routePhase)}</strong></section>`;
  const preparing = status ? status.starting : !ui.error;
  const percent = status?.downloadTotal > 0 ? ` · ${Math.min(100, Math.round(status.downloaded / status.downloadTotal * 100))}%` : '';
  return `<section class="kernel-banner" role="status"><div class="kernel-glyph">${icon('refresh', preparing ? 'spinning' : '')}</div><div class="banner-copy"><strong>${escapeHTML(preparing ? '正在准备 ACU' + percent : 'ACU 暂时无法连接')}</strong><p>${escapeHTML(preparing ? status?.phase || '正在读取本机状态' : ui.error || '本机内核尚未连接，已有 Agent 配置不会被删除。')}</p></div><button class="button secondary" data-action="connect" ${preparing || ui.busy || ui.applying ? 'disabled' : ''}>${preparing ? '准备中' : '重试'}</button></section>`;
}

function activeChoice() {
  if (ui.status?.account?.connectingKey || ui.status?.account?.keyRequired) return;
  const connection = ui.status?.connection || {};
  const provider = ui.providerSelection === null ? connection.provider : ui.providerSelection;
  if (provider === connection.provider && !connection.configured) return;
  return connection.choices?.find(choice => choice.id === provider);
}

// Recommended candidates are intersected with the account's current model list.
// The provider's full list remains available.
const defaultACURecommendations = ['acu-auto', 'claude-fable-5-2', 'claude-opus-5-5', 'claude-haiku-5-5', 'deepseek-v4.1-flash', 'deepseek-v4-pro', 'gemini-4-hydrogen', 'glm-5.3', 'gpt-6-luna', 'gpt-6.1-terra', 'gpt-6.2-astra', 'gpt-6.2-sol', 'grok-4.7', 'kimi-k3.1-pro'];
const additionalACURecommendations = ['gemini-4-neon', 'gpt-6.3-astra'];
const recommendedACUModels = [...defaultACURecommendations, ...additionalACURecommendations];
const supersedingACUModels = {
  'claude-opus-4-8': 'claude-opus-5-5', 'claude-opus-4.8': 'claude-opus-5-5', 'claude-opus-5': 'claude-opus-5-5', 'claude-opus-5.5': 'claude-opus-5-5',
  'claude-fable-5': 'claude-fable-5-2', 'claude-fable-5-1': 'claude-fable-5-2',
  'claude-sonnet-5': 'claude-sonnet-5-5', 'claude-haiku-4-5': 'claude-haiku-5-5', 'claude-haiku-4-5-20251001': 'claude-haiku-5-5',
  'kimi-k3': 'kimi-k3.1-pro', 'grok-4.6': 'grok-4.7', 'glm-5.1': 'glm-5.3', 'glm-5.2': 'glm-5.3',
  'gemini-3.8-flash': 'gemini-4-hydrogen',
  'claude-opus-4-6': 'claude-opus-5-5', 'claude-opus-4-7': 'claude-opus-5-5',
  'claude-sonnet-4-6': 'claude-sonnet-5-5',
  'gpt-5.4': 'gpt-6.2-sol', 'gpt-5.5': 'gpt-6.2-sol', 'gpt-5.6': 'gpt-6.2-sol',
  'gpt-5.6-sol': 'gpt-6.2-sol', 'gpt-5.6-sol-fast': 'gpt-6.2-sol',
  'gpt-6-sol': 'gpt-6.2-sol', 'gpt-6.1-sol': 'gpt-6.2-sol', 'gpt-6-astra': 'gpt-6.2-astra',
  'gpt-5.6-terra': 'gpt-6.1-terra', 'gpt-5.6-terra-fast': 'gpt-6.1-terra',
  'gpt-5.6-luna': 'gpt-6-luna', 'gpt-5.6-luna-fast': 'gpt-6-luna',
  'deepseek-v4-flash': 'deepseek-v4.1-flash',
};
function successorACUModel(choice, model) {
  const successor = supersedingACUModels[model];
  return successor && choice?.models?.includes(successor) ? successor : '';
}
function recommendedModels(choice) {
  return recommendedACUModels.filter(model => choice?.models?.includes(model)).sort((a, b) => a.localeCompare(b));
}

function defaultSetupModel(models) {
  return models.find(model => defaultACURecommendations.includes(model)) || [...models].sort((a, b) => a.localeCompare(b))[0] || '';
}

function setupModels(choice, accepts = () => true) {
  const recommended = recommendedModels(choice).filter(accepts);
  return [...recommended, ...(choice?.models || []).filter(model => !recommended.includes(model) && accepts(model)).sort((a, b) => a.localeCompare(b))];
}

function setupModelOptions(choice, models, selected) {
  const recommended = new Set(recommendedModels(choice));
  return [[true, '推荐模型'], [false, '其他可选']].map(([preferred, label]) => {
    const options = models.filter(model => recommended.has(model) === preferred).map(model => setupModelOption(choice, model, selected)).join('');
    return options ? `<optgroup label="${label}">${options}</optgroup>` : '';
  }).join('');
}

function setupModelOption(choice, model, selected) {
  return pickerPriceOption(model, model, selected === model, ui.setup, model, choice.name || 'ACU');
}

function agentRecommendation(agent, choice, selectedModel, settings) {
  const options = agent?.modelOptions || [];
  const nativeModels = [...new Set(options.filter(option => !option.ref && option.value).map(option => option.label || option.value))];
  const availableModels = setupModels(choice, model => agent.id === 'workbuddy' || (options.some(option => option.ref === `${choice.id}/${model}`) && !agent.catalog?.models?.some(row => row.id === `${choice.id}/${model}` && modelIsHidden(agent, row))));
  const recommendedModel = defaultSetupModel(availableModels);
  const model = availableModels.includes(selectedModel) ? selectedModel : recommendedModel;
  const namesByAgent = {
    codex: { summary: '设置 ACU 默认模型，并同步可选模型。你仍然在 Codex 中使用。', change: '已有聊天保留原来的模型；在聊天中选择 ACU 来源的模型后，该聊天才使用 ACU。原生 ChatGPT 模型继续使用原账号。', retained: '保留已有聊天、原生登录和工具权限。' },
    claude: { summary: '将主模型接入 ACU，继续使用 Claude Code 的工具与权限确认。', change: '只指定主模型，不统一替换快速任务、子任务等模型；这些请求按现有路由处理。', retained: '保留现有工具权限和其他角色的选模设置。' },
    workbuddy: { summary: '把 ACU 模型准备到列表，仍由你在 WorkBuddy 任务内选择。', change: '选择 ACU 模型的任务才走对应 ACU 来源，不改变其他任务的选择。', retained: '保留应用内选模与权限确认；同时同步其他已启用的模型来源。' },
    hermes: { summary: '设置 ACU 默认模型，保留 Hermes 的 bot 内部选模。', change: '更改默认模型；bot 已有的模型覆盖设置不在本次统一替换。', retained: '保留其他角色的选模和现有工具权限。' },
  };
  const copy = namesByAgent[agent.id];
  const named = (reference, models = []) => {
    const entry = models.find(item => item.id === reference);
    return entry ? `${entry.name || entry.id}${entry.pname ? ` · ${entry.pname}` : ''}` : reference;
  };
  const fallback = (field, automatic, missing, models) => {
    if (!settings) return ['暂未读取到配置', '待确认'];
    if (settings[field] === 'off') return ['补充服务已关闭', '未启用'];
    const reference = settings[field] && settings[field] !== settings[missing] ? settings[field] : settings[automatic];
    return reference ? [named(reference, settings[models]), '已有配置'] : ['未配置补充服务', '待补齐'];
  };
  const vision = fallback('vision', 'visionAuto', 'visionMissing', 'visionModels');
  const imageGen = fallback('imageGen', 'imageGenAuto', 'imageGenMissing', 'imageGenModels');
  const searchAPI = settings?.searchAPIs?.find(api => api.ready && !api.off);
  const searcher = settings?.searchProvider;
  const search = !settings ? ['暂未读取到配置', '待确认'] : searcher ? [named(searcher, (settings.searchChoices || []).flatMap(item => item.models || [])), settings.searchFailed || settings.searchUnused ? '需检查' : '已有配置'] : searchAPI ? [searchAPI.name || searchAPI.vendor, '已有配置'] : ['未配置补充搜索来源', '待补齐'];
  const routeModel = agent.id === 'workbuddy' ? '在任务中选择的 ACU 模型' : model;
  const capabilities = [
    ['看图', `${routeModel || '所选模型'} 原生识图优先；补充识图：${vision[0]}。`, vision[1]],
    ['读文档', '应用内文件工具；扫描 PDF 使用识图或 OCR。', '依文件而定'],
    ['联网搜索', `应用发起搜索后，沿用现有处理规则。补充来源：${search[0]}。`, search[1]],
    ['生图', `沿用现有生图工具；补充生图：${imageGen[0]}。本次不新增 MCP。`, imageGen[1]],
    ['生视频', '使用媒体工具生成并保存视频。', '可在媒体设置中检查'],
    ['读视频', '读取本地 MOV / MP4 画面，沿用识图模型。', '一键准备'],
  ];
  return { nativeModels, availableModels, recommendedModel, model, capabilities, ...copy };
}

function compactConnection() {
  const account = ui.status?.account || {};
  if (account.connectingKey) return `<section class="panel quick-connection" role="status">正在连接 ${escapeHTML(account.username)} 的默认 Key…</section>`;
  const choice = activeChoice();
  const choices = ui.status?.connection?.choices || [];
  const saved = ui.status?.connection?.stale || !ui.status?.ready;
  const connected = choice && !saved;
  return `<section class="panel quick-connection ${connected ? 'is-connected' : 'needs-connection'}" aria-label="ACU 连接"><div class="connection-identity"><span class="quick-check ${connected ? 'complete' : ''}" aria-hidden="true">${icon(connected ? 'check' : 'link')}</span><div><h2>${connected ? '已连接 ACU' : saved ? choice ? '已保存 ACU 连接' : 'ACU 连接状态待确认' : '连接 ACU'}</h2><p>${connected ? `${choice.models?.length || 0} 个可用模型` : saved ? '等待本机内核确认连接' : '登录后自动连接，也可以使用已有 Key。'}</p></div></div>
    <div class="connection-controls">${account.loggedIn && !account.needsLogin ? `<button type="button" class="text-button account-name" data-action="manage-connection" aria-controls="connection-manager" aria-expanded="${ui.connectionOpen}" title="切换登录">${escapeHTML(account.username || 'ACU 账号')}${icon('chevron')}</button>` : `<button class="button ${choice ? 'secondary' : 'primary'} login-button" data-action="account-login" ${ui.applying || ui.accountBusy || (account.pending && !account.restoring) || !ui.status?.desktop ? 'disabled' : ''}>${icon('arrow')}${account.restoring ? '重新登录 ACU' : account.pending ? '登录中…' : account.needsLogin ? '重新登录 ACU' : '登录 ACU'}</button>`}
    ${choices.length || account.loggedIn ? `<div class="connection-key-group"><select id="quick-key" aria-label="启用的 API Key" ${ui.applying || ui.accountBusy ? 'disabled' : ''}><option value="" ${!choice ? 'selected' : ''}>选择 API Key</option>${choices.map(current => `<option value="local:${escapeHTML(current.id)}" ${choice?.id === current.id ? 'selected' : ''}>${escapeHTML(current.name || 'ACU')} · ${escapeHTML(current.masked || '已保存 Key')}</option>`).join('')}${account.loggedIn ? (account.keys || []).filter(key => key.available).map(key => `<option value="account:${key.id}">${escapeHTML(key.name || `Key #${key.id}`)}</option>`).join('') : ''}</select><button class="text-button connection-manage" data-action="manage-connection" aria-expanded="${ui.connectionOpen}">${choice ? '更换 Key' : '使用 API Key'}</button></div>` : '<button class="text-button connection-manage" data-action="manage-connection" aria-expanded="false">使用 API Key</button>'}</div>
    ${account.pending ? `<span class="login-progress" role="status">${account.restoring ? '正在恢复官网登录' : '等待登录窗口确认'} <button class="text-button" data-action="account-cancel">取消</button></span>` : ''}
    ${[account.error, ui.status?.connection?.error].filter(Boolean).map(message => `<span class="quick-error" role="alert">${escapeHTML(message)}</span>`).join('')}</section>`;
}

function usageGuide() {
  const connected = activeChoice();
  const configured = connected && (ui.status?.agents || []).some(agent => agent.connected && !agent.needsRepair);
  const steps = `<ol class="welcome-steps" aria-label="使用指南"><li><span class="flow-number ${connected ? 'complete' : ''}" aria-label="步骤 1">${connected ? icon('check') : '1'}</span><div><strong>连接 ACU</strong><p>登录或粘贴 API Key</p></div></li><li><span class="flow-number ${configured ? 'complete' : ''}" aria-label="步骤 2">${configured ? icon('check') : '2'}</span><div><strong>一键配置</strong><p>选择应用，自动接入模型与工具</p></div></li><li><span class="flow-number" aria-label="步骤 3">3</span><div><strong>打开 Agent 试用</strong><p>按提示重开，选择 ACU 模型开始使用</p></div></li></ol>`;
  return !connected || !configured ? steps : `<details class="welcome-help"><summary>如何开始使用？</summary>${steps}</details>`;
}

function overviewPage() {
  return `${header('', '工作台', '管理本机 Agent 接入与模型来源。', ui.status?.desktop ? '<button class="button secondary" data-action="show-panel">快捷面板</button>' : '')}
    <div id="home-preparation">${kernelBanner()}</div><div id="home-connection">${compactConnection()}</div>
    <div id="connection-manager" ${ui.connectionOpen ? '' : 'hidden'}>${ui.connectionOpen ? `<section class="panel setup-stage"><div class="manager-heading"><h2>管理连接</h2><button class="text-button" data-action="manage-connection">收起</button></div>${connectionContent()}</section>` : ''}</div>
    <div id="home-workbench">${usageGuide()}${agentsPage()}</div>`;
}

function agentsPage() {
  const agents = ui.status?.agents || Object.entries(names).map(([id, name]) => ({ id, name }));
  const detected = agents.filter(agent => agent.detected);
  const restarting = agents.filter(agent => agent.connected && agent.restartRequired);
  const configured = activeChoice() && detected.some(agent => agent.connected && !agent.needsRepair);
  return `<section class="agent-stage" aria-label="我的 Agent"><div class="workbench-heading"><div><h2>我的 Agent <span class="count-label">${detected.length}</span></h2><p>${configured ? '已接入，可前往 WorkBuddy 等应用选择 ACU 模型试用。' : activeChoice() ? '点击一键配置，自动接入模型与常用工具。' : '先登录或连接 ACU，再一键配置。'}</p></div><div class="workbench-actions"><button class="text-button workbench-utility" data-action="capabilities" ${!ui.status?.ready || !activeChoice() || ui.applying ? 'disabled' : ''}>图片、视频与搜索</button><button class="icon-button workbench-utility" title="重新检测 Agent" aria-label="重新检测 Agent" data-action="refresh" ${ui.busy || ui.applying ? 'disabled' : ''}>${icon('refresh', ui.busy ? 'spinning' : '')}</button><button class="button primary batch-configure" data-action="apply-agents" ${!ui.status?.ready || !activeChoice() || !detected.length || ui.busy || ui.applying || ui.accountBusy ? 'disabled' : ''}>${ui.applying ? escapeHTML(ui.progress) : '一键配置'}${icon('arrow')}</button></div></div>
    <div id="home-updates">${homeUpdates()}</div>${agentInstallPanel(detected.length)}${detected.length ? `<div class="agent-grid">${detected.map(agentCard).join('')}</div>` : ''}
    ${setupResults()}
    <details class="optional-agents" data-agent-section="other" ${ui.otherAgentsOpen ? 'open' : ''}><summary>其他 Agent ${icon('chevron')}</summary>${tapnow?.html() || '<div class="optional-agent"><strong>TapNow</strong><span>Chrome 扩展</span></div>'}</details>
    ${ui.status?.ready && !ui.applying ? `<details class="optional-agents" data-agent-section="install" ${ui.installAgentsOpen ? 'open' : ''}><summary>安装其他 Agent ${icon('chevron')}</summary><div class="agent-install-options">${['workbuddy','codex'].filter(id => !detected.some(agent => agent.id === id)).map(id => `<div><strong>${id === 'codex' ? 'ChatGPT 桌面端' : 'WorkBuddy'}</strong><span>${id === 'codex' ? '首次下载约 1 GB' : '国内官方下载'}</span><button class="button secondary" data-action="install-agent" data-agent-id="${id}" ${!ui.status?.desktop || !activeChoice() || ui.agentInstall && !['complete','error'].includes(ui.agentInstall.phase) ? 'disabled' : ''}>安装并配置 ${id === 'codex' ? 'ChatGPT' : 'WorkBuddy'} ${icon('arrow')}</button></div>`).join('')}</div><button class="workbench-catalog-entry" data-native-view="agents" data-native-focus="agentsInstall"><span class="workbench-catalog-icon">${icon('terminal')}</span><span><strong>Agent 安装目录</strong><small>Claude Code、Gemini CLI、OpenCode 等</small></span>${icon('arrow')}</button></details>` : ''}
    <div class="workbench-tool-entry"><button class="workbench-catalog-entry" data-native-view="library" data-native-tab="mcp" ${!ui.status?.ready ? 'disabled' : ''}><span class="catalog-entry-icon">${icon('grid')}</span><span><strong>安装工具与 MCP</strong><small>MCP 服务、技能与应用分配</small></span>${icon('arrow')}</button></div>
    ${restarting.length ? `<div class="restart-summary" role="status">${icon('refresh')}<span>${restarting.map(agent => escapeHTML(agent.name)).join('、')}：保存工作后重新打开，让配置生效。</span></div>` : ''}</section>`;
}

function setupResults() {
  const current = ui.setupProgress;
  const results = current ? [{ ...current, pending: true, message: ui.status?.routePhase || current.message }, ...ui.results] : ui.results;
  const blocked = !ui.status?.ready || !activeChoice() || ui.applying || ui.accountBusy ? 'disabled' : '';
  return `${results.length ? `<div class="setup-results" aria-live="polite">${results.map(result => `<div class="setup-result ${result.pending ? 'pending' : result.ok ? '' : 'failed'}"><strong>${escapeHTML(names[result.id] || (result.id === 'tools' ? '图片、视频与搜索' : result.id))}</strong><span>${result.pending ? icon('refresh','spinning') : ''}${escapeHTML(result.message)}</span></div>`).join('')}</div>` : ''}
    ${ui.results.some(result => !result.ok && names[result.id]) ? `<button class="button secondary" data-action="retry-setup" ${blocked}>重试未完成应用</button>` : ''}${ui.results.some(result => !result.ok && !result.pending && result.id === 'tools') ? `<button class="button secondary" data-action="retry-tools" ${blocked}>重试未完成工具</button>` : ''}`;
}

app.addEventListener('toggle', event => {
  const section = event.target.dataset?.agentSection;
  if (section === 'other') { ui.otherAgentsOpen = event.target.open; tapnow?.load(event.target.open); }
  if (section === 'install') ui.installAgentsOpen = event.target.open;
}, true);

function agentInstallPanel(count) {
  const install = ui.agentInstall;
  if (!install && (!ui.status?.ready || ui.applying || ui.accountBusy)) return '';
  if (install?.update || (count && (!install || install.phase === 'complete'))) return '';
  const running = install && !['complete', 'error'].includes(install.phase);
  const name = install?.agent === 'codex' ? 'ChatGPT' : 'WorkBuddy';
  const percent = install?.total > 0 ? Math.min(100, Math.round(install.downloaded / install.total * 100)) : null;
  const disabled = !ui.status?.desktop || !ui.status?.ready || !activeChoice() || running || ui.applying;
  if (install && running) {
    const phase = ({waiting:'准备中',checking:'检查中',downloading:'下载中',installing:'安装中',configuring:'配置中',opening:'正在打开'})[install.phase] || '准备中';
    return `<section class="agent-install-panel" aria-label="安装 Agent"><div class="agent-install-heading"><h2>正在安装 ${name}</h2><span role="status">${phase}${percent != null && install.phase === 'downloading' ? ` · ${percent}%` : ''}</span></div>${install.phase === 'downloading' ? `<progress aria-label="${name} 下载进度" max="100" ${percent != null ? `value="${percent}"` : ''}></progress>` : ''}${install.phase === 'installing' && ui.status?.platform === 'windows' ? '<p>请完成 Windows 安装确认</p>' : ''}${['waiting','checking','downloading'].includes(install.phase) ? '<button class="text-button" data-action="cancel-agent-install">取消安装</button>' : ''}</section>`;
  }
  if (install?.phase === 'error') return `<section class="agent-install-panel" aria-label="安装 Agent"><h2>${name} 安装未完成</h2><p role="alert">${escapeHTML(install.message)}</p><button class="button secondary" data-action="install-agent" data-agent-id="${install.agent}" ${disabled ? 'disabled' : ''}>重试安装 ${name}</button></section>`;
  if (install?.phase === 'complete') return `<section class="agent-install-panel" aria-label="安装 Agent"><h2>${name} 已准备</h2><p>打开 ${name}，选择 ACU 模型</p></section>`;
  return `<section class="agent-install-panel" aria-label="安装 Agent"><h2>安装 Agent</h2>${!activeChoice() ? '<p>先连接 ACU，再选择应用</p>' : ''}<div class="agent-install-options"><div><strong>WorkBuddy</strong><span>推荐 · 国内官方下载</span><button class="button primary" data-action="install-agent" data-agent-id="workbuddy" ${disabled ? 'disabled' : ''}>安装并配置 WorkBuddy</button></div><div><strong>ChatGPT 桌面端</strong><span>首次下载约 1 GB</span><button class="button secondary" data-action="install-agent" data-agent-id="codex" ${disabled ? 'disabled' : ''}>安装并配置 ChatGPT</button></div></div></section>`;
}

async function updateDesktopAgent(id) {
  if (id === 'chatgpt') throw new Error('ChatGPT 桌面端请使用应用内更新');
  const agent=id==='chatgpt'?'codex':'workbuddy';
  ui.agentInstall=await request('/runtime/agents/install',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({agent,update:true})});
  const deadline=Date.now()+60*60*1000;
  while(Date.now()<deadline){
    const result=await request('/runtime/agents/install');ui.agentInstall=result;render();
    if(result.phase==='complete') return result;
    if(result.phase==='error') throw new Error(result.message);
    await new Promise(resolve=>setTimeout(resolve,1500));
  }
  throw new Error('客户端更新尚未完成，请查看应用提示');
}
async function installAgent(id, update = false) {
  if(update) { try { await updateDesktopAgent(id==='codex'?'chatgpt':'workbuddy-desktop'); await checkAgentVersions(); await refresh(); } catch(error){toast(error.message);} return; }
  const choice = activeChoice();
  if (!choice || !ui.status?.ready || ui.applying) return;
  const model = defaultSetupModel(setupModels(choice));
  try {
    ui.agentInstall = await request('/runtime/agents/install', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ agent: id, provider: choice.id, model }) });
    render(); refresh();
  } catch (error) { toast(error.message); }
}

function connectionContent() {
  const connection = ui.status?.connection || {};
  const account = ui.status?.account || {};
  const disabled = ui.accountBusy || ui.applying || account.pending;
  const loginDisabled = disabled || !ui.status?.desktop ? 'disabled' : '';
  const site = account.site === 'https://acu.best' ? 'acu.best' : 'acucompute.com';
  return `<div class="login-options"><span class="field-label">登录站点</span><strong class="login-site">${site}</strong><div class="login-actions"><button type="button" class="button secondary" data-action="${account.loggedIn ? 'account-switch' : 'account-login'}" ${loginDisabled}>${account.loggedIn ? '切换登录' : '登录 ACU'}</button>${account.loggedIn ? `<button type="button" class="button secondary login-logout" data-action="account-logout" ${loginDisabled}>退出登录</button>` : ''}<button type="button" class="text-button" data-action="account-register" ${loginDisabled}>注册账号</button></div></div>
    ${account.loggedIn && !(account.keys || []).some(key => key.available) ? '<p class="connection-hint">账号暂无可用 Key，可以在官网创建后重新连接，或填写已有 Key。</p>' : ''}
    <form class="manual-connect" data-connection-form><label class="field-label" for="acu-key">ACU API Key</label><div class="key-picker"><input id="acu-key" name="key" type="password" autocomplete="off" placeholder="粘贴已有 Key" required ${disabled ? 'disabled' : ''}><button type="submit" class="button secondary" ${disabled || !ui.status?.ready ? 'disabled' : ''}>${ui.accountBusy ? '正在连接…' : '连接'}</button></div><details class="base-options"><summary>API 地址</summary><label class="field-label" for="acu-base">Base URL</label><input id="acu-base" name="base" type="url" value="${escapeHTML(connection.base || 'https://acu.best/v1')}" required ${disabled ? 'disabled' : ''}></details></form>
    <button class="text-button advanced-connection" data-action="native-providers" ${!ui.status?.ready || disabled ? 'disabled' : ''}>管理已保存的 Key 与模型来源 ${icon('arrow')}</button>`;
}

function modelFacts(agent) {
  const choices = ui.status?.connection?.choices || [];
  const catalog = agent.catalog;
  const models = catalog?.models || [];
  const isACU = reference => choices.some(choice => reference?.startsWith(choice.id + '/'));
  const acu = models.filter(model => isACU(model.id) && !model.own);
  const current = (agent.modelOptions || []).find(option => option.value === agent.model);
  const roles = agent.roles || (agent.model ? [{ key: 'model', value: agent.model, ref: current?.ref, name: current?.label, group: current?.group }] : []);
  const routeName = reference => {
    if (!reference) return '沿用当前来源';
    const choice = choices.find(item => reference.startsWith(item.id + '/'));
    if (choice) return choice.name || 'ACU';
    const group = (ui.status?.routingGroups || []).find(item => item.ref === reference);
    if (group || isRoutingGroup({ id: reference })) return '高级配置';
    return models.find(item => item.id === reference)?.group || '其他来源';
  };
  const label = role => ({ model: '默认模型', small: '快速任务', opus: 'Opus', sonnet: 'Sonnet', haiku: 'Haiku', fable: 'Fable', subagent: '子任务模型', subagent_model: '子任务模型', memories: '记忆任务' })[role.key] || role.key;
  const roleRows = roles.map(role => ({ key: role.key, value: role.value, name: role.name, label: label(role), model: role.name || role.ref?.split('/').slice(1).join('/') || role.value, destination: role.group && !role.ref ? role.group : routeName(role.ref), ref: role.ref }));
  const configured = agent.connected && !agent.needsRepair;
  const enabled = acu.filter(model => !modelIsHidden(agent, model));
  const recommendationRank = model => {const index=recommendedACUModels.indexOf(model.id.split('/').slice(1).join('/'));return index<0?999:index;};
  const top = [...enabled].sort((left, right) => recommendationRank(left)-recommendationRank(right)).slice(0, 3);
  const nativeEntries = [...new Map((agent.modelOptions || []).filter(option => !option.ref && option.value).map(option => [option.value, { id: option.value, name: option.label || option.value, group: `${agent.name} 原生`, own: true, nativeOption: true, inUse: option.value === agent.model }])).values()];
  return { catalog, roleRows, configured, top, nativeEntries, routeName };
}

function modelIsHidden(agent, model) {
  return Boolean(model.hidden || model.off || (model.own && agent.catalog?.ownHidden));
}

function isRoutingGroup(model) {
  const ref = model.ref || model.id || model.value || '';
  return model.group === 'Routing groups' || ref.startsWith('auto/') || (ui.status?.routingGroups || []).some(group => group.ref === ref);
}

function agentPickerOption(option, agent, current) {
  const ref = option.ref || option.value || '';
  const routing = isRoutingGroup(option);
  const source = routing ? undefined : acuModelSource(ref);
  const suffix = routing ? '当前高级配置' : source ? source.name || 'ACU' : !option.ref ? `${agent.name} 原生` : option.group;
  const label = kernelText(option.label || option.value || '默认');
  const labelSuffix = suffix ? ` · ${kernelText(suffix)}` : '';
  const text = label.endsWith(labelSuffix) || source && nativeACUPriceTail.test(label) ? label : label + labelSuffix;
  return pickerPriceOption(option.value, text, option.value === current, ui.workbenchPrices, source ? ref.slice(source.id.length + 1) : '');
}

function modelOptionGroup(option, agent) {
  if (isRoutingGroup(option)) return '高级配置';
  const ref = option.ref || option.id || option.value || '';
  const source = acuModelSource(ref);
  if (source) {
    const model = ref.slice(source.id.length + 1);
    if (recommendedModels(source).includes(model)) return '推荐模型 · ACU';
    return '其他可选 · ACU';
  }
  if (!option.ref) return `${agent.name} 原生`;
  return '其他来源';
}

function agentModelSelect(agent, role = null) {
  const current = role?.value || agent.model;
  const field = role?.key || 'model';
  let options = [...(agent.modelOptions || [])];
  if (!options.length && agent.catalog?.models?.length) options.push(...agent.catalog.models.filter(model => !model.own).map(model => ({ value: model.id, label: model.name || model.id, ref: model.id, group: model.group })));
  if (current && !options.some(option => option.value === current)) options.unshift({ value: current, label: role?.name || current, ref: role?.ref, group: role?.group });
  // Keep the workbench focused on native and direct provider choices; preserve an already-selected route.
  options = options.filter(option => {
    if (option.value === current) return true;
    if (isRoutingGroup(option)) return false;
    const model = agent.catalog?.models?.find(model => model.id === (option.ref || option.value));
    return !model || !modelIsHidden(agent, model);
  });
  const groupRank = { '推荐模型 · ACU': 0, '其他可选 · ACU': 1, [`${agent.name} 原生`]: 2, '其他来源': 3, '高级配置': 4 };
  options.sort((left, right) => {
    const leftGroup = modelOptionGroup(left, agent);
    const rightGroup = modelOptionGroup(right, agent);
    if (leftGroup !== rightGroup) return (groupRank[leftGroup] ?? 9) - (groupRank[rightGroup] ?? 9);
    const leftRef = left.ref || left.value || '';
    const rightRef = right.ref || right.value || '';
    const leftModel = leftRef.includes('/') ? leftRef.split('/').slice(1).join('/') : leftRef;
    const rightModel = rightRef.includes('/') ? rightRef.split('/').slice(1).join('/') : rightRef;
    return String(left.label || leftModel).localeCompare(String(right.label || rightModel));
  });
  const optionHTML = group => options.filter(option => modelOptionGroup(option, agent) === group).map(option => agentPickerOption(option, agent, current)).join('');
  const groups = Object.keys(groupRank).map(group => {
    const content = optionHTML(group);
    return content ? `<optgroup label="${escapeHTML(group)}">${content}</optgroup>` : '';
  }).join('');
  const disabled = !ui.status?.ready || !agent.detected || ui.applying || ui.accountBusy;
  const roleAttribute = role ? ` data-agent-role="${escapeHTML(field)}"` : '';
  const inputID = role ? `agent-${field}-${agent.id}` : `agent-model-${agent.id}`;
  return `<select id="${inputID}" data-agent-model="${agent.id}"${roleAttribute} aria-label="${escapeHTML(agent.name)} ${escapeHTML(role?.label || '默认模型')}" ${disabled ? 'disabled' : ''}>${groups}</select>`;
}

function inventoryChoice(agent, model) {
  return !isRoutingGroup(model);
}
function modelFlow(agent, compact = false, inventory = null, summary = false) {
  const facts = modelFacts(agent);
  const entries = [];
  const add = (key, kind, name, target, badge, detail = '', muted = false, control = '', trailing = '', subtitle = '', keywords = '', nameHTML = escapeHTML(name)) => {
    const search = [name, target, badge, detail, keywords].join(' ').toLocaleLowerCase();
    const hidden = !compact && ui.inventoryQuery && !search.includes(ui.inventoryQuery.trim().toLocaleLowerCase());
    const mark = kind === 'route' ? icon('link') : kind === 'add' ? '+' : icon('shield');
    const line = `<span class="flow-mark ${kind}" aria-label="${kind === 'route' ? '路由' : kind === 'add' ? '新增' : '保留'}">${mark}</span><span class="flow-path"><span class="flow-name" title="${escapeHTML(name)}">${nameHTML}${subtitle ? `<small class="flow-provider">${escapeHTML(subtitle)}</small>` : ''}</span>${control ? `<span class="flow-arrow" aria-hidden="true">→</span>${control}` : target ? `<span class="flow-arrow" aria-hidden="true">→</span><strong title="${escapeHTML(target)}">${escapeHTML(target)}</strong>` : ''}</span>${badge ? `<span class="flow-badge">${escapeHTML(badge)}</span>` : ''}${trailing}`;
    entries.push(`<li class="flow-row ${muted ? 'is-muted' : ''}" data-flow-search="${escapeHTML(search)}" ${hidden ? 'hidden' : ''}>${!compact && detail && inventory?.tab !== 'order' ? `<details data-flow-key="${escapeHTML(key)}"><summary class="flow-line">${line}${icon('chevron', 'flow-chevron')}</summary><div class="flow-detail">${escapeHTML(detail)}</div></details>` : `<div class="flow-line">${line}</div>`}</li>`);
  };
  if ((!inventory || inventory.tab !== 'order') && facts.configured && agent.id !== 'workbuddy') {
    const roles = compact ? facts.roleRows.slice(0, 2) : facts.roleRows;
    const hasModelChoices = agent.modelOptions?.length || agent.catalog?.models?.length;
    roles.forEach(role => add('role:' + role.label, 'route', role.label, role.model, role.ref ? facts.routeName(role.ref) : '原来源', '', false, compact && ['默认模型', '子任务模型'].includes(role.label) && hasModelChoices ? agentModelSelect(agent, role) : ''));
    if (compact && !roles.some(role => role.label === '默认模型') && hasModelChoices) add('role:default', 'route', '默认模型', '', '', '', false, agentModelSelect(agent));
  }
  const previewed = new Set(facts.configured && agent.id !== 'workbuddy' ? facts.roleRows.slice(0, 2).map(role => role.ref) : []);
  const catalogModels = (facts.catalog?.models || []).filter(model => inventoryChoice(agent, model));
  const catalogIDs = new Set(catalogModels.map(model => model.id));
  const fallbackNative = facts.nativeEntries.filter(model => !catalogIDs.has(model.id));
  const recommended = model => !model.own && modelOptionGroup(model, agent) === '推荐模型 · ACU';
  const models = compact ? [...facts.top.filter(model => !previewed.has(model.id)), ...fallbackNative.filter(model => !modelIsHidden(agent, model)).slice(0, 1)] : inventory?.tab === 'order' ? catalogModels.filter(model => !modelIsHidden(agent, model)) : [...catalogModels, ...fallbackNative].sort((a, b) => Number(recommended(b)) - Number(recommended(a)) || (a.name || a.id).localeCompare(b.name || b.id) || a.id.localeCompare(b.id));
  if (summary) models.length = 0;
  let lastSection;
  models.forEach(model => {
    if (!inventoryChoice(agent, model) || inventory?.tab === 'shown' && modelIsHidden(agent, model)) return;
    if (inventory && inventory.tab !== 'order') {
      const section = recommended(model) ? '推荐模型' : '其他可选';
      if (section !== lastSection) entries.push(`<li class="model-list-section" data-inventory-section>${section}</li>`);
      lastSection = section;
    }
    const group = (ui.status?.routingGroups || []).find(item => item.ref === model.id);
    const source = group ? '自动路由' : facts.routeName(model.id);
    const hidden = modelIsHidden(agent, model);
    const mode = hidden ? '已隐藏' : model.own ? '原生' : agent.needsRepair ? '待核对' : !agent.connected ? '可添加' : source;
    const detail = [group?.members?.length ? `候选来源：${group.members.map(member => member.split('/')[0]).filter((value, index, all) => all.indexOf(value) === index).join('、')}` : '', group?.patterns?.length ? `适用模型：${group.patterns.join('、')}` : ''].filter(Boolean).join(' · ');
    const provider = !model.own && !group && model.id.includes('/') ? model.id.split('/')[0] : '';
    const visibility = inventory && inventory.tab !== 'order' && model.inUse ? '<span class="model-in-use" title="请先切换默认模型或子任务模型，再隐藏此模型">使用中 · 保留显示</span>' : inventory && inventory.tab !== 'order' ? `<button type="button" class="model-visibility ${hidden ? '' : 'is-on'}" data-model-visibility data-agent-id="${escapeHTML(agent.id)}" data-model-id="${escapeHTML(model.id)}" role="switch" aria-checked="${!hidden}" ${model.nativeOption || ui.inventorySaving ? 'disabled' : ''} title="${escapeHTML(model.nativeOption ? '原生模型由上方开关控制' : hidden ? '显示此模型' : '隐藏此模型')}"><span aria-hidden="true"></span><span class="sr-only">${hidden ? '隐藏' : '显示'}</span></button>` : '';
    const order = inventory?.tab === 'order' ? `<span class="model-order-actions"><button type="button" data-model-move="up" data-agent-id="${escapeHTML(agent.id)}" data-model-id="${escapeHTML(model.id)}" ${models.indexOf(model) === 0 || ui.inventorySaving ? 'disabled' : ''} aria-label="上移">↑</button><button type="button" data-model-move="down" data-agent-id="${escapeHTML(agent.id)}" data-model-id="${escapeHTML(model.id)}" ${models.indexOf(model) === models.length - 1 || ui.inventorySaving ? 'disabled' : ''} aria-label="下移">↓</button></span>` : '';
    add('model:' + model.id, model.own ? 'native' : 'add', model.name || model.id, '', mode, detail, hidden, '', visibility || order, provider, '', catalogPriceLabel(model, ui.workbenchPrices));
  });
  if ((!inventory || inventory.tab !== 'order') && facts.configured && agent.id === 'workbuddy') {
    add('native:workbuddy', 'native', 'WorkBuddy 原生模型', '', '保留');
  } else if ((!inventory || inventory.tab !== 'order') && !agent.connected && agent.detected) {
    add('native:unchanged', 'native', '当前配置', '', '未改动');
  } else if ((!inventory || inventory.tab !== 'order') && compact && facts.configured) {
    if (!facts.nativeEntries.length) facts.catalog?.models.filter(model => model.own && !model.hidden).slice(0, 1).forEach(model => add('native:' + model.id, 'native', model.name || model.id, '', '原生'));
  }
  return `<ul class="model-flow ${compact ? 'compact-flow' : ''}">${entries.join('')}</ul>`;
}

function agentModelSummary(agent, advanced = '') {
  const catalog = agent.catalog;
  const models = (catalog?.models || []).filter(model => inventoryChoice(agent, model));
  const facts = modelFacts(agent);
  const allModels = [...models, ...facts.nativeEntries.filter(model => !models.some(current => current.id === model.id))];
  const shown = allModels.filter(model => !modelIsHidden(agent, model));
  const visibilityCount = catalog ? `${shown.length}/${allModels.length}` : '';
  const acu = shown.filter(model => !model.own && model.id.startsWith('acu-runtime/')).length;
  const native = shown.filter(model => model.own).length || (agent.modelOptions || []).filter(option => !option.ref || option.ref.startsWith('native/')).length;
  const other = shown.filter(model => !model.own && !model.id.startsWith('acu-runtime/')).length;
  const exampleRanks = {
    codex: ['gpt-6.2-sol', 'gpt-6.2-astra', 'claude-fable-5-2', 'gpt-6.1-sol', 'gpt-6-astra', 'acu-auto'],
    claude: ['claude-fable-5-2', 'gpt-6.2-sol', 'gpt-6.2-astra', 'claude-opus-5-5', 'acu-auto'],
    workbuddy: ['gpt-6.2-sol', 'gpt-6.2-astra', 'claude-fable-5-2', 'gemini-4-hydrogen', 'gpt-6-luna', 'acu-auto'],
    hermes: ['gpt-6.2-sol', 'gpt-6.2-astra', 'claude-fable-5-2', 'gemini-4-hydrogen', 'deepseek-v4-pro', 'acu-auto'],
  };
  const rank = exampleRanks[agent.id] || ['acu-auto', 'gpt-6.2-sol', 'gpt-6.2-astra', 'gpt-6.1-sol', 'gpt-6-astra'];
  const exampleModels = shown.filter(model => !model.own && rank.includes(model.id.split('/').slice(1).join('/'))).sort((a, b) => rank.indexOf(a.id.split('/').slice(1).join('/')) - rank.indexOf(b.id.split('/').slice(1).join('/')));
  const examples = [...new Map(exampleModels.map(model => [model.id.split('/').slice(1).join('/'), model])).values()].slice(0, 3).map(model => `<span class="model-example">${catalogPriceLabel({ ...model, name: model.name || model.id.split('/').pop() }, ui.workbenchPrices)}</span>`).join('');
  const stateHint = !agent.connected ? '<span class="model-example muted">可添加</span>' : agent.needsRepair ? '<span class="model-example muted">待核对</span>' : '';
  const nativeHint = agent.id === 'workbuddy' ? '<span class="model-example muted">WorkBuddy 原生模型 · 保留</span>' : '';
  const hiddenCompatibility = shown.filter(model => !model.own).slice(0, 4).map(model => `<span class="sr-only">${escapeHTML(model.name || model.id)}</span>`).join('');
  const summary = catalog ? `<div class="model-counts">${acu ? `<span><strong>${acu}</strong> 个 ACU</span>` : ''}${native ? `<span><strong>${native}</strong> 个原生</span>` : ''}${other ? `<span><strong>${other}</strong> 个其他来源</span>` : ''}<span class="model-examples">${nativeHint}${stateHint}${examples}${hiddenCompatibility}</span></div>` : '';
  const modelTotal = visibilityCount;
  return `<section class="model-summary" aria-label="${escapeHTML(agent.name)} 模型清单"><div class="model-flow-compact-data">${modelFlow(agent, true, null, true)}</div>${summary}${!catalog && agent.detected ? `<p class="model-empty">${escapeHTML(agent.catalogError || '正在读取模型…')}</p>` : ''}<div class="model-summary-actions">${advanced}<button class="text-button model-list-link" data-action="model-inventory" data-agent-id="${agent.id}" ${!ui.status?.ready || !agent.detected ? 'disabled' : ''}><span>查看全部模型${modelTotal ? ` <span class="model-total">${modelTotal}</span>` : ''}</span>${icon('arrow')}</button></div></section>`;
}

function filterModelInventory() {
  const query = (ui.inventoryQuery || '').trim().toLocaleLowerCase();
  let count = 0;
  for (const row of overlay.querySelectorAll?.('[data-flow-search]') || []) {
    row.hidden = !row.dataset.flowSearch.includes(query);
    if (!row.hidden) count += 1;
  }
  for (const section of overlay.querySelectorAll?.('[data-inventory-section]') || []) {
    let row = section.nextElementSibling;
    while (row?.hasAttribute('data-flow-search') && row.hidden) row = row.nextElementSibling;
    section.hidden = !row?.hasAttribute('data-flow-search');
  }
  const empty = overlay.querySelector('[data-flow-empty]');
  if (empty) empty.hidden = count > 0 || !query;
}

function inventorySnapshot(agent) {
  return agent?.catalog ? JSON.parse(JSON.stringify(agent.catalog)) : null;
}

function inventoryAgent(id) {
  const agent = (ui.status?.agents || []).find(item => item.id === id);
  return ui.inventoryEditor?.id === id ? { ...agent, catalog: ui.inventoryEditor.catalog } : agent;
}

function inventoryDirty() {
  const editor = ui.inventoryEditor;
  const selection = catalog => JSON.stringify({ only: !!catalog.only, ownHidden: !!catalog.ownHidden, models: catalog.models.map(model => [model.id, !!model.hidden]) });
  return !!editor && selection(editor.catalog) !== selection(editor.before);
}

function inventoryOperations() {
  const editor = ui.inventoryEditor;
  if (!editor) return [];
  const operations = [];
  if (!!editor.catalog.only !== !!editor.before.only) operations.push({ only: !!editor.catalog.only });
  const visibility = catalog => JSON.stringify(catalog.models.map(model => [model.id, !!model.hidden]).sort((a, b) => a[0].localeCompare(b[0])));
  if (visibility(editor.catalog) !== visibility(editor.before)) operations.push(visibilityPayload(inventoryAgent(editor.id)));
  if (!!editor.catalog.ownHidden !== !!editor.before.ownHidden) operations.push({ ownHidden: !!editor.catalog.ownHidden });
  if (JSON.stringify(editor.catalog.models.map(model => model.id)) !== JSON.stringify(editor.before.models.map(model => model.id))) operations.push({ order: editor.catalog.models.filter(model => !modelIsHidden(inventoryAgent(editor.id), model)).map(model => model.id) });
  return operations;
}

async function saveInventoryDraft() {
  const editor = ui.inventoryEditor;
  if (!editor || !inventoryDirty() || ui.inventorySaving) return;
  ui.inventorySaving = true;
  editor.error = '';
  redrawInventory();
  try {
    const result = await request('/runtime/agents/models', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ agent: editor.id, operations: inventoryOperations(), expected: editor.before }) });
    if (!Array.isArray(result.models)) throw new Error('无法确认模型列表已保存，请重试');
    const agent = ui.status?.agents?.find(item => item.id === editor.id);
    if (agent) agent.catalog = result;
    editor.catalog = JSON.parse(JSON.stringify(result));
    editor.before = JSON.parse(JSON.stringify(result));
    toast('模型显示设置已保存');
  } catch (error) { editor.error = error.message; }
  finally { ui.inventorySaving = false; redrawInventory(); refresh(false, true); }
}

async function reenableWorkBuddyModels() {
  if (ui.inventory !== 'workbuddy' || ui.inventorySaving || inventoryDirty() || !ui.status?.desktop || !ui.status?.ready || !inventoryAgent('workbuddy')?.connected) return;
  ui.inventorySaving = true;
  ui.workBuddyRepairMessage = '正在检查本地禁用标记…';
  redrawInventory();
  try {
    const result = await request('/runtime/agents/workbuddy/reenable-models', { method: 'POST', timeout: 16000 });
    if (!Number.isInteger(result.changed) || result.changed < 0) throw new Error('无法确认本地配置结果');
    ui.workBuddyRepairMessage = result.changed
      ? `已清除 ${result.changed} 个本地禁用标记。重开 WorkBuddy 后仍置灰，可到普通首页新建任务对照；如有企业限制，请联系管理员。`
      : '未找到可清除的本地禁用标记，未修改配置。如果所有自定义模型都置灰，可到 WorkBuddy 普通首页新建任务对照；如有企业限制，请联系管理员。';
  } catch (error) { ui.workBuddyRepairMessage = error.message; }
  finally { ui.inventorySaving = false; redrawInventory(); }
}

function redrawInventory() {
  if (!ui.inventory) return;
  const body = overlay.querySelector?.('.recommendation-body');
  const scroll = body?.scrollTop || 0;
  const expanded = new Set([...(overlay.querySelectorAll?.('[data-flow-key][open]') || [])].map(detail => detail.dataset.flowKey));
  openModelInventory(ui.inventory);
  for (const detail of overlay.querySelectorAll?.('[data-flow-key]') || []) detail.open = expanded.has(detail.dataset.flowKey);
  const nextBody = overlay.querySelector?.('.recommendation-body');
  if (nextBody) nextBody.scrollTop = scroll;
}

function visibilityPayload(agent) {
  const models = agent.catalog?.models || [];
  const widen = models.filter(model => model.kept && !model.hidden).map(model => model.id);
  const payload = agent.catalog?.only ? { shown: models.filter(model => !model.hidden).map(model => model.id) }
    : { hidden: models.filter(model => model.hidden).map(model => model.id) };
  if (widen.length) payload.widen = widen;
  return payload;
}

function toggleModelVisibility(agentId, modelId) {
  const agent = inventoryAgent(agentId);
  const model = agent?.catalog?.models?.find(item => item.id === modelId);
  if (!agent?.catalog || !model || model.inUse || model.off || ui.inventorySaving) return;
  if (model.own && agent.catalog.ownHidden) {
    // The native master switch gates every own model. Preserve that effective
    // selection as per-model hides before revealing just the clicked entry.
    for (const entry of agent.catalog.models) if (entry.own && !entry.inUse) entry.hidden = true;
    agent.catalog.ownHidden = false;
    model.hidden = false;
  } else model.hidden = !model.hidden;
  redrawInventory();
}

function toggleInventoryFlag(agentId, flag) {
  const agent = inventoryAgent(agentId);
  if (!agent?.catalog || ui.inventorySaving) return;
  if (flag === 'only') agent.catalog.only = !agent.catalog.only;
  if (flag === 'own') agent.catalog.ownHidden = !agent.catalog.ownHidden;
  redrawInventory();
}

function bulkInventory(agentId, action) {
  const agent = inventoryAgent(agentId);
  const models = agent?.catalog?.models || [];
  if (!agent?.catalog || ui.inventorySaving) return;
  if (ui.inventoryBulk !== action) {
    ui.inventoryBulk = action;
    redrawInventory();
    return;
  }
  ui.inventoryBulk = null;
  for (const model of models) {
    if (model.inUse || model.own || isRoutingGroup(model)) continue;
    if (!model.off) model.hidden = action === 'hide';
  }
  redrawInventory();
}

function moveInventoryModel(agentId, modelId, direction) {
  const agent = inventoryAgent(agentId);
  const models = agent?.catalog?.models || [];
  const movable = model => !modelIsHidden(agent, model) && inventoryChoice(agent, model);
  const shown = models.filter(movable);
  const index = shown.findIndex(model => model.id === modelId);
  if (!agent?.catalog || index < 0 || ui.inventorySaving) return;
  const target = index + (direction === 'up' ? -1 : 1);
  if (target < 0 || target >= shown.length) return;
  [shown[index], shown[target]] = [shown[target], shown[index]];
  // Swap only ordinary model slots, retaining advanced entries and hidden entries in place.
  let position = 0;
  models.splice(0, models.length, ...models.map(model => movable(model) ? shown[position++] : model));
  redrawInventory();
}

function openModelInventory(id) {
  let agent = ui.status?.agents?.find(item => item.id === id);
  if (!agent || !ui.status?.ready) return;
  if (ui.inventoryEditor && !inventoryDirty() && !ui.inventorySaving && !agent.catalog) ui.inventoryEditor = null;
  if (ui.inventory !== id) { ui.inventoryQuery = ''; ui.inventoryTab = 'all'; ui.inventoryBulk = null; ui.inventoryEditor = null; ui.inventoryLeaving = false; ui.workBuddyRepairMessage = ''; }
  if (!ui.inventoryEditor && agent.catalog) ui.inventoryEditor = { id, before: inventorySnapshot(agent), catalog: inventorySnapshot(agent), error: '' };
  if (ui.inventoryEditor && !inventoryDirty() && !ui.inventorySaving && agent.catalog) {
    ui.inventoryEditor.before = inventorySnapshot(agent);
    ui.inventoryEditor.catalog = inventorySnapshot(agent);
  }
  agent = inventoryAgent(id);
  ui.inventory = id;
  const warning = agent.needsRepair ? 'ACU内核报告接入异常' : !agent.connected ? '接入后可添加以下模型' : '';
  const catalog = agent.catalog;
  const facts = modelFacts(agent);
  const models = (catalog?.models || []).filter(model => inventoryChoice(agent, model));
  const displayModels = [...models, ...facts.nativeEntries.filter(model => !models.some(current => current.id === model.id))];
  const shown = displayModels.filter(model => !modelIsHidden(agent, model)).length;
  const tab = ui.inventoryTab || 'all';
  const ownSwitch = (catalog?.own || facts.nativeEntries.length) ? `<div class="inventory-switch-row"><button type="button" class="model-visibility ${catalog?.ownHidden ? '' : 'is-on'}" data-inventory-flag="own" data-agent-id="${escapeHTML(agent.id)}" role="switch" aria-checked="${!catalog?.ownHidden}" ${ui.inventorySaving ? 'disabled' : ''}><span aria-hidden="true"></span></button><span><strong>显示 ${escapeHTML(agent.name)} 原生模型</strong><small>由应用当前登录方式提供</small></span></div>` : '';
  const onlySwitch = catalog ? `<div class="inventory-switch-row"><button type="button" class="model-visibility ${catalog.only ? 'is-on' : ''}" data-inventory-flag="only" data-agent-id="${escapeHTML(agent.id)}" role="switch" aria-checked="${!!catalog.only}" ${ui.inventorySaving ? 'disabled' : ''}><span aria-hidden="true"></span></button><span><strong>只显示我勾选的模型</strong><small>${catalog.only ? '新模型默认隐藏，勾选后才会出现' : '新模型默认显示'}</small></span></div>` : '';
  const tabs = catalog ? `<div class="inventory-toolbar"><div class="inventory-tabs" role="tablist" aria-label="模型视图"><button type="button" class="${tab === 'all' ? 'is-active' : ''}" data-inventory-tab="all" role="tab" aria-selected="${tab === 'all'}">全部</button><button type="button" class="${tab === 'shown' ? 'is-active' : ''}" data-inventory-tab="shown" role="tab" aria-selected="${tab === 'shown'}">已显示</button><button type="button" class="${tab === 'order' ? 'is-active' : ''}" data-inventory-tab="order" role="tab" aria-selected="${tab === 'order'}">排序</button></div><span class="inventory-count">${shown} / ${displayModels.length} 个模型已显示</span></div>` : '';
  const bulkLabel = action => ui.inventoryBulk === action ? (action === 'hide' ? '再次点击隐藏未使用' : '再次点击显示全部') : (action === 'hide' ? '隐藏未使用' : '显示全部');
  const workBuddyRepair = id === 'workbuddy' && agent.connected && ui.status.desktop ? `<div class="inventory-repair"><button type="button" class="text-button" data-workbuddy-reenable ${ui.inventorySaving || inventoryDirty() ? 'disabled' : ''} title="仅清除本机 ACU内核模型的禁用标记">重新启用自定义模型</button>${ui.workBuddyRepairMessage ? `<p role="status">${escapeHTML(ui.workBuddyRepairMessage)}</p>` : ''}</div>` : '';
  overlay.innerHTML = `<div class="scrim"><section class="modal inventory-modal" role="dialog" aria-modal="true" aria-labelledby="inventory-title"><div class="recommendation-header"><button class="icon-button modal-close" data-close aria-label="关闭">${icon('close')}</button><h2 id="inventory-title">${escapeHTML(agent.name)} · 模型</h2><p class="inventory-intro">在这里管理 Agent 模型列表；切换只影响显示，不改变模型路由。</p>${warning ? `<p class="inventory-warning">${warning}</p>` : ''}${ownSwitch}${onlySwitch}<input id="inventory-search" type="search" aria-label="搜索模型" placeholder="搜索模型" value="${escapeHTML(ui.inventoryQuery || '')}">${tabs}</div><div class="recommendation-body">${modelFlow(agent, false, { tab })}${!agent.catalog ? `<p class="model-empty" role="status">${escapeHTML(agent.catalogError || '正在读取模型…')}</p>` : ''}<p class="model-empty" data-flow-empty hidden>没有找到匹配的模型</p>${id === 'codex' && agent.loginMode === 'api' ? '<details class="inventory-note"><summary>原生模型说明</summary><p>Codex 原生模型由当前登录方式提供；API 接入时，具体可用模型以当前账号返回的列表为准。</p></details>' : ''}</div><div class="recommendation-footer"><div class="inventory-bulk-actions"><button type="button" class="text-button" data-inventory-bulk="hide" data-agent-id="${escapeHTML(agent.id)}" ${ui.inventorySaving ? 'disabled' : ''}>${bulkLabel('hide')}</button><span>·</span><button type="button" class="text-button" data-inventory-bulk="show" data-agent-id="${escapeHTML(agent.id)}" ${ui.inventorySaving ? 'disabled' : ''}>${bulkLabel('show')}</button></div><div class="modal-actions"><button class="button secondary" data-close>返回</button></div></div></section></div>`;
  document.body.classList.add('overlay-open');
  const footer = overlay.querySelector('.inventory-modal .modal-actions');
  overlay.querySelector('.inventory-modal .recommendation-header')?.insertAdjacentHTML?.('beforeend', workBuddyRepair);
  if (footer) footer.innerHTML = ui.inventoryLeaving
    ? '<button class="button secondary" data-inventory-stay>继续编辑</button><button class="button secondary" data-inventory-discard>放弃修改</button>'
    : `<button class="button secondary" data-close ${ui.inventorySaving ? 'disabled' : ''}>${inventoryDirty() ? '取消' : '返回'}</button><button class="button primary" data-inventory-save ${!inventoryDirty() || ui.inventorySaving ? 'disabled' : ''}>${ui.inventorySaving ? '保存中…' : '保存'}</button>`;
  if (ui.inventoryEditor?.error) {
    const error = document.createElement?.('p');
    if (error) { error.className = 'inventory-warning'; error.setAttribute('role', 'alert'); error.textContent = ui.inventoryEditor.error; overlay.querySelector('.recommendation-body')?.prepend(error); }
  }
  filterModelInventory();
}

function connectionWarning(agent) {
  const reason = {
    unwired: '模型配置与本机网关不一致。',
    replaced: '应用已更改所选模型。',
    unreachable: '应用无法连接到网关地址。',
    proxied: '代理阻止了应用连接本机网关。',
    outside: '外部设置改变了应用的请求路径。',
  };
  return 'ACU内核报告接入异常。' + (Object.hasOwn(reason, agent.driftKind) ? reason[agent.driftKind] : '');
}

function agentCard(agent) {
  const ready = ui.status?.ready;
  const options = agent.modelOptions || [];
  const selectedModel = options.find(option => option.value === agent.model);
  const inApp = agent.id === 'workbuddy';
  const routed = agent.connected && (selectedModel?.ref || agent.model === 'magpie');
  const acuRoute = routed && (ui.status?.connection?.choices || []).some(choice => selectedModel?.ref?.startsWith(choice.id + '/'));
  const state = !ready ? '上次检测' : !agent.detected ? '未检测到' : agent.needsRepair ? '配置有变化' : !agent.connected ? '原生配置' : inApp ? '模型列表已配置' : acuRoute ? '已接入 ACU' : routed ? '本机路由已配置' : selectedModel ? '原来源已选' : '已接入';
  const disabled = !ready || !agent.detected || ui.applying || ui.accountBusy;
  const route = !agent.detected ? '安装并打开一次应用后，重新检测。' : agent.needsRepair ? connectionWarning(agent) : !agent.connected ? '未接入 ACU · 保留应用当前设置' : inApp ? '已准备模型 · 在应用内选择通道' : acuRoute ? '所选默认模型 → ACU' : routed ? '所选默认模型 → 本机网关' : selectedModel ? '当前模型使用原生通道' : '已保存接入配置 · 在应用内选择';
  const routeButton = !agent.detected ? `<button class="route-toggle route-toggle-disabled" disabled title="等待检测此 Agent" aria-label="未检测到 Agent">${icon('link')}<span><strong>等待检测</strong><small>打开 Agent 后重新检测</small></span><span class="route-switch" aria-hidden="true"><span></span></span></button>` : agent.connected ? `<button class="route-toggle route-toggle-on" data-action="agent-toggle" data-agent-id="${agent.id}" aria-pressed="true" aria-label="${escapeHTML(state)}；点击关闭${inApp ? '附加模型列表' : '本地接入'}" title="点击关闭${inApp ? '附加模型列表' : '本地接入'}" ${disabled ? 'disabled' : ''}><span class="route-toggle-icon">${icon('check')}</span><span><strong>${inApp ? '附加模型已开启' : 'ACU 接入已开启'}</strong><small>点击关闭${inApp ? '并预览移除项' : '并还原原配置'}</small></span><span class="route-switch" aria-hidden="true"><span></span></span></button>` : `<button class="route-toggle route-toggle-off" data-action="agent-toggle" data-agent-id="${agent.id}" aria-pressed="false" aria-label="${escapeHTML(state)}；点击开启 ACU 接入" title="点击开启 ACU 接入" ${disabled || !activeChoice() ? 'disabled' : ''}><span class="route-toggle-icon">${icon('link')}</span><span><strong>ACU 接入未开启</strong><small>${!activeChoice() ? '先连接 ACU' : '点击查看推荐配置并开启'}</small></span><span class="route-switch" aria-hidden="true"><span></span></span></button>`;
  const hasLoginModes = agent.id === 'codex' && agent.loginOptions?.length > 0;
  const loginButton = hasLoginModes ? `<button class="button secondary advanced-link" data-action="login-mode" data-agent-id="${agent.id}" ${disabled ? 'disabled' : ''}>登录方式</button>` : '';
  const loginHint = ready && hasLoginModes && agent.needsRepair && !agent.driftKind ? `<p class="agent-route login-hint">可以尝试切换登录方式。<button type="button" class="text-button" data-action="login-mode" data-agent-id="${agent.id}" data-login-from="alert" ${disabled ? 'disabled' : ''}>切换登录方式</button></p>` : '';
  const restartNotice = ready && agent.id === 'workbuddy' && agent.restartRequired ? `<div class="agent-restart-notice"><span>重启后生效</span><button class="agent-restart-button" data-action="agent-restart" data-agent-id="${agent.id}">重启</button></div>` : '';
  const headerState = agent.connected && !agent.needsRepair ? `<div class="agent-header-actions">${restartNotice}</div>` : `<span class="agent-state ${ready && agent.connected && !agent.needsRepair ? 'route-on' : ''}">${state}</span>`;
  return `<article class="agent-card compact-card routing-card ${agent.connected ? 'is-configured' : ''}" data-agent="${agent.id}"><div class="agent-card-top"><div class="agent-identity"><span class="agent-monogram ${agent.id}" aria-hidden="true">${({ codex: 'C', claude: '✳', workbuddy: 'W', hermes: 'H' })[agent.id] || 'A'}</span><h3>${escapeHTML(agent.name)}</h3></div>${headerState}</div>${routeButton}
    ${ready && (!agent.detected || agent.needsRepair) ? `<p class="agent-route">${route}</p>` : ''}
    ${loginHint}${agentModelSummary(agent, agent.connected ? `<button class="button secondary advanced-link" data-action="agent" data-agent-id="${agent.id}" ${disabled ? 'disabled' : ''}>高级配置</button>${loginButton}` : '')}<div class="agent-routing-actions">${agentUpdateControl(agent.id)}${ready && agent.restartRequired && agent.id !== 'workbuddy' ? `<button class="agent-restart-button" data-action="agent-restart" data-agent-id="${agent.id}">重新打开 ${escapeHTML(agent.name)}</button>` : ''}</div></article>`;
}

function agentVersionLabel(id) { return id === 'chatgpt' ? 'ChatGPT 桌面端' : id === 'workbuddy-desktop' ? 'WorkBuddy 桌面端' : `${names[id] || id}${id === 'codex' ? ' CLI' : ''}`; }
function availableAgentUpdates() {
  return Object.entries(ui.agentVersions).filter(([id,info]) => (names[id] || id === 'workbuddy-desktop') && info.update && info.version && info.latest && (info.installed || ui.status?.agents?.some(agent => agent.id === id && agent.detected)));
}
function agentUpdateControl(id) {
  const ids = id === 'workbuddy' ? ['workbuddy','workbuddy-desktop'] : [id];
  return ids.map(key => {
    const info=ui.agentVersions[key],result=ui.agentUpdates[key];
    const install=ui.agentInstall;
    const desktopKey=install?.agent === 'codex' ? 'chatgpt' : 'workbuddy-desktop';
    if (install?.update && desktopKey === key && ['checking','waiting','downloading','installing','error'].includes(install.phase)) return desktopUpdateProgress(install);
    return `${info?.update && info.version && info.latest ? `<button class="text-button" data-action="update-agent" data-agent-id="${key}" ${ui.updatingAgents || ui.applying ? 'disabled' : ''}>更新 ${escapeHTML(agentVersionLabel(key))} · ${escapeHTML(info.version)} → ${escapeHTML(info.latest)}</button>` : info?.installed && info.version ? `<span class="agent-version">${escapeHTML(agentVersionLabel(key))} ${escapeHTML(info.version)}${info.latest && !info.update && !info.error ? ' · 已是最新' : ''}</span>` : ''}${info?.error ? `<span class="agent-update-result">${escapeHTML(info.error)}</span>` : ''}${result ? `<span class="agent-update-result" role="status">${escapeHTML(result)}</span>` : ''}`;
  }).join('');
}

function desktopUpdateProgress(install) {
  const name=install.agent === 'codex' ? 'ChatGPT' : 'WorkBuddy';
  const percent=install.total>0 ? Math.min(100,Math.round(install.downloaded/install.total*100)) : null;
  const stage=({checking:'检查中',waiting:'准备中',downloading:'下载中',installing:'安装中',error:'更新未完成'})[install.phase] || '更新中';
  return `<div class="desktop-update-progress" role="status"><strong>${name} · ${stage}${percent != null && install.phase === 'downloading' ? ` ${percent}%` : ''}</strong>${install.phase === 'downloading' ? `<progress aria-label="${name} 更新进度" max="100" ${percent != null ? `value="${percent}"` : ''}></progress>` : ''}${install.phase === 'error' ? `<p>${escapeHTML(install.message)}</p><button class="text-button" data-action="update-agent" data-agent-id="${install.agent === 'codex' ? 'chatgpt' : 'workbuddy-desktop'}" ${ui.updatingAgents ? 'disabled' : ''}>重试更新</button>` : install.phase === 'installing' && ui.status?.platform === 'windows' ? '<p>请完成 Windows 安装确认</p>' : ''}${['checking','waiting','downloading'].includes(install.phase) ? '<button class="text-button" data-action="cancel-agent-install">取消更新</button>' : ''}</div>`;
}

function runtimeRecovery(update, buttonClass) {
  if (ui.status?.platform !== 'darwin') return '';
  if (update.phase === 'manual') return `<button class="${buttonClass}" data-action="open-runtime-installer">打开安装包</button>`;
  if (update.phase === 'error') return `<a class="${buttonClass}" href="https://acu.best/api/acu-runtime/download/${ui.status.arch === 'amd64' ? 'mac-intel' : 'mac-arm'}" target="_blank" rel="noopener noreferrer">官网下载</a>`;
  return '';
}

function homeUpdates() {
  if (!ui.status?.desktop) return '';
  const update = ui.status.update || {};
  const available = availableAgentUpdates();
  const running = ui.runtimeUpdatePending || ui.updatingAgents || runtimeUpdateRunning(update) || (ui.agentInstall && !['complete', 'error'].includes(ui.agentInstall.phase));
  const runtimeLabel = ui.runtimeUpdatePending ? '正在提交 Runtime 更新请求…' : ({
    available: `ACU Runtime ${update.release?.version} 可更新（含配套内核）`,
    downloading: `正在下载 Runtime 更新${runtimeDownloadProgress(update)}`,
    restarting: '正在更新 Runtime 与内核…',
    error: update.message || '更新未完成，可重试',
    manual: update.message || '安装包已下载',
    checking: '正在检查 Runtime 更新…',
  })[update.phase] || '应用更新';
  const install=ui.agentInstall;
  const fallback=install?.update && install.agent !== 'codex' && !['complete'].includes(install.phase) && !ui.status?.agents?.some(agent=>agent.detected && agent.id===install.agent) ? desktopUpdateProgress(install) : '';
  return `<div class="home-update-bar" aria-label="应用更新"><span role="status">${escapeHTML(runtimeLabel)}${available.length ? ` · ${available.length} 项可更新` : ''}</span><div>${runtimeRecovery(update, 'text-button')}${update.phase === 'available' ? `<button class="text-button" data-action="install-update" ${running ? 'disabled' : ''}>更新 Runtime 与内核</button>` : ''}${available.length || update.phase === 'available' ? `<button class="text-button" data-action="update-all" ${running ? 'disabled' : ''}>全部更新</button>` : ''}<button class="text-button" data-action="check-all-updates" ${running ? 'disabled' : ''}>${running ? '正在处理…' : '检查更新'}</button></div>${ui.agentVersionError ? `<small>${escapeHTML(ui.agentVersionError)}</small>` : ''}${fallback}</div>`;
}

async function checkAgentVersions() {
  if (!ui.status?.ready || ui.agentVersionChecking || ui.updatingAgents) return;
  ui.agentVersionChecking = true;
  try {
    const result = await request('/runtime/agents/versions');
    for (const [id, previous] of Object.entries(ui.agentVersions)) {
      const current = result.agents?.[id];
      if (current?.error && !current.latest && previous.latest) {
        current.latest = previous.latest;
        current.update = previous.update && current.version === previous.version;
      }
    }
    ui.agentVersions = result.agents || {};
    for (const [id, info] of Object.entries(ui.agentVersions)) {
      if (info.installed && !info.update && !info.error && info.version && info.latest) delete ui.agentUpdates[id];
    }
    if (ui.agentInstall?.update && ui.agentInstall.phase === 'complete') {
      const id = ui.agentInstall.agent === 'codex' ? 'chatgpt' : 'workbuddy-desktop';
      const info = ui.agentVersions[id];
      if (info?.installed && !info.update && !info.error) ui.agentInstall = null;
    }
    ui.agentVersionsPending = !!result.pending;
    ui.agentVersionError = '';
  } catch (error) { ui.agentVersionError = 'Agent 更新检查暂不可用，可稍后重试'; }
  finally { ui.agentVersionChecking = false; ui.agentVersionChecked = Date.now(); render(); }
}

function maybeNotifyUpdate() {
  const update = ui.status?.update;
  if (update?.phase !== 'available' || !update.release || ui.notifiedUpdate === update.release.version || ui.frame || ui.setup || ui.inventory || ui.disconnect || ui.page === 'capabilities' || overlay.innerHTML || ui.applying || ui.accountBusy || ui.runtimeUpdatePending || ui.updatingAgents || (ui.agentInstall && !['complete', 'error'].includes(ui.agentInstall.phase))) return;
  ui.notifiedUpdate = update.release.version;
  installRuntimeUpdate();
}

function updateAgents(ids, includeRuntime = false) {
  const targets = availableAgentUpdates().filter(([id]) => ids.includes(id));
  if (ui.updatingAgents || ui.applying) return;
  if (!targets.length) { if (includeRuntime) installRuntimeUpdate(); return; }
  const runtime = includeRuntime && ui.status?.update?.phase === 'available';
  showModal(targets.length > 1 || runtime ? '更新所选应用' : `更新 ${escapeHTML(agentVersionLabel(targets[0][0]))}`, `<p>请先保存工作。将按应用原有安装方式更新，可能需要系统确认或重新打开应用。</p><ul>${targets.map(([id, info]) => `<li>${escapeHTML(agentVersionLabel(id))}：${escapeHTML(info.version || '当前版本')} → ${escapeHTML(info.latest)}</li>`).join('')}${runtime ? '<li>ACU Runtime 与配套内核，完成 Agent 更新后重启</li>' : ''}</ul>`, '确认更新', async () => {
    ui.updatingAgents = true;
    let failed = false;
    try {
      for (const [id] of targets) {
        ui.agentUpdates[id] = '正在更新…'; render();
        try {
          if (['chatgpt','workbuddy-desktop'].includes(id)) {
            const result = await updateDesktopAgent(id);
            ui.agentUpdates[id] = result.message || '安装流程已结束，正在核对版本…';
          } else {
            await requestKernel(`/kernel/api/agents/cli/${encodeURIComponent(id)}`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{}' });
            ui.agentUpdates[id] = '更新完成，请按应用提示重新打开';
          }
        } catch (error) { failed = true; ui.agentUpdates[id] = `更新失败：${error.message}`; }
      }
    } finally { ui.updatingAgents = false; await checkAgentVersions(); await refresh(); }
    // Keep failures visible instead of exiting before the user can read them.
    if (runtime && !failed) await submitRuntimeUpdate('install');
  });
}

async function setAgentModel(id, value, field = 'model') {
  if (ui.applying || ui.accountBusy || ui.busy || !ui.status?.ready) return;
  if (!names[id]) return;
  const agent = ui.status.agents?.find(current => current.id === id);
  const role = agent?.roles?.find(current => current.key === field);
  if ((field === 'model' ? agent?.model : role?.value) === value) return;
  ui.applying = true;
  ui.progress = '正在切换模型…';
  render();
  try {
    const result = await request('/api/set', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ agent: id, field, value }) });
    const updated = result.agents?.find(current => current.id === id);
    if (!updated?.fields?.some(current => current.key === field && current.value === value)) throw new Error('ACU内核尚未确认所选模型');
    toast(`${names[id]} ${field === 'model' ? '默认模型' : '子任务模型'}已保存；如有重启提示，请重新打开 Agent。`);
  } catch (error) { toast(error.message); }
  finally { ui.applying = false; await refresh(); }
}

function runtimeUpdateRunning(update) {
  return ['checking', 'downloading', 'restarting'].includes(update?.phase);
}

function runtimeDownloadProgress(update) {
  if (update.total > 0) return ` ${Math.round((update.downloaded || 0) / update.total * 100)}%`;
  if (update.downloaded > 0) return ` · 已下载 ${(update.downloaded / 1048576).toFixed(1)} MB`;
  return '…';
}

function renderRuntimeUpdate() {
  const settings = document.getElementById('settings-runtime-update');
  if (settings) settings.innerHTML = runtimeUpdateSettings();
  const home = document.getElementById('home-updates');
  if (home) home.innerHTML = homeUpdates();
}

function pollRuntimeUpdate() {
  if (ui.runtimeUpdatePolling || !runtimeUpdateRunning(ui.status?.update)) return;
  ui.runtimeUpdatePolling = true;
  const poll = async () => {
    try {
      const update = await request('/runtime/update', { timeout: 4000 });
      ui.status.update = update;
    } catch {
      setTimeout(poll, 1000);
      return;
    }
    renderRuntimeUpdate();
    if (runtimeUpdateRunning(ui.status.update)) {
      setTimeout(poll, 1000);
      return;
    }
    ui.runtimeUpdatePolling = false;
    maybeNotifyUpdate();
  };
  setTimeout(poll, 1000);
}

async function submitRuntimeUpdate(action) {
  if (ui.runtimeUpdatePending || runtimeUpdateRunning(ui.status?.update)) return;
  ui.runtimeUpdatePending = true;
  renderRuntimeUpdate();
  try {
    const update = await request(`/runtime/update/${action}`, { method: 'POST', timeout: 10000 });
    ui.status.update = update;
    pollRuntimeUpdate();
  } catch (error) {
    toast(error.message);
  } finally {
    ui.runtimeUpdatePending = false;
    renderRuntimeUpdate();
  }
}

function checkForUpdate() {
  if (!ui.status?.update?.supported || ui.applying) return;
  return submitRuntimeUpdate('check');
}

function installRuntimeUpdate() {
  const update = ui.status?.update;
  const release = update?.release;
  if (!release || update.phase !== 'available' || ui.applying || ui.accountBusy || ui.runtimeUpdatePending || ui.updatingAgents) return;
  const notes = escapeHTML(release.notes || '修复问题并更新兼容的内置内核。').replace(/\n/g, '<br>');
  showModal(`更新到 ACU Runtime ${escapeHTML(release.version)}`, `<p>将一并更新 Runtime 和随包提供的兼容内核。已保存的 Key、Agent 与本地配置会保留。</p><p>${notes}</p><p>更新完成后 Runtime 将自动重启，可能短暂中断正在处理的请求。</p>`, '立即更新', () => submitRuntimeUpdate('install'));
}

async function reopenAgent(id) {
  const agent = ui.status?.agents?.find(item => item.id === id);
  if (!agent || ui.applying || ui.accountBusy) return;
  ui.applying = true;
  render();
  try {
    await requestKernel(`/kernel/api/agents/restart/${encodeURIComponent(id)}`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{}' });
    // Magpie restarts the app-server asynchronously. Read the Runtime status
    // directly while waiting; refresh() intentionally ignores requests while
    // an apply operation is active.
    let latest = null;
    for (let attempt = 0; attempt < 8; attempt += 1) {
      await new Promise(resolve => setTimeout(resolve, attempt ? 750 : 350));
      latest = await request('/runtime/status');
      ui.status = latest;
      const current = latest.agents?.find(item => item.id === id);
      if (!current?.restartRequired) break;
    }
    const current = latest?.agents?.find(item => item.id === id);
    if (current?.restartRequired) throw new Error(`${agent.name} 尚未完成重启，请保存工作后手动重新打开`);
    toast(`${agent.name} 已重启`);
  } catch (error) {
    toast(error.message || `无法重启 ${agent.name}，请关闭后重新打开`);
  } finally {
    ui.applying = false;
    render();
  }
}

const networkEndpoints = [
  { base: 'https://acu.best', label: 'acu.best' },
  { base: 'https://console.acucompute.com', label: 'console.acucompute.com' },
];

function networkSettingsContent() {
  const view = ui.network;
  if (!ui.status?.ready) return '<div class="setting-row"><p>ACU 连接就绪后可查看网络设置。</p></div>';
  if (!view && !ui.networkError) return '<div class="setting-row"><p role="status">正在读取当前线路…</p></div>';
  const endpoint = networkEndpoints.find(item => item.base === view?.route?.base);
  const waiting = ui.networkSaving || view?.checking;
  const available = view?.managed && endpoint;
  const heading = available ? (view.mode === 'manual' ? '手动指定' : '自动选择') : (waiting ? '正在检查线路' : '连接设置');
  let line = '';
  if (available) line = `${endpoint.label} · ${view.route.proxy === 'direct' ? '直连' : '跟随全局网络'}`;
  else if (view && !waiting) line = '连接 ACU 后可在此选线。使用高级连接设置的线路由原设置管理。';
  const message = ui.networkError || (waiting ? (ui.networkSaving === 'manual' ? '正在验证线路…' : '正在比较可用线路…') : view?.message);
  const disabled = waiting || ui.networkLoading ? 'disabled' : '';
  const actions = available ? `<div class="network-setting-actions">
      ${view.mode !== 'manual' ? `<button type="button" id="acu-network-check" class="button secondary" data-action="network-check" ${disabled}>重新测速</button>` : ''}
      <button type="button" id="acu-network-edit" class="text-button" data-action="network-edit" aria-expanded="${Boolean(ui.networkDraft)}" aria-controls="acu-network-form" ${disabled}>连接选项</button>
    </div>` : ui.networkError ? `<button type="button" id="acu-network-reload" class="button secondary" data-action="network-reload" ${disabled}>重试</button>` : '';
  const draft = available && ui.networkDraft;
  return `<div class="setting-row network-setting-row"><div><strong>${heading}</strong>
      ${line ? `<p>${line}</p>` : ''}${message ? `<p role="status">${escapeHTML(message)}</p>` : ''}</div>${actions}</div>
    <form id="acu-network-form" class="network-setting-form" ${draft ? '' : 'hidden'}>${draft ? `
      <div class="network-setting-fields"><div><label for="acu-network-mode">连接方式</label><select id="acu-network-mode" name="mode" ${disabled}>
        <option value="auto" ${draft.mode === 'auto' ? 'selected' : ''}>自动选择（推荐）</option>
        <option value="manual" ${draft.mode === 'manual' ? 'selected' : ''}>手动指定</option>
      </select></div>
      ${draft.mode === 'manual' ? `<div><label for="acu-network-endpoint">入口</label><select id="acu-network-endpoint" name="base" ${disabled}>
        ${networkEndpoints.map(item => `<option value="${item.base}" ${draft.base === item.base ? 'selected' : ''}>${item.label}</option>`).join('')}
      </select></div>
      <div><label for="acu-network-proxy">代理方式</label><select id="acu-network-proxy" name="proxy" ${disabled}>
        <option value="direct" ${draft.proxy === 'direct' ? 'selected' : ''}>直连</option>
        <option value="" ${draft.proxy === '' ? 'selected' : ''}>跟随全局网络</option>
      </select></div>` : '<p>每次启动时在后台测速，选择当前网络下较快的线路。</p>'}</div>
      <div class="network-setting-actions"><button type="button" id="acu-network-cancel" class="text-button" data-action="network-cancel" ${disabled}>取消</button>
        <button type="submit" id="acu-network-save" class="button secondary" ${disabled}>保存</button></div>` : ''}</form>`;
}

function renderNetworkSettings() {
  const panel = document.getElementById('acu-network-settings');
  if (!panel) return;
  const active = document.activeElement;
  const focused = active && panel.contains(active) ? active.id : '';
  panel.innerHTML = networkSettingsContent();
  if (focused) document.getElementById(focused)?.focus({ preventScroll: true });
}

async function loadNetworkSettings() {
  if (ui.page !== 'settings' || !ui.status?.desktop || !ui.status?.ready || ui.networkLoading || ui.networkSaving) return;
  clearTimeout(loadNetworkSettings.timer);
  ui.networkLoading = true;
  ui.networkError = '';
  renderNetworkSettings();
  try {
    const view = await request('/runtime/network', { timeout: 16000 });
    // A busy response doesn't include a verified route. Keep the visible one.
    ui.network = view.checking && !view.managed ? { ...ui.network, checking: true } : view;
    if (view.checking && ui.page === 'settings') loadNetworkSettings.timer = setTimeout(loadNetworkSettings, 1000);
  } catch (error) {
    if (ui.network?.checking) ui.network = { ...ui.network, checking: false };
    ui.networkError = error.status === 503 ? '暂时无法读取线路，请稍后重试。' : error.message;
  } finally {
    ui.networkLoading = false;
    renderNetworkSettings();
  }
}

async function saveNetworkSettings(draft) {
  if (!ui.status?.ready || !ui.network?.managed || ui.network.checking || ui.networkSaving || ui.networkLoading) return;
  const { mode, base, proxy } = draft;
  ui.networkError = '';
  ui.networkSaving = mode;
  renderNetworkSettings();
  try {
    const payload = mode === 'manual' ? { mode, route: { base, proxy } } : { mode };
    const view = await request('/runtime/network', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(payload), timeout: 46000 });
    if (view.checking) {
      ui.network = { ...ui.network, checking: true };
      loadNetworkSettings.timer = setTimeout(loadNetworkSettings, 1000);
    } else {
      ui.network = view;
      ui.networkDraft = null;
    }
  } catch (error) {
    ui.networkError = error.message;
    if (error.status === 409) {
      ui.network = { ...ui.network, checking: true };
      loadNetworkSettings.timer = setTimeout(loadNetworkSettings, 1000);
    }
  } finally {
    ui.networkSaving = '';
    renderNetworkSettings();
  }
  if (!ui.networkError && !ui.networkDraft && ui.page === 'settings') document.getElementById('acu-network-edit')?.focus({ preventScroll: true });
}

function toggleNetworkOptions(open) {
  if (!ui.network?.managed || ui.network.checking || ui.networkSaving || ui.networkLoading) return;
  const view = ui.network;
  ui.networkDraft = open ? { mode: view.mode || 'auto', ...view.route } : null;
  ui.networkError = '';
  renderNetworkSettings();
  document.getElementById(open ? 'acu-network-mode' : 'acu-network-edit')?.focus({ preventScroll: true });
}

async function loadNativeGPTProxy(enabled) {
  if (!ui.status?.desktop || ui.nativeGPTProxyBusy || (typeof enabled === 'boolean' && !ui.nativeGPTProxy?.supported)) return;
  ui.nativeGPTProxyBusy = true;
  renderNativeGPTProxy();
  try {
    ui.nativeGPTProxy = await request('/runtime/native-gpt-proxy', typeof enabled === 'boolean'
      ? { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ enabled }), timeout: 24000 }
      : { timeout: 6000 });
  } catch (error) {
    ui.nativeGPTProxy = { ...ui.nativeGPTProxy, message: error.message };
  } finally {
    ui.nativeGPTProxyBusy = false;
    renderNativeGPTProxy();
  }
}

function nativeGPTProxySetting() {
  const view = ui.nativeGPTProxy;
  const message = ui.nativeGPTProxyBusy ? '正在处理…' : view?.message || (view?.enabled ? '已开启' : '');
  return `<div class="setting-row native-gpt-proxy-row"><div><label for="native-gpt-proxy"><strong>原生 GPT 兼容代理</strong></label><p id="native-gpt-proxy-status" role="status">${escapeHTML(message)}</p></div><div class="switch-row"><input type="checkbox" role="switch" id="native-gpt-proxy" aria-describedby="native-gpt-proxy-status" ${view?.enabled ? 'checked' : ''} ${ui.nativeGPTProxyBusy || !view?.supported || !ui.status?.ready ? 'disabled' : ''}></div></div>`;
}

function renderNativeGPTProxy() {
  const row = document.getElementById('native-gpt-proxy-setting');
  if (!row) return;
  const toggle = document.getElementById('native-gpt-proxy');
  const hadFocus = document.activeElement === toggle && toggle;
  row.innerHTML = nativeGPTProxySetting();
  if (hadFocus && !ui.nativeGPTProxyBusy) document.getElementById('native-gpt-proxy')?.focus();
}

function runtimeUpdateSettings() {
  const update = ui.status?.update || {};
  const busy = ui.runtimeUpdatePending || runtimeUpdateRunning(update) || ui.applying || ui.accountBusy;
  const updateLabel = ui.runtimeUpdatePending ? '正在提交更新请求…' : ({
    idle: `当前版本 ${update.current || ui.status?.version || ''}`,
    checking: '正在检查更新…',
    current: '已是最新版本',
    available: `发现 ACU Runtime ${update.release?.version || ''}`,
    downloading: `正在下载更新${runtimeDownloadProgress(update)}`,
    restarting: '正在更新并重新启动…',
    manual: update.message || '安装包已下载',
    error: update.message || '更新未完成',
  })[update.phase || 'idle'];
  return `<div class="setting-row"><div><strong>ACU Runtime ${escapeHTML(update.current || ui.status?.version || '')}</strong><p role="status">${escapeHTML(update.supported ? updateLabel : '此平台暂未提供应用内更新安装包')}${update.kernel ? ` · 内置内核 ${escapeHTML(update.kernel)}` : ''}</p>${update.phase === 'available' ? '<p>Runtime 与兼容内核将一起更新；本机 Key 和 Agent 配置会保留。</p>' : ''}</div><div class="update-actions">${runtimeRecovery(update, 'button secondary')}${update.phase === 'available' ? `<button class="button primary" data-action="install-update" ${busy || ui.updatingAgents ? 'disabled' : ''}>更新并重启</button>` : ''}<button class="button secondary" data-action="check-update" ${!update.supported || busy ? 'disabled' : ''}>${update.phase === 'checking' ? '检查中…' : '检查更新'}</button></div></div>`;
}

function settingsPage() {
  return `${header('', '设置', '按你的习惯使用 ACU。')}${kernelBanner()}${setupResults()}
    <section class="panel settings-panel"><h2>图片、视频与搜索</h2><div class="setting-row"><div><strong>常用能力</strong><p>为 Agent 准备识图、生图与搜索工具，随时更换对应模型。</p></div><button class="button secondary" data-action="capabilities" ${!ui.status?.ready || !activeChoice() ? 'disabled' : ''}>管理能力</button></div></section>
    ${ui.status?.desktop ? `<section class="panel settings-panel" aria-labelledby="acu-network-heading"><h2 id="acu-network-heading">网络</h2><div id="acu-network-settings">${networkSettingsContent()}</div><div id="native-gpt-proxy-setting">${nativeGPTProxySetting()}</div></section>` : ''}
    <section class="panel settings-panel"><h2>外观</h2><div class="setting-row"><div><strong>跟随系统</strong><p>自动适配浅色与深色模式。</p></div><span class="theme-readout"><span class="theme-swatch" aria-hidden="true"></span><span data-system-theme>跟随系统</span></span></div></section>
    <section class="panel settings-panel"><h2>窗口与托盘</h2><div class="setting-row"><div><strong>关闭窗口后继续运行</strong><p>点击托盘图标打开快捷面板，随时查看或调整 Agent。</p></div>${ui.status?.desktop ? '<button class="button secondary" data-action="show-panel">打开快捷面板</button>' : ''}</div></section>
    ${ui.status?.desktop ? `<section class="panel settings-panel"><h2>应用更新</h2><div id="settings-runtime-update">${runtimeUpdateSettings()}</div></section>` : ''}
    ${ui.status?.desktop ? `<section class="panel settings-panel"><h2>启动与后台运行</h2><div class="setting-row"><div><label for="startup-enabled"><strong>开机自启动</strong></label><p>登录系统后在后台启动 Runtime 与兼容内核，主窗口保持收起。</p>${ui.startup?.error ? `<p role="status">${escapeHTML(ui.startup.error)}</p>` : ''}</div><input type="checkbox" id="startup-enabled" aria-label="开机自启动" ${ui.startup?.enabled ? 'checked' : ''} ${!ui.startup?.supported || ui.startupSaving ? 'disabled' : ''}></div></section>` : ''}
    ${ui.status?.desktop ? '<div class="desktop-exit"><span>退出应用可能中断正在经 ACU 处理的请求。</span><button class="button secondary" data-action="quit">退出 ACU Runtime</button></div>' : ''}`;
}

function render() {
  if (ui.page !== 'overview' || ui.frame) ui.workbenchPrices = null;
  if (ui.page === 'conversation' && piChat) { piChat.render(); return; }
  if (ui.page === 'work-review' && workReview) { workReview.render(); return; }
  if (ui.page === 'preferences' && preferences) { preferences.render(); return; }
  if (ui.page === 'usage' && billing) { billing.render(); return; }
  if (ui.frame) return;
  if (ui.page === 'capabilities') { if (!document.getElementById('capability-page')) renderCapabilities(); return; }
  if (['agents', 'connection', 'tools'].includes(ui.page)) {
    ui.connectionOpen ||= ui.page === 'connection';
    ui.page = 'overview';
  }
  if (ui.page === 'overview' && ui.status?.connection?.choices?.length && !ui.workbenchPrices) {
    const snapshot = ui.workbenchPrices = {};
    loadPickerPrices(snapshot, () => ui.page === 'overview' && !ui.frame && ui.workbenchPrices === snapshot ? (ui.inventory ? [app, overlay] : [app]) : []);
  }
  if (ui.page === 'overview' && document.getElementById('home-workbench')) {
    const connection = document.getElementById('home-connection');
    const focusedID = document.activeElement?.id;
    if (connection) connection.innerHTML = compactConnection();
    document.getElementById('home-preparation').innerHTML = kernelBanner();
    const updates = document.getElementById('home-updates');
    if (updates) updates.innerHTML = homeUpdates();
    const workbench = document.getElementById('home-workbench');
    {
      const guideOpen = workbench.querySelector('.welcome-help')?.open;
      workbench.innerHTML = usageGuide() + agentsPage();
      const guide = workbench.querySelector('.welcome-help');
      if (guide && guideOpen) guide.open = true;
    }
    if (focusedID) document.getElementById(focusedID)?.focus({ preventScroll: true });
    const error = document.getElementById('home-error');
    if (error) { error.textContent = ui.error; error.hidden = !ui.error; }
    return;
  }
  const networkPanel = ui.page === 'settings' && document.getElementById('acu-network-settings');
  const active = document.activeElement;
  const focusedNetworkControl = active?.id && networkPanel && networkPanel.contains(active) ? active.id : '';
  queueMicrotask(() => window.dispatchEvent(new Event('acu:render')));
  app.innerHTML = `${navigation()}<div class="main-shell"><header class="topbar"><span>ACU Runtime <span class="top-divider">/</span> ${ui.page === 'settings' ? '设置' : '工作台'}</span><span class="top-status">${icon('shield')}本机配置</span></header><main class="content"><div id="home-error" role="alert" class="error-banner" ${ui.error ? '': 'hidden'}>${escapeHTML(ui.error)}</div>${ui.page === 'settings' ? settingsPage() : overviewPage()}</main></div>`;
  if (focusedNetworkControl) document.getElementById(focusedNetworkControl)?.focus({ preventScroll: true });
}

function closeOverlay() {
  if (ui.inventorySaving) return;
  if (ui.inventory && inventoryDirty() && !ui.inventoryDiscarding) { ui.inventoryLeaving = true; redrawInventory(); return; }
  if (ui.capabilities?.leavingBusy) return;
  if (ui.page !== 'capabilities') ui.capabilities = null;
  ui.capabilityNext = null;
  ui.inventory = null;
  ui.inventoryEditor = null;
  ui.inventoryLeaving = false;
  ui.inventoryQuery = '';
  ui.setup = null;
  ui.disconnect = null;
  ui.loginMode = null;
  overlay.innerHTML = '';
  document.body.classList.remove('overlay-open');
}

function setupToolsControl(setup) {
  return `<div class="setup-tools"><label class="switch-row"><span>同时配置图片、视频与搜索工具</span><input id="setup-tools" type="checkbox" ${setup.tools ? 'checked' : ''}></label><p>为所选应用添加 ACU 识图、生图和搜索工具。</p></div>`;
}

async function openCapabilities() {
  const choice = activeChoice();
  if (!ui.status?.ready || !choice || ui.applying) return;
  const current = { provider: choice.id, loading: true, draft: {}, error: '' };
  ui.capabilities = current;
  ui.page = 'capabilities'; ui.frame = null;
  ui.workbenchPrices = null;
  renderCapabilities();
  loadPickerPrices(current, () => ui.page === 'capabilities' && ui.capabilities === current ? [app] : []);
  try {
    current.view = await request(`/runtime/capabilities?provider=${encodeURIComponent(choice.id)}`);
  } catch (error) { current.error = error.message; }
  if (ui.capabilities !== current) return;
  current.loading = false;
  renderCapabilities();
  if (current.view) await refreshCapabilityModels();
}

async function refreshCapabilityModels() {
  const current = ui.capabilities;
  if (!current || current.refreshing || current.saving) return;
  current.refreshing = true;
  current.error = '';
  renderCapabilities();
  try {
    const view = await request('/runtime/capabilities/refresh', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ provider: current.provider }) });
    if (ui.capabilities !== current) return;
    // A later save may have changed picks while the catalog request ran.
    if (!current.saving) current.view = view;
  } catch (error) {
    if (ui.capabilities === current) current.error = error.message;
  } finally {
    current.refreshing = false;
    if (ui.capabilities === current) renderCapabilities();
  }
}

function capabilityAgentState(view, id) {
  const tools = view.tools.filter(tool => tool.agents?.includes(id));
  const count = ['acu-vision', 'acu-image', 'search'].filter(name => tools.some(tool => name === 'search' ? ['acu-search', 'acu-free-search'].includes(tool.name) : tool.name === name)).length;
  return { count, custom: tools.some(tool => tool.custom) };
}

function renderCapabilities() {
  const current = ui.capabilities;
  if (!current) return;
  const view = current.view;
  const select = (field, label, models) => {
    const value = current.draft[field] ?? view[field];
    const options = [...models];
    if (value && value !== 'off' && !options.some(model => model.id === value)) options.unshift({ id: value, name: `${value}（当前来源）` });
    const auto = view[{vision:'visionAuto',imageGen:'imageGenAuto',videoGen:'videoAuto'}[field]];
    const optionHTML = options.map(model => {
      const source = acuModelSource(model.id);
      const name = model.name || model.id;
      const sourceName = source?.name || 'ACU';
      return pickerPriceOption(model.id, name, value === model.id, current, source ? model.id.slice(source.id.length + 1) : '', name.endsWith(` · ${sourceName}`) ? '' : sourceName);
    }).join('');
    return `<label class="field-label" for="capability-${field}">${label}</label><select id="capability-${field}" data-capability="${field}" ${current.saving ? 'disabled' : ''}><option value="" ${!value ? 'selected' : ''}>自动选择${auto ? ' · '+escapeHTML(auto.split('/').slice(1).join('/')) : ''}</option>${optionHTML}${field !== 'videoGen' ? `<option value="off" ${value === 'off' ? 'selected' : ''}>关闭此补充能力</option>` : ''}</select>`;
  };
  const agents = (ui.status?.agents || []).filter(agent => agent.detected);

  const body = view ? `<section class="panel capability-model-panel"><h2>常用模型</h2><p class="capability-intro">选择识图和生图模型，各应用共用。</p><form data-capability-model-form><div class="capability-fields">${select('vision', '识图模型', view.visionModels)}${select('imageGen', '生图模型', view.imageModels)}</div><div class="capability-model-actions"><span role="status">${Object.keys(current.draft).length ? '有未保存的修改' : ''}</span><button type="submit" class="button primary" data-save-capabilities ${current.saving || !Object.keys(current.draft).length ? 'disabled' : ''}>${current.saving === 'models' ? '保存中…' : '保存模型设置'}</button></div></form></section><section class="panel capability-tools-panel"><div class="capability-list-heading"><h2>通用工具</h2></div><div class="capability-search-status"><strong>联网搜索</strong><span>${view.searchReady ? '使用已设置的搜索服务' : view.freeSearchConfigured ? '使用免费搜索' : '待配置'}</span></div>${agents.map(agent => {
    const state = capabilityAgentState(view, agent.id);
    const failure = current.toolFailures?.[agent.id];
    return `<div class="capability-agent-row"><div><strong>${escapeHTML(agent.name)}</strong><span class="capability-status ${!failure && state.count === 3 ? 'complete' : ''}" title="已接入表示工具配置已写入；实际使用取决于模型和应用权限。">${failure ? '需要处理' : state.count === 3 ? '已接入 ✓' : state.count ? '待补齐' : '待接入'}${state.custom ? ' · 自定义设置' : ''}</span>${failure ? `<span class="capability-tool-error">${escapeHTML(failure)}</span>` : ''}</div>${failure ? `<button class="text-button" data-configure-capabilities="${escapeHTML(agent.id)}" ${current.saving ? 'disabled' : ''}>重试</button>` : ''}</div>`;
  }).join('') || '<p>暂未检测到应用，安装后返回工作台重新检测。</p>'}<p class="capability-intro capability-help">首次配置或新增工具后，请重新打开对应应用。</p><div class="capability-check-actions"><span class="capability-intro">检查并补齐各应用的识图、生图和搜索工具，保留已有选择。</span><button class="button primary" data-configure-capabilities="check" ${current.saving || !agents.length ? 'disabled' : ''}>${current.saving === 'tools' ? '正在检查…' : '一键检查并补齐'}</button></div></section><section class="panel capability-advanced-panel"><h2>高级设置</h2><p>更多模型来源、搜索服务和工具权限设置。</p><div class="capability-advanced-actions"><button class="button secondary" data-capability-native="settings" ${current.saving ? 'disabled' : ''}>模型与搜索设置</button><button class="button secondary" data-capability-native="library" ${current.saving ? 'disabled' : ''}>工具与应用分配</button></div></section>` : `<section class="panel capability-model-panel"><p>${current.loading ? '正在读取配置…' : '配置暂未读取，请返回后重试。'}</p></section>`;
  const displayedBody = body.replace('<h2>常用模型</h2>', `<div class="capability-list-heading"><h2>常用模型</h2><button type="button" class="icon-button" data-refresh-capability-models title="刷新模型" aria-label="刷新模型" ${current.refreshing || current.saving ? 'disabled' : ''}>${icon('refresh', current.refreshing ? 'spinning' : '')}</button></div>`).replace('</div><div class="capability-model-actions">', `${view?.videoDefaultSupported ? select('videoGen', '默认视频模型', view.videoModels || []) : ''}</div><div class="capability-model-actions">`).replace('选择识图和生图模型，各应用共用。', '默认模型由各应用共用。').replace('<section class="panel capability-tools-panel">', `${view ? videoCapabilityPanel(view, current) : ''}<section class="panel capability-tools-panel">`);
  app.innerHTML = `${navigation()}<div class="main-shell"><header class="topbar"><button class="text-button" data-capability-back>← 返回工作台</button><span class="top-status">本机配置</span></header><main class="content capability-page" id="capability-page">${header('', '图片、视频与搜索', '常用模型、应用工具与高级设置，各自管理。')}${current.error ? `<p class="error-banner" role="alert">${escapeHTML(current.error)}</p>` : ''}${current.progress || current.toolSummary ? `<p class="capability-progress" role="status">${escapeHTML(current.progress || current.toolSummary)}</p>` : ''}${displayedBody}</main></div>`;
}

function videoCapabilityPanel(view, current) {
  const models = view.videoModels || [];
  const state = view.videoBlocked ? '生图已关闭，视频也已停用' : view.videoEnabled ? '已启用' : '未启用';
  const currentModel = view.videoGenMissing ? view.videoAuto : (view.videoGen || view.videoAuto);
  const readingEnabled = view.videoReadingEnabled !== false;
  const reading = `<section class="panel capability-video-reading-panel"><div class="capability-list-heading"><h2>视频读取</h2><label class="switch-row"><span>${current.saving === 'reading' ? '正在配置…' : readingEnabled ? '已启用' : '未启用'}</span><input type="checkbox" data-video-reading-enabled aria-label="启用视频读取" ${readingEnabled ? 'checked' : ''} ${current.saving ? 'disabled' : ''}></label></div><p class="capability-intro">MOV / MP4 · 画面与音频</p>${readingEnabled && !view.videoReadingReady ? '<p class="capability-caption">等待完成本机工具配置</p>' : ''}<button class="button secondary" data-configure-video-reading ${current.saving ? 'disabled' : ''}>${current.saving === 'reading' ? '正在配置…' : view.videoReadingReady ? '重新配置' : '一键配置'}</button></section>`;
  return reading + `<section class="panel capability-video-panel"><div class="capability-list-heading"><h2>视频生成</h2><label class="switch-row"><span>${state}</span><input type="checkbox" data-video-enabled aria-label="启用视频生成" ${view.videoEnabled ? 'checked' : ''} ${current.saving || view.videoBlocked ? 'disabled' : ''}></label></div>${view.videoError ? `<p class="capability-tool-error">${escapeHTML(view.videoError)}</p>` : ''}${currentModel ? `<p class="capability-intro">${view.videoGen && !view.videoGenMissing ? '默认模型' : '自动模型'} · ${escapeHTML(currentModel)}</p>` : ''}${view.videoGenMissing ? '<p class="capability-tool-error">已选视频模型暂不可用，当前使用自动模型。</p>' : ''}${!models.length && !view.videoError ? '<p class="capability-intro">当前来源暂无视频模型，请刷新模型。</p>' : ''}</section>`;
}

async function setVideoEnabled(input) {
  const current = ui.capabilities;
  if (!current || current.saving) return;
  current.saving = 'video'; current.error = ''; renderCapabilities();
  try {
    current.view = await request('/runtime/capabilities', { method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify({provider:current.provider,videoEnabled:input}) });
    toast('视频工具已保存，重新打开对应应用后生效');
  } catch (error) { current.error = error.message; }
  finally { current.saving = ''; if (ui.capabilities === current) renderCapabilities(); }
}

async function setVideoReadingEnabled(enabled) {
  const current = ui.capabilities;
  if (!current || current.saving) return;
  current.saving = 'reading'; current.error = ''; current.toolSummary = ''; renderCapabilities();
  try {
    const agents = (ui.status?.agents || []).filter(agent => agent.detected).map(agent => agent.id);
    current.view = await request('/runtime/capabilities', { method:'POST', headers:{'Content-Type':'application/json'},
      body:JSON.stringify({provider:current.provider,videoReadingOnly:true,videoReading:enabled,agents:enabled ? agents : []}) });
    current.toolSummary = enabled ? '视频读取已启用；重新打开对应应用后生效。' : '视频读取已停用。';
  } catch (error) { current.error = error.message; }
  finally { current.saving = ''; if (ui.capabilities === current) renderCapabilities(); }
}

function changeCapabilityModel(target) {
  const current = ui.capabilities;
  if (!current?.view || current.saving || !['vision', 'imageGen', 'videoGen'].includes(target.dataset?.capability)) return;
  const key = target.dataset.capability;
  if (target.value === current.view[key]) delete current.draft[key];
  else current.draft[key] = target.value;
  const save = app.querySelector('[data-save-capabilities]');
  if (save) save.disabled = current.refreshing || !Object.keys(current.draft).length;
  const status = app.querySelector('.capability-model-actions [role="status"]');
  if (status) status.textContent = Object.keys(current.draft).length ? '有未保存的修改' : '';
}

function leaveCapabilities(next) {
  const current = ui.capabilities;
  if (current?.saving || current?.leavingBusy) return;
  const leave = () => { ui.capabilities = null; ui.capabilityNext = null; closeOverlay(); next(); };
  if (!current || !Object.keys(current.draft).length) { leave(); return; }
  if (ui.capabilityNext) return;
  ui.capabilityNext = leave;
  overlay.innerHTML = `<div class="scrim"><section class="modal confirmation-modal" role="dialog" aria-modal="true" aria-labelledby="leave-title"><h2 id="leave-title">保存模型修改？</h2><div class="modal-body"><p>模型修改尚未保存。</p></div><div class="modal-actions"><button class="button secondary" data-capability-stay>继续编辑</button><button class="button secondary" data-capability-discard>放弃更改</button><button class="button primary" data-capability-save-leave>保存并继续</button></div></section></div>`;
  document.body.classList.add('overlay-open');
}

function returnFromCapabilities() {
  leaveCapabilities(() => { ui.page = 'overview'; ui.frame = null; app.innerHTML = ''; render(); refresh(false, true); });
}

function openCapabilityAdvanced(view) {
  leaveCapabilities(() => {
    ui.capabilityReturn = true;
    if (view === 'library') openNative('library');
    else openNative('settings', '', false, 'models');
  });
}

async function saveCapabilities() {
  const current = ui.capabilities;
  if (!current?.view || current.saving || current.refreshing || !Object.keys(current.draft).length) return;
  current.saving = 'models';
  current.error = '';
  renderCapabilities();
  try {
    const body = { provider: current.provider, modelsOnly: true, ...current.draft };
    current.view = await request('/runtime/capabilities', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
    current.draft = {};
    toast('模型设置已保存');
  } catch (error) { current.error = error.message; }
  finally { current.saving = false; if (ui.capabilities === current) renderCapabilities(); }
  return !Object.keys(current.draft).length;
}

async function configureCapabilities(target) {
  const current = ui.capabilities;
  if (!current?.view || current.saving || current.refreshing) return;
  const detected = (ui.status?.agents || []).filter(agent => agent.detected);
  const agents = target === 'check' ? detected : detected.filter(agent => agent.id === target && current.toolFailures?.[agent.id]);
  if (!agents.length) return;
  current.saving = 'tools'; current.error = ''; current.toolFailures ||= {};
  let completed = 0;
  for (const [index, agent] of agents.entries()) {
    current.progress = `正在配置 ${agent.name}（${index + 1}/${agents.length}）…`;
    renderCapabilities();
    try {
      current.view = await request('/runtime/capabilities', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ provider: current.provider, agents: [agent.id] }) });
      delete current.toolFailures[agent.id]; completed++;
    } catch (error) {
      current.toolFailures[agent.id] = error.message;
      try { current.view = await request(`/runtime/capabilities?provider=${encodeURIComponent(current.provider)}`); } catch { /* preserve last known state */ }
    }
  }
  current.saving = false; current.progress = '';
  current.toolSummary = completed === agents.length ? '检查完成，工具配置已补齐；新增工具后请重新打开应用。' : `已完成 ${completed}/${agents.length} 个应用，请重试下方需要处理的应用。`;
  if (ui.capabilities === current) renderCapabilities();
}

function disconnectLabel(id) {
  return id === 'workbuddy' ? '移除附加模型' : '关闭 ACU 接入';
}

function renderDisconnect() {
  const current = ui.disconnect;
  if (!current) return;
  const agent = (ui.status?.agents || []).find(item => item.id === current.agentId);
  const changes = current.preview?.changes || [];
  const previewLines = changes.flatMap(change => Array.isArray(change.lines) ? change.lines.map(line => ({ ...line, path: change.path })) : [change]);
  const preview = previewLines.length ? previewLines.slice(0, 36).map(line => `<li><span class="preview-op">${escapeHTML(line.op || '·')}</span><code>${escapeHTML(line.path ? `${line.path}: ` : '')}${escapeHTML(line.text || line.was || '')}</code></li>`).join('') : '<li class="preview-empty">将由内核还原此 Agent 之前保存的配置。</li>';
  const more = previewLines.length > 36 ? `<p class="preview-more">还有 ${previewLines.length - 36} 项变化，完整内容由内核确认。</p>` : '';
  const error = current.error ? `<div class="disconnect-error" role="alert">${escapeHTML(current.error)}<button class="text-button" data-retry-disconnect>重试</button></div>` : '';
  overlay.innerHTML = `<div class="scrim"><section class="modal disconnect-modal" role="dialog" aria-modal="true" aria-labelledby="disconnect-title"><button class="icon-button modal-close" data-close aria-label="关闭">${icon('close')}</button><div class="recommendation-kicker">${agent?.id === 'workbuddy' ? '模型列表' : '路由开关'}</div><h2 id="disconnect-title">${escapeHTML(agent?.name || names[current.agentId] || 'Agent')} ${disconnectLabel(current.agentId)}</h2><p class="disconnect-summary">${agent?.id === 'workbuddy' ? '移除本地接入管理的附加模型（含 ACU 与其他来源）；实际移除项以下方预览为准。WorkBuddy 内建模型仍在原应用管理。' : '关闭此 Agent 的 ACU 接入，并按内核预览还原接入前配置。ACU、其他 Agent 和 API Key 不受影响。'}</p>${error}<div class="disconnect-preview"><div class="preview-heading"><strong>将要还原的配置</strong>${current.loading ? '<span>读取中…</span>' : `<span>${previewLines.length} 项</span>`}</div><ul>${current.loading ? '<li class="preview-empty">正在读取内核还原预览…</li>' : preview}</ul>${more}</div><div class="modal-actions"><button class="button secondary" data-close>取消</button><button class="button primary danger-button" data-confirm-disconnect ${ui.applying ? 'disabled' : ''}>${disconnectLabel(current.agentId)} ${icon('arrow')}</button></div></section></div>`;
  document.body.classList.add('overlay-open');
}

// Display text for the kernel's Codex login modes. The kernel value is the
// identifier and always goes to /api/set unchanged; only the label and note are ours.
const loginModeText = {
  '': { label: 'ChatGPT', note: 'ACU内核的模型加入 Codex 自带模型；保持 ChatGPT 登录，账号额度用尽时由 ACU内核继续发送。' },
  chatgpt: { label: '始终 ChatGPT', note: '保持 ChatGPT，额度用尽时也不切换到 ACU内核；Codex 应用可能暂停发送，直到账号恢复，Codex CLI 仍经 ACU内核。' },
  api: { label: 'ACU内核 API', note: '由 ACU内核作为 Codex 的接入来源，只含 ACU内核的模型；账号有额度时 Codex 应用保留 ChatGPT 账号及其对话、项目和 Chrome 控制。' },
  gateway: { label: '始终 ACU内核', note: '由 ACU内核长期作为 Codex 的接入来源，只含其模型，额度上限或重置时不再切换；Codex 应用也经 ACU内核登录，没有其 ChatGPT 对话、项目和 Chrome 控制。' },
};
const loginModeLabel = option => loginModeText[option.value]?.label || kernelText(option.label || option.value || '默认');

function openLoginMode(agentId, fromAlert = false) {
  if (ui.applying || ui.accountBusy || !ui.status?.ready) return;
  const agent = (ui.status.agents || []).find(item => item.id === agentId);
  if (agentId !== 'codex' || !agent?.loginOptions?.length) return;
  ui.loginMode = { agentId, selected: typeof agent.loginMode === 'string' ? agent.loginMode : null, fromAlert, saving: false, error: '' };
  renderLoginMode();
}

function renderLoginMode() {
  const current = ui.loginMode;
  if (!current) return;
  const agent = (ui.status?.agents || []).find(item => item.id === current.agentId);
  // Only a value actually read back counts as current; a missing field marks nothing.
  const active = typeof agent?.loginMode === 'string' ? agent.loginMode : null;
  const options = (agent?.loginOptions || []).map(option => {
    const text = loginModeText[option.value];
    const chosen = option.value === current.selected;
    const tags = `${option.value === active ? '<span class="login-tag">当前</span>' : ''}${current.fromAlert && option.value === 'gateway' && option.value !== active ? '<span class="login-tag">可尝试</span>' : ''}`;
    return `<button type="button" class="login-option" role="radio" aria-checked="${chosen}" data-login-choice="${escapeHTML(option.value)}" ${current.saving ? 'disabled' : ''}><strong>${escapeHTML(loginModeLabel(option))}${tags}</strong>${text ? `<small>${escapeHTML(text.note)}</small>` : ''}</button>`;
  }).join('');
  const hint = current.fromAlert ? '<p class="disconnect-summary">ACU内核报告了接入异常。可以尝试换一种登录方式，由你选择并确认，不会自动更改。</p>' : '<p class="disconnect-summary">选择 Codex 的登录方式，确认后由 ACU内核写入并生效。其他设置不受影响。</p>';
  const error = current.error ? `<div class="disconnect-error" role="alert">${escapeHTML(current.error)}</div>` : '';
  overlay.innerHTML = `<div class="scrim"><section class="modal disconnect-modal login-modal" role="dialog" aria-modal="true" aria-labelledby="login-title"><button class="icon-button modal-close" data-close aria-label="关闭">${icon('close')}</button><div class="recommendation-kicker">Codex</div><h2 id="login-title">登录方式</h2>${hint}${error}<div class="login-options" role="radiogroup" aria-label="Codex 登录方式">${options}</div><div class="modal-actions"><button class="button secondary" data-close>取消</button><button class="button primary" data-confirm-login ${current.saving || current.selected === null || current.selected === active ? 'disabled' : ''}>${current.saving ? '正在切换…' : '确认切换'}</button></div></section></div>`;
  document.body.classList.add('overlay-open');
}

function chooseLoginMode(value) {
  const current = ui.loginMode;
  if (!current || current.saving) return;
  current.selected = value;
  current.error = '';
  renderLoginMode();
  overlay.querySelector?.('[data-login-choice][aria-checked="true"]')?.focus?.();
}

async function confirmLoginMode() {
  const current = ui.loginMode;
  if (!current || current.saving) return;
  const agent = (ui.status?.agents || []).find(item => item.id === current.agentId);
  const value = current.selected;
  const option = (agent?.loginOptions || []).find(item => item.value === value);
  if (value === null || !option || value === agent.loginMode) return;
  current.saving = true;
  current.error = '';
  renderLoginMode();
  try {
    const result = await request('/api/set', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ agent: current.agentId, field: 'login', value }) });
    const updated = result.agents?.find(item => item.id === current.agentId);
    if (!updated?.fields?.some(field => field.key === 'login' && field.value === value)) throw new Error('ACU内核尚未确认所选登录方式');
  } catch (error) {
    if (ui.loginMode === current) { current.saving = false; current.error = `切换未完成：${error.message}`; renderLoginMode(); }
    return;
  }
  if (ui.loginMode === current) closeOverlay();
  await refresh();
  // Success is confirmed only by the ready status actually reading the chosen value back.
  // A missing field is not an empty value: it confirms nothing.
  const readBack = ui.status?.ready ? ui.status.agents?.find(item => item.id === current.agentId)?.loginMode : undefined;
  if (typeof readBack !== 'string') toast('已提交，但就绪状态中没有回读到登录方式，无法确认已切换，请重新检测。');
  else if (readBack !== value) toast('已提交，但回读到的登录方式与所选不一致，请重新检测。');
  else toast(`${names[current.agentId]} 登录方式已切换为「${loginModeLabel(option)}」；如有重启提示，请重新打开 Codex。`);
}

async function openDisconnectDialog(agentId) {
  if (ui.applying || ui.accountBusy || !ui.status?.ready) return;
  const dialog = ui.disconnect = { agentId, loading: true, preview: null, error: '' };
  renderDisconnect();
  try {
    const preview = await request(`/kernel/api/agents/preview/${encodeURIComponent(agentId)}`);
    if (ui.disconnect !== dialog) return;
    if (preview.error) throw new Error(preview.error);
    ui.disconnect.preview = preview;
  } catch (error) {
    if (ui.disconnect !== dialog) return;
    ui.disconnect.error = `无法读取还原预览：${error.message}`;
  } finally {
    if (ui.disconnect === dialog) { ui.disconnect.loading = false; renderDisconnect(); }
  }
}

async function confirmDisconnect() {
  const current = ui.disconnect;
  if (!current || ui.applying) return;
  ui.applying = true;
  renderDisconnect();
  try {
    const result = await request(`/kernel/api/agents/disconnect/${encodeURIComponent(current.agentId)}`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{}' });
    const disconnected = Array.isArray(result.agents) ? result.agents.find(agent => agent.id === current.agentId) : null;
    if (!disconnected || disconnected.wired) throw new Error('内核未确认已关闭，请重新检测');
    closeOverlay();
    toast(`${names[current.agentId] || 'Agent'} 已${disconnectLabel(current.agentId)}`);
  } catch (error) {
    if (ui.disconnect === current) current.error = `操作未完成：${error.message}`;
  } finally { ui.applying = false; if (ui.disconnect) renderDisconnect(); await refresh(); }
}

function showModal(title, body, button, onConfirm) {
  overlay.innerHTML = `<div class="scrim"><section class="modal confirmation-modal" role="dialog" aria-modal="true" aria-labelledby="dialog-title"><button class="icon-button modal-close" data-close aria-label="关闭">${icon('close')}</button><div class="modal-glyph">${icon('shield')}</div><h2 id="dialog-title">${title}</h2><div class="modal-body">${body}</div><div class="modal-actions"><button class="button secondary" data-close>取消</button><button class="button primary" id="confirm-action">${button}</button></div></section></div>`;
  document.body.classList.add('overlay-open');
  document.getElementById('confirm-action').onclick = async () => { closeOverlay(); await onConfirm(); };
  overlay.querySelector('[data-close]').focus();
}

async function connectKernel() {
  if (ui.status?.starting || ui.status?.routePhase || ui.busy || ui.applying) return;
  ui.autoStarted = true;
  ui.busy = true;
  render();
  try {
    ui.status = await request('/runtime/kernel/start', { method: 'POST' });
    ui.error = ui.status.error || '';
  } catch (error) { ui.error = error.message; }
  finally {
    ui.busy = false;
    render();
    if (ui.status?.starting) refresh.timer = setTimeout(() => refresh(), 1000);
  }
}

function prepareRecommendedModels(provider, agents) {
  return request('/runtime/models/prepare', {method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({provider,agents})});
}

async function syncRecommendedCatalog(agentId, provider) {
  return request('/runtime/models/recommendations/sync', {method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({agent:agentId,provider,recommended:recommendedACUModels})});
}

async function ensureCodexSourceLabels() {
  const { agentSuffix, plainNames, plainOwnNames } = await request('/api/settings', { timeout: 5000 });
  const mode = agentSuffix?.codex;
  if (mode === 'on' || (!mode && !plainNames && !plainOwnNames)) return;
  await request('/api/settings/agent-suffix', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ agent: 'codex', mode: 'on' }), timeout: 5000 });
}

async function applyAgents() {
  if (ui.applying || ui.accountBusy || ui.busy || !ui.status?.ready) return;
  const choice = activeChoice();
  const agents = (ui.status?.agents || []).filter(agent => ui.selected?.has(agent.id) && agent.detected && names[agent.id]);
  if (!choice || !agents.length) { toast('请先选择 ACU 来源和应用'); return; }
  ui.setup = { provider: choice.id, model: defaultSetupModel(setupModels(choice)), auxiliary: false, tools: true, agents: new Set(agents.map(agent => agent.id)) };
  openSetup();
}

async function configureAgent(id) {
  if (ui.applying || ui.accountBusy || ui.busy || !ui.status?.ready) return;
  const agent = (ui.status?.agents || []).find(current => current.id === id);
  const choice = activeChoice();
  if (!agent?.detected || !choice) { toast('请先连接可用的 ACU Key'); return; }
  const recommendation = agentRecommendation(agent, choice);
  ui.setup = { mode: 'single', provider: choice.id, model: recommendation.recommendedModel, auxiliary: false, tools: true, agents: new Set([id]), agentId: id, loading: true };
  const setup = ui.setup;
  openSetup();
  try { setup.settings = await request('/api/settings'); }
  catch { setup.settings = null; }
  if (ui.setup !== setup) return;
  setup.loading = false;
  renderSetup();
}

function openSetup() {
  const setup = ui.setup;
  setup.prices = null;
  renderSetup();
  if (ui.setup === setup) loadPickerPrices(setup, () => ui.setup === setup ? [overlay] : []);
}

function renderSetup() {
  const setup = ui.setup;
  if (!setup) return;
  const choice = ui.status?.connection?.choices?.find(current => current.id === setup.provider);
  if (!choice) { closeOverlay(); toast('所选 Key 已删除，请重新选择'); return; }
  const agents = (ui.status.agents || []).filter(agent => agent.detected && names[agent.id]);
  if (setup.mode === 'single') {
    const agent = agents.find(current => current.id === setup.agentId) || (ui.status.agents || []).find(current => current.id === setup.agentId);
    const recommendation = agentRecommendation(agent, choice, setup.model, setup.settings);
    const currentModels = recommendation.nativeModels.length ? recommendation.nativeModels.map(escapeHTML).join('、') : '按应用当前登录方式与配置保留';
    const addedModels = recommendation.availableModels.length ? recommendation.availableModels.map(escapeHTML).join('、') : '此 Agent 暂无可选的 ACU 模型';
    const rows = recommendation.capabilities.map(row => [...row]);
    if (setup.tools) {
      rows[0][1] = `${setup.model} 的识图取决于模型能力；同时添加 ACU 内核识图 MCP，保留已选模型。`;
      rows[2][1] += ' 添加 ACU 内核搜索 MCP；未连接搜索来源时仍需配置。';
      rows[3][1] = rows[3][1].replace('本次不新增 MCP。', '同时添加 ACU 内核生图 MCP，首次使用推荐 ACU 生图模型。');
    }
    const capabilityRows = rows.map(([label, route, change]) => `<tr><th>${escapeHTML(label)}</th><td>${escapeHTML(route)}</td><td>${escapeHTML(change)}</td></tr>`).join('');
    const inApp = setup.agentId === 'workbuddy';
    const keep = agent.connected && !setup.explicitModel;
    const modelControl = inApp ? '<strong>在 WorkBuddy 任务内选择</strong>' : `<label class="field-label" for="setup-model">默认模型</label><select id="setup-model" ${!recommendation.availableModels.length ? 'disabled' : ''}>${agent.connected ? `<option value="" ${keep ? 'selected' : ''}>保留当前模型</option>` : ''}${!recommendation.availableModels.length && !agent.connected ? '<option>使用 ACU内核原生接入</option>' : setupModelOptions(choice, recommendation.availableModels, keep ? '' : setup.model)}</select>${keep ? '' : `<p>${escapeHTML(agent.name)} → ${escapeHTML(setup.model || '待选择')} → ACU</p>`}`;
    overlay.innerHTML = `<div class="scrim"><section class="modal setup-modal recommendation-modal" role="dialog" aria-modal="true" aria-labelledby="setup-title"><div class="recommendation-header"><button class="icon-button modal-close" data-close aria-label="关闭">${icon('close')}</button><div class="recommendation-kicker">推荐配置</div><h2 id="setup-title">${escapeHTML(agent.name)} 接入 ACU</h2><p class="setup-key-label">${escapeHTML(choice.name || 'ACU')} · ${escapeHTML(choice.masked || '已选 Key')}</p></div><div class="recommendation-body"><p class="recommendation-summary">${escapeHTML(recommendation.summary)}</p><div class="recommendation-route">${modelControl}</div><p class="recommendation-impact">${escapeHTML(recommendation.change)}</p><details class="recommendation-models"><summary>查看原有与 ACU 模型 · ${recommendation.availableModels.length} 个可选</summary><dl class="recommendation-list"><div><dt>原有模型</dt><dd>${currentModels}</dd></div><div><dt>ACU 模型</dt><dd>${addedModels}</dd></div><div><dt>保持不变</dt><dd>${escapeHTML(recommendation.retained)}</dd></div></dl></details><div class="recommendation-block"><h3>图片、视频与搜索</h3>${setupToolsControl(setup)}${setup.loading ? '<p class="capability-caption">正在读取现有配置…</p>' : ''}<table class="capability-table"><thead><tr><th>能力</th><th>处理方式 / 来源</th><th>配置状态</th></tr></thead><tbody>${capabilityRows}</tbody></table></div></div><div class="recommendation-footer"><div class="modal-actions"><button class="button secondary" data-close>取消</button><button class="button primary" data-confirm-setup >${inApp ? '同意并添加模型' : '同意并接入'} ${icon('arrow')}</button></div></div></section></div>`;
  } else {
    overlay.innerHTML = `<div class="scrim"><section class="modal setup-modal recommendation-modal" role="dialog" aria-modal="true" aria-labelledby="setup-title"><div class="recommendation-header"><button class="icon-button modal-close" data-close aria-label="关闭">${icon('close')}</button><h2 id="setup-title">一键配置</h2><p class="setup-key-label">${escapeHTML(choice.name || 'ACU')} · ${escapeHTML(choice.masked)}</p></div><div class="recommendation-body"><p class="recommendation-summary">为所选应用接入 ACU，配好图片、视频与搜索工具。</p><div class="setup-app-options">${agents.map(agent => `<label class="setup-app-option"><input type="checkbox" data-setup-agent="${agent.id}" ${setup.agents.has(agent.id) ? 'checked' : ''}><span>${escapeHTML(agent.name)}</span><small>${agent.connected ? '保留现有模型' : '首次接入'}</small></label>`).join('')}</div><details class="setup-adjustments"><summary>调整推荐模型与配置范围</summary><label class="field-label" for="setup-model">首次接入的主模型</label><select id="setup-model">${setupModels(choice).map(model => setupModelOption(choice, model, setup.model)).join('')}</select><label class="setup-app-option"><input id="setup-replace" type="checkbox" ${setup.replace ? 'checked' : ''}><span>同时替换已接入应用的主模型</span></label>${setupToolsControl(setup)}</details></div><div class="recommendation-footer"><div class="modal-actions"><button class="button secondary" data-close>取消</button><button class="button primary" data-confirm-setup ${!setup.agents.size ? 'disabled' : ''}>确认配置 ${setup.agents.size ? `(${setup.agents.size})` : ''}</button></div></div></section></div>`;
  }
  document.body.classList.add('overlay-open');
}

async function confirmSetup() {
  if (ui.applying || ui.accountBusy || !ui.status?.ready || !ui.setup || !ui.setup.agents.size) return;
  const setup = { ...ui.setup, agents: [...ui.setup.agents] };
  const status = ui.status;
  ui.lastSetup = setup;
  closeOverlay();
  ui.applying = true;
  ui.results = ui.results.filter(result => !setup.agents.includes(result.id) && result.id !== '推荐模型');
  ui.progress = '正在接入';
  ui.setupProgress = {id: '一键配置', message: '正在接入所选应用'};
  render();
  try {
    const connectedAgents = [];
    const roles = [];
    for (const [index, id] of setup.agents.entries()) {
      ui.progress = `配置中 ${index + 1}/${setup.agents.length}`;
      ui.setupProgress = {id, message: '正在配置接入'};
      render();
      try {
        const agent = status.agents?.find(agent => agent.id === id);
        const choice = status.connection?.choices?.find(item => item.id === setup.provider);
        const preserve = !setup.replace && !setup.explicitModel && agent?.connected;
        const available = agentRecommendation(agent, choice, setup.model);
        const requestedModel = preserve ? '' : available.model;
        const input = { agent: id, provider: setup.provider, model: requestedModel, auxiliary: false, ...(preserve ? { preserve: true } : {}) };
        await request('/runtime/agents/configure', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(input) });
        connectedAgents.push(id);
        if (setup.auxiliary && !preserve) roles.push({ ...input, auxiliary: true });
        ui.selected?.delete(id);
        ui.results.push({ id, ok: true, message: '已接入' });
      } catch (error) { ui.results.push({ id, ok: false, message: error.message }); }
    }
    const tools = setup.tools && connectedAgents.length ? beginToolPreparation(setup.provider, connectedAgents)
      .catch(error => { ui.results.push({ id: 'tools', ok: false, message: `模型接入已完成，工具需重试：${error.message}` }); }) : null;
    if (connectedAgents.length) {
      ui.setupProgress = {id: '推荐模型', message: '正在同步模型列表'};
      render();
      let prepared;
      try {
        prepared = await prepareRecommendedModels(setup.provider, connectedAgents);
        const pending = [
          ...(prepared.pending || []),
          ...(prepared.contextPending ? ['上下文建议'] : []),
          ...(prepared.transportPending ? ['流式连接设置'] : []),
        ];
        if (pending.length) ui.results.push({id: '推荐模型', ok: false, message: `已保留接入 · 待同步：${pending.join('、')}`});
      } catch (error) {
        ui.results.push({id: '推荐模型', ok: false, message: `推荐目录未刷新：${error.message}`});
      }
      for (const id of prepared ? connectedAgents : []) {
        const result = ui.results.find(item => item.id === id);
        try {
          const catalog = await syncRecommendedCatalog(id, setup.provider);
          if (!catalog?.models?.some(m => !m.hidden && !m.kept && !m.off && m.id.startsWith(setup.provider + '/'))) result.message += ' · 所选来源暂无可见模型';
        } catch (error) {
          result.message += ` · 推荐列表未同步：${error.message}`;
        }
        const agent = status.agents?.find(item => item.id === id);
        const prefix = setup.provider + '/';
        const current = agent?.modelOptions?.find(option => option.value === agent.model)?.ref || agent?.roles?.find(role => role.key === 'model')?.ref || agent?.model;
        const retired = current?.startsWith(prefix) ? current.slice(prefix.length) : '';
        if (agent?.connected && id !== 'workbuddy' && !setup.replace && !setup.explicitModel && prepared.dropped?.includes(retired)) {
          const replacement = successorACUModel({models:prepared.enabled}, retired);
          let message;
          try {
            if (!replacement) throw new Error('没有可用后继型号');
            await request('/runtime/agents/configure', {method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({agent:id,provider:setup.provider,model:replacement,unavailable:retired,expectedModel:agent.model})});
            message = ` · ${retired} 已从该 Key 下架，默认模型已切换为 ${replacement}`;
          } catch { message = ` · 默认模型 ${retired} 已从该 Key 下架，未能自动替换`; }
          result.message += message;
        }
      }
    }
    for (const input of roles) {
      try {
        const result = await request('/runtime/agents/configure-roles', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(input) });
        if (!result.auxiliaryPending) continue;
      } catch { /* Keep the completed connection and report the optional step. */ }
      ui.results.find(item => item.id === input.agent).message += ' · 部分辅助模型待同步';
    }
    if (tools) await tools;
    if (setup.provider === 'acu-runtime' && connectedAgents.includes('codex')) {
      void ensureCodexSourceLabels().catch(() => {});
    }
  } finally { ui.applying = false; ui.setupProgress = null; ui.progress = ''; render(); await refresh(); }
}

async function beginToolPreparation(provider, agents, videoOnly = false) {
  ui.toolRequest = {provider,agents,videoOnly};
  const choice=ui.status?.connection?.choices?.find(choice=>choice.id===provider);
  ui.autoVideoReading=JSON.stringify([provider,choice?.masked,agents]);
  ui.toolsPending = true;
  try {
    const result = await request('/runtime/capabilities/prepare',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(ui.toolRequest)});
    ui.toolTask = result.id;
    showToolPreparation(result);
  } catch(error) { ui.toolsPending = false; throw error; }
}

function showToolPreparation(result) {
  const pending = result.phase !== 'complete' && result.phase !== 'error';
  ui.toolsPending = pending;
  ui.results = [...ui.results.filter(item=>item.id!=='tools'),{id:'tools',pending,basicReady:result.basicReady,ok:result.phase==='complete',message:result.failure || result.message || '正在准备工具…'}];
  if (['overview','agents'].includes(ui.page)) render();
}

async function pollToolPreparation() {
  if (ui.toolPolling) return;
  ui.toolPolling = true;
  try {
    const result = await request('/runtime/capabilities/prepare');
    if (result.id === ui.toolTask) showToolPreparation(result);
  } catch { /* Keep the active task visible until its next status read. */ }
  finally { ui.toolPolling = false; }
}

async function startAccountLogin(register, switchAccount = false) {
  if (ui.applying || ui.accountBusy || (ui.status?.account?.pending && !ui.status?.account?.restoring) || !ui.status?.desktop) return;
  preferences?.beginLogin();
  const site = switchAccount && ui.status?.account?.site || 'acucompute.com';
  ui.connectionOpen = false;
  app.innerHTML = '';
  ui.accountBusy = true;
  ui.error = '';
  render();
  try {
    await request('/runtime/account/login', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ site, register, switchAccount, preferences: ui.page === 'preferences' }) });
    ui.keySelection = null;
  } catch (error) { toast(error.message); }
  finally { ui.accountBusy = false; await refresh(); }
}

async function cancelAccountLogin() {
  try { await request('/runtime/account/cancel', { method: 'POST' }); }
  catch (error) { toast(error.message); }
  await refresh();
}

function confirmAccountLogout() {
  const account = ui.status?.account;
  if (ui.applying || ui.accountBusy || account?.pending || !account?.loggedIn || !account.identity) return;
  showModal('退出登录', `<p>退出 ${escapeHTML(account.username || '当前 ACU 账号')} 的本次登录会话。已保存的 API Key 和本地历史会保留。</p>`, '退出登录', async () => {
    if (ui.applying || ui.accountBusy) return;
    ui.accountBusy = true;
    const actions = app.querySelector('.login-actions');
    actions?.setAttribute('inert', '');
    try {
      await request('/runtime/account/logout', { method: 'POST', headers: { 'X-ACU-Account-Identity': account.identity } });
      // A status read already in flight may still contain the old account.
      await ui.polling;
      ui.status.account = {};
      piChat?.reset();
      ui.keySelection = null;
      ui.providerSelection = null;
      billing?.syncAccount();
      preferences?.syncAccount();
      workReview?.syncAccount();
      ui.connectionOpen = false;
      if (ui.page === 'overview') app.innerHTML = '';
      toast('已退出登录');
    } catch (error) {
      toast(error.message);
    } finally {
      ui.accountBusy = false;
      actions?.removeAttribute('inert');
      await refresh();
    }
  });
}

async function configureConnection(input) {
  if (ui.applying || ui.accountBusy || !ui.status?.ready) return;
  ui.accountBusy = true;
  ui.error = '';
  render();
  try {
    await request('/runtime/connection', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(input) });
    ui.selected = null;
    ui.providerSelection = null;
    ui.page = 'overview';
    ui.connectionOpen = false;
    app.innerHTML = '';
    toast('ACU 已连接，模型已准备好。接下来配置常用 Agent。');
  } catch (error) { toast(error.message); }
  finally { ui.accountBusy = false; await refresh(); }
}

function openNative(view, agent = '', developer = false, tab = '', focus = '', action = '', extra = new URLSearchParams()) {
  if (view === 'usage' && billing) {
    const query = new URLSearchParams();
    for (const key of ['req', 'provider', 'computer', 'period', 'day', 'q']) if (extra.get(key)) query.set(key, extra.get(key));
    if (tab && tab !== 'account') query.set('tab', tab);
    billing.open(tab === 'account' || !query.toString() ? 'account' : 'local', tab === 'account' ? new URLSearchParams() : query);
    return;
  }
  if (!ui.status?.ready) { connectKernel(); return; }
    ui.workbenchPrices = null;
    ui.frame = { view, agent, developer };
    const query = new URLSearchParams({ view, 'acu-view': view, 'acu-agent': agent, 'acu-developer': developer ? '1' : '0' });
    for (const key of ['req', 'provider', 'computer', 'period', 'day', 'newgroup', 'q']) if (extra.get(key)) query.set(key, extra.get(key));
    if (tab) query.set('tab', tab);
    if (focus) query.set('acu-focus', focus);
    if (action === 'disconnect' || action === 'models') query.set('acu-action', action);
    const capabilityLinks = view === 'agents' && agent ? `<nav class="native-context-tabs" aria-label="${escapeHTML(names[agent])} 功能配置"><span class="context-caption">${escapeHTML(names[agent])}</span><button class="button secondary" data-native-view="settings" data-native-tab="models" data-native-focus="imagesList">图片服务（共享）</button><button class="button secondary" data-native-view="settings" data-native-tab="models" data-native-focus="searchList">搜索服务（共享）</button><button class="button secondary" data-native-view="library">添加工具 / MCP</button></nav>` : '';
    app.innerHTML = `${navigation()}<div class="main-shell"><header class="topbar"><button class="text-button" data-action="back">← ${ui.capabilityReturn ? '返回图片、视频与搜索' : '返回工作台'}</button><span class="build-tag">配置保存在本机</span></header><div class="native-heading"><div><h1>${focus === 'agentsInstall' ? '安装其他 Agent' : view === 'library' && tab === 'mcp' ? '工具与 MCP' : agent ? escapeHTML(names[agent]) + ' 配置' : ({ usage: '用量详情', routing: '路由详情', plugins: '插件与工具', masking: '内容保护', agents: 'Agent 模型配置', providers: '高级连接设置', settings: '共享能力服务', library: '工具目录' })[view] || '配置'}</h1>${focus === 'agentsInstall' || view === 'library' && tab === 'mcp' ? '' : `<p>${view === 'routing' ? '汇总不同聊天的请求；同一应用可同时使用原生账号和 ACU。已有聊天保留选模，选择 ACU 来源的模型后该聊天才使用 ACU。费用为估算。' : view === 'usage' ? '本机请求记录；费用为估算，不代表 ACU 账单。' : action === 'disconnect' ? '确认前会显示要还原的配置；仅停止此 Agent 接入，不退出 ACU，也不删除已保存的 Key。' : view === 'providers' ? '管理其他模型来源或高级连接选项；ACU 登录与快速连接请使用首页。' : ['settings', 'library'].includes(view) ? '此处是共享服务与工具目录；按页面中的 Agent 选项配置，不会自动为所有应用启用。' : '调整此 Agent 的高级模型与工具配置；保存后按提示重新打开应用。'}</p>`}</div><button class="button secondary" data-action="back">${view === 'providers' ? '返回首页，继续配置' : '返回并检查状态'} ${icon('arrow')}</button></div>${capabilityLinks}<iframe class="native-frame" title="${focus === 'agentsInstall' ? 'Agent 安装目录' : view === 'library' ? '工具与 MCP' : view === 'providers' ? '高级连接配置' : '高级配置'}" src="/kernel/?${query}" sandbox="allow-same-origin allow-scripts allow-forms allow-downloads allow-popups"></iframe></div>`;
}



app.addEventListener('click', event => {
  if (ui.applying || ui.accountBusy) return;
  if (preferences?.click(event)) return;
  if (workReview?.click(event)) return;
  if (billing?.click(event)) return;
  const page = event.target.closest('[data-page]');
  if (page) {
    const navigate = () => {
      if (ui.page === 'settings' && page.dataset.page !== 'settings') {
        clearTimeout(loadNetworkSettings.timer);
        ui.networkDraft = null;
      }
      ui.capabilityReturn = false;
      ui.frame = null;
      ui.page = page.dataset.page;
      if (ui.page === 'usage') openNative('usage', '', false, 'account');
      else if (ui.page === 'routing') openNative('routing');
      else { app.innerHTML = ''; render(); }
      if (ui.page === 'settings') { loadNetworkSettings(); loadNativeGPTProxy(); }
      refresh(false, true);
    };
    if (ui.page === 'capabilities') leaveCapabilities(navigate);
    else navigate();
    return;
  }
  if (event.target.closest('[data-capability-back]')) { returnFromCapabilities(); return; }
  if (event.target.closest('[data-refresh-capability-models]')) { refreshCapabilityModels(); return; }
  if (event.target.closest('[data-save-capabilities]')) { event.preventDefault?.(); saveCapabilities(); return; }
  const configureTools = event.target.closest('[data-configure-capabilities]');
  if (configureTools) { configureCapabilities(configureTools.dataset.configureCapabilities); return; }
  if (event.target.closest('[data-configure-video-reading]')) { setVideoReadingEnabled(true); return; }
  const advanced = event.target.closest('[data-capability-native]');
  if (advanced) { openCapabilityAdvanced(advanced.dataset.capabilityNative); return; }
  const native = event.target.closest('[data-native-view]');
  if (native) { openNative(native.dataset.nativeView, '', false, native.dataset.nativeTab, native.dataset.nativeFocus); return; }
  const control = event.target.closest('[data-action]');
  if (!control) return;
  const actions = {
    'toggle-sidebar': () => {
      ui.sidebarCollapsed = !ui.sidebarCollapsed;
      try { globalThis.localStorage?.setItem('acu-runtime.sidebar-collapsed', ui.sidebarCollapsed ? '1' : '0'); } catch {}
      control.closest('.sidebar').classList.toggle('sidebar-collapsed', ui.sidebarCollapsed);
      control.title = ui.sidebarCollapsed ? '展开侧边栏' : '折叠侧边栏';
      control.setAttribute('aria-label', control.title);
      control.setAttribute('aria-expanded', String(!ui.sidebarCollapsed));
      control.textContent = ui.sidebarCollapsed ? '›' : '‹';
    },
	workbench: () => {
	  const page=control.dataset.workbench;
	  if(ui.status?.desktop) request('/runtime/desktop/action',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({action:'workbench',page})}).catch(error=>toast(error.message));
	  else window.open((ui.status?.account?.site||'https://acu.best')+'/'+page,'_blank','noopener');
	},
    'show-panel': () => request('/runtime/desktop/action', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ action: 'panel' }) }).catch(error => toast(error.message)),
    refresh: () => refresh(true), connect: connectKernel,
    'check-update': checkForUpdate, 'install-update': installRuntimeUpdate, 'agent-restart': () => reopenAgent(control.dataset.agentId),
    'open-runtime-installer': () => request('/runtime/update/open-installer', { method: 'POST' }).catch(error => toast(error.message)),
    'check-all-updates': async () => { await Promise.all([checkForUpdate(), checkAgentVersions()]); },
    'update-agent': () => updateAgents([control.dataset.agentId]),
    'update-all': () => updateAgents(availableAgentUpdates().map(([id]) => id), true),
    'manage-connection': () => { ui.connectionOpen = !ui.connectionOpen; app.innerHTML = ''; render(); },
    'network-check': () => saveNetworkSettings({ mode: 'auto' }),
    'network-reload': loadNetworkSettings,
    'network-edit': () => toggleNetworkOptions(!ui.networkDraft),
    'network-cancel': () => toggleNetworkOptions(false),
    capabilities: openCapabilities,
    'configure-agent': () => configureAgent(control.dataset.agentId),
    'install-agent': () => installAgent(control.dataset.agentId),
    'cancel-agent-install': async () => { try { await request('/runtime/agents/install/cancel', { method: 'POST' }); await refresh(); } catch (error) { toast(error.message); } },
    'retry-setup': () => {
      const last = ui.lastSetup, choice = activeChoice();
      ui.selected = new Set(ui.results.filter(result => !result.ok && names[result.id] && ui.status?.agents?.some(agent => agent.id === result.id && agent.detected)).map(result => result.id));
      if (last && last.provider === choice?.id && choice.models.includes(last.model) && ui.selected.size) {
        ui.setup = { ...last, agents: new Set(ui.selected) };
        openSetup();
      } else applyAgents();
    },
    'retry-tools': () => { const task=ui.toolRequest;if(task) beginToolPreparation(task.provider,task.agents,ui.results.find(item=>item.id==='tools')?.basicReady || task.videoOnly).catch(error=>toast(error.message)); },
    'apply-agents': () => { if (!ui.selected?.size) ui.selected = new Set((ui.status?.agents || []).filter(agent => agent.detected).map(agent => agent.id)); applyAgents(); },
    'account-login': () => startAccountLogin(false), 'account-switch': () => startAccountLogin(false, true), 'account-register': () => startAccountLogin(true),
    'account-cancel': cancelAccountLogin, 'account-logout': confirmAccountLogout,
    'use-account-key': () => configureConnection({ id: Number(ui.keySelection ?? ui.status?.account?.selected) }),
    agent: () => openNative('agents', control.dataset.agentId),
    'model-inventory': () => openModelInventory(control.dataset.agentId),
    'login-mode': () => openLoginMode(control.dataset.agentId, control.dataset.loginFrom === 'alert'),
    'agent-disconnect': () => openDisconnectDialog(control.dataset.agentId),
    'agent-toggle': () => { const id = control.dataset.agentId; const agent = ui.status?.agents?.find(item => item.id === id); if (agent?.connected) openDisconnectDialog(id); else configureAgent(id); },
    'native-models': () => openNative('agents'), 'native-providers': () => openNative('providers'),
    back: () => { if (ui.capabilityReturn) { ui.capabilityReturn = false; openCapabilities(); } else { ui.page = 'overview'; ui.frame = null; app.innerHTML = ''; refresh(); } },
    quit: () => showModal('退出 ACU Runtime', '<p>可能中断正在经 ACU 处理的请求。只想收起窗口，请点击窗口关闭按钮。</p>', '退出应用', () => request('/runtime/desktop/quit', { method: 'POST' })),
  };
  actions[control.dataset.action]?.();
});
document.addEventListener('pointerdown', event => {
  const resizer = event.target.closest?.('[data-sidebar-resizer]');
  if (!resizer || ui.sidebarCollapsed || globalThis.matchMedia?.('(max-width: 600px)')?.matches) return;
  ui.sidebarResize = { startX: event.clientX, startWidth: resizer.closest('.sidebar').offsetWidth };
  document.body.classList.add('sidebar-resizing');
  resizer.setPointerCapture?.(event.pointerId);
  event.preventDefault();
});
document.addEventListener('pointermove', event => {
  if (!ui.sidebarResize) return;
  ui.sidebarResize.width = Math.max(180, Math.min(360, Math.round(ui.sidebarResize.startWidth + event.clientX - ui.sidebarResize.startX)));
  app.style.setProperty('--acu-sidebar-width', `${ui.sidebarResize.width}px`);
});
function finishSidebarResize() {
  if (!ui.sidebarResize) return;
  const { width } = ui.sidebarResize;
  ui.sidebarResize = null;
  document.body.classList.remove('sidebar-resizing');
  try { if (width) globalThis.localStorage?.setItem('acu-runtime.sidebar-width', String(width)); } catch {}
}
document.addEventListener('pointerup', finishSidebarResize);
document.addEventListener('pointercancel', finishSidebarResize);
app.addEventListener('input', event => { billing?.input(event); preferences?.input(event); });
app.addEventListener('change', event => {
  if (event.target.id === 'native-gpt-proxy') { loadNativeGPTProxy(event.target.checked); return; }
  if (ui.networkDraft && ['acu-network-mode', 'acu-network-endpoint', 'acu-network-proxy'].includes(event.target.id)) {
    ui.networkDraft[event.target.name] = event.target.value;
    if (event.target.name === 'mode') renderNetworkSettings();
    return;
  }
  if (event.target.dataset?.videoEnabled !== undefined) { setVideoEnabled(event.target.checked); return; }
  if (event.target.dataset?.videoReadingEnabled !== undefined) { setVideoReadingEnabled(event.target.checked); return; }
  if (preferences?.change(event)) return;
  if(event.target.id === 'startup-enabled'){ const enabled=event.target.checked;ui.startupSaving=true;request('/runtime/startup',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({enabled})}).then(value=>{ui.startup=value;}).catch(error=>toast(error.message)).finally(()=>{ui.startupSaving=false;render();});return; }
  if (billing?.change(event)) return;
  if (event.target.dataset?.capability) { changeCapabilityModel(event.target); return; }
  if (event.target.dataset?.agentModel) { setAgentModel(event.target.dataset.agentModel, event.target.value, event.target.dataset.agentRole || 'model'); return; }
  if (event.target.id === 'quick-key') {
    const [kind, ...parts] = event.target.value.split(':');
    if (kind === 'account') { configureConnection({ id: Number(parts.join(':')) }); return; }
    ui.providerSelection = kind === 'local' ? parts.join(':') : '';
    piChat?.syncAccount();
    render(); return;
  }
  if (event.target.id === 'account-key') { ui.keySelection = Number(event.target.value); render(); return; }
  const id = event.target.dataset?.selectAgent;
  if (!id || ui.applying || !names[id]) return;
  const agent = ui.status?.agents?.find(current => current.id === id);
  if (!activeChoice() || ui.accountBusy || !agent?.detected) return;
  if (!ui.selected) ui.selected = new Set();
  if (event.target.checked) ui.selected.add(id);
  else ui.selected.delete(id);
  render();
  document.querySelector(`[data-select-agent="${id}"]`)?.focus();
});
app.addEventListener('submit', event => {
  if (event.target.id === 'acu-network-form') {
    event.preventDefault();
    if (ui.networkDraft) saveNetworkSettings(ui.networkDraft);
    return;
  }
  if (billing?.submit(event)) return;
  if (event.target.matches('[data-capability-model-form]')) { event.preventDefault(); saveCapabilities(); return; }
  if (!event.target.matches('[data-connection-form]')) return;
  event.preventDefault();
  const values = new FormData(event.target);
  configureConnection({ base: values.get('base'), key: values.get('key') });
});
overlay.addEventListener('click', event => {
  if (event.target.closest('[data-workbuddy-reenable]')) { reenableWorkBuddyModels(); return; }
  if (event.target.closest('[data-inventory-save]')) { saveInventoryDraft(); return; }
  if (event.target.closest('[data-inventory-stay]')) { ui.inventoryLeaving = false; redrawInventory(); return; }
  if (event.target.closest('[data-inventory-discard]')) { ui.inventoryDiscarding = true; closeOverlay(); ui.inventoryDiscarding = false; return; }
  const visibility = event.target.closest('[data-model-visibility]');
  if (visibility) { event.preventDefault?.(); toggleModelVisibility(visibility.dataset.agentId, visibility.dataset.modelId); return; }
  const move = event.target.closest('[data-model-move]');
  if (move) { event.preventDefault?.(); moveInventoryModel(move.dataset.agentId, move.dataset.modelId, move.dataset.modelMove); return; }
  const inventoryFlag = event.target.closest('[data-inventory-flag]');
  if (inventoryFlag) { toggleInventoryFlag(inventoryFlag.dataset.agentId, inventoryFlag.dataset.inventoryFlag); return; }
  const inventoryTab = event.target.closest('[data-inventory-tab]');
  if (inventoryTab) { ui.inventoryTab = inventoryTab.dataset.inventoryTab; ui.inventoryBulk = null; redrawInventory(); return; }
  const inventoryBulk = event.target.closest('[data-inventory-bulk]');
  if (inventoryBulk) { bulkInventory(inventoryBulk.dataset.agentId, inventoryBulk.dataset.inventoryBulk); return; }
  if (event.target.closest('[data-capability-stay]')) { ui.capabilityNext = null; closeOverlay(); return; }
  if (event.target.closest('[data-capability-discard]')) { ui.capabilityNext?.(); return; }
  if (event.target.closest('[data-capability-save-leave]')) {
    const next = ui.capabilityNext; const current = ui.capabilities;
    if (!next || !current || current.leavingBusy) return;
    current.leavingBusy = true;
    for (const button of overlay.querySelectorAll?.('button') || []) button.disabled = true;
    saveCapabilities().then(saved => { current.leavingBusy = false; if (saved) next(); else { ui.capabilityNext = null; closeOverlay(); } });
    return;
  }
  if (event.target.closest('[data-confirm-setup]')) { confirmSetup(); return; }
  if (event.target.closest('[data-confirm-disconnect]')) { confirmDisconnect(); return; }
  if (event.target.closest('[data-retry-disconnect]')) { openDisconnectDialog(ui.disconnect?.agentId); return; }
  const loginChoice = event.target.closest('[data-login-choice]');
  if (loginChoice) { chooseLoginMode(loginChoice.dataset.loginChoice); return; }
  if (event.target.closest('[data-confirm-login]')) { confirmLoginMode(); return; }
  if (event.target.matches('.scrim') || event.target.closest('[data-close]')) closeOverlay();
});
overlay.addEventListener('input', event => {
  if (event.target.id !== 'inventory-search') return;
  ui.inventoryQuery = event.target.value;
  filterModelInventory();
});

overlay.addEventListener('change', event => {
  if (!ui.setup) return;
  if (event.target.id === 'setup-tools') { ui.setup.tools = event.target.checked; renderSetup(); }
  if (event.target.id === 'setup-model') {
    ui.setup.model = event.target.value;
    if (ui.setup.mode === 'single') {
      ui.setup.explicitModel = Boolean(ui.setup.model);
      renderSetup();
      overlay.querySelector('#setup-model')?.focus();
    }
  }
  if (event.target.id === 'setup-auxiliary') ui.setup.auxiliary = event.target.checked;
  if (event.target.id === 'setup-replace') ui.setup.replace = event.target.checked;
  const agent = event.target.dataset?.setupAgent;
  if (agent) { if (event.target.checked) ui.setup.agents.add(agent); else ui.setup.agents.delete(agent); renderSetup(); }
});
document.addEventListener('visibilitychange', () => { if (!document.hidden) refresh(false, true); });
document.addEventListener('keydown', event => { if (event.key === 'Escape') closeOverlay(); });
document.addEventListener('keydown', event => {
  if (event.key !== 'Tab' || !overlay.firstElementChild) return;
  const controls = [...overlay.querySelectorAll('button:not([disabled]),a[href],input,select')];
  if (!controls.length) return;
  if (event.shiftKey && document.activeElement === controls[0]) { event.preventDefault(); controls.at(-1).focus(); }
  if (!event.shiftKey && document.activeElement === controls.at(-1)) { event.preventDefault(); controls[0].focus(); }
});
window.addEventListener?.('message', event => {
  const frame = document.querySelector('iframe');
  if (event.origin !== globalThis.location?.origin || event.source !== frame?.contentWindow || event.data?.type !== 'acu:window') return;
  if (event.data.action !== 'main') return;
  const query = new URLSearchParams(event.data.query || '');
  const view = query.get('view');
  if (view === 'overview' || !view) { ui.frame = null; ui.page = 'overview'; render(); }
  else if (nativeViews.has(view)) openNative(view, '', false, query.get('tab') || '', '', '', query);
});
window.addEventListener?.('acu:show-main', event => {
  if (ui.setup || ui.inventory || ui.disconnect) return;
  const query = new URLSearchParams(event.detail || '');
  const view = query.get('view');
  if (!ui.applying && !ui.setupProgress && nativeViews.has(view) && view !== 'agents' && (view === 'usage' || ui.status?.ready)) {
    openNative(view, '', false, query.get('tab') || '', '', '', query);
  } else {
    ui.frame = null;
    ui.page = 'overview';
    app.innerHTML = '';
    render();
    refresh(false, true);
  }
});
const runtimeBridge = window.chrome?.webview || window.webkit?.messageHandlers?.external;
runtimeBridge?.postMessage('wails:runtime:ready');
refresh();

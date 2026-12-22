const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const source = fs.readFileSync(path.join(__dirname, '../web/app.js'), 'utf8');
const connected = () => ({ known: true, configured: true, provider: 'acu-runtime', choices: [{ id: 'acu-runtime', name: 'ACU', masked: 'sk-***1234', models: ['acu-auto', 'gpt-6.1-sol'] }] });
const codex = () => ({ id: 'codex', name: 'Codex', detected: true, canConnect: true, modelOptions: [{ value: 'acu-runtime/acu-auto', ref: 'acu-runtime/acu-auto', label: 'acu-auto' }, { value: 'acu-runtime/gpt-6.1-sol', ref: 'acu-runtime/gpt-6.1-sol', label: 'gpt-6.1-sol' }, { value: 'chatgpt', label: 'ChatGPT' }] });

async function setup(state, handler) {
  const synced = new Map();
  const calls = [];
  const timers = [];
  const listeners = { app: {}, overlay: {}, document: {}, window: {} };
  const elements = Object.fromEntries(['app', 'overlay', 'toast'].map(name => [name, { innerHTML: '', classList: { add() {}, remove() {} }, querySelector: () => ({ focus() {} }), addEventListener(event, callback) { if (listeners[name]) listeners[name][event] = callback; } }]));
  const context = vm.createContext({
    document: {
      getElementById: name => elements[name] || (name === 'confirm-action' ? (elements[name] = {}) : undefined),
      querySelector: () => ({ content: 'isolated-session', focus() {} }),
      addEventListener: (event, callback) => { listeners.document[event] = callback; },
      body: { classList: { add() {}, remove() {} } },
    },
    window: { dispatchEvent() {}, addEventListener: (event, callback) => { listeners.window[event] = callback; } }, Event, URLSearchParams, queueMicrotask,
    setTimeout: (callback, milliseconds) => { timers.push({ callback, milliseconds }); return timers.length; }, clearTimeout() {},
    fetch: async (route, options = {}) => {
      calls.push({ route, method: options.method || 'GET', body: options.body });
      if (route === '/runtime/agents/models') {
        const body = JSON.parse(options.body); synced.set(body.agent, body);
        const result = await handler?.(route, options);
        const catalog = JSON.parse(JSON.stringify(state.agents?.find(a=>a.id===body.agent)?.catalog || inventory()));
        for (const op of body.operations || []) {
          if ('only' in op) catalog.only=op.only;
          if ('ownHidden' in op) catalog.ownHidden=op.ownHidden;
          if (op.hidden) catalog.models.forEach(m=>m.hidden=op.hidden.includes(m.id));
          if (op.shown) catalog.models.forEach(m=>m.hidden=!op.shown.includes(m.id));
        }
        return {ok:result?.ok !== false,status:result?.status || 200,json:async()=>result?.body || (body.operations ? catalog : {})};
      }
      const result = await handler?.(route, options);
      if (result) {
        const sync = synced.get(route.split('/').at(-1));
        if (route.startsWith('/kernel/api/agent-models/') && sync && result.body?.models) result.body.models = result.body.models.map(m=>({...m,kept:m.kept && !sync.widen?.includes(m.id),hidden:sync.shown ? !sync.shown.includes(m.id) : sync.hidden.includes(m.id)}));
        return { ok: result.ok !== false, status: result.status || 200, json: async () => result.body };
      }
      if (route.startsWith('/kernel/api/agent-models/') && !options.method) return { ok: true, json: async () => inventory() };
      if (route === '/runtime/kernel/start') Object.assign(state, { starting: true, phase: '正在下载内核', downloaded: 50, downloadTotal: 100 });
      return { ok: true, json: async () => ({ agents: [], kernelFound: false, connection: connected(), ...state }) };
    },
  });
  vm.runInContext(source, context);
  await new Promise(resolve => setImmediate(resolve));
  const change = target => listeners.app.change({ target });
  return { calls, timers, elements, listeners, run: command => vm.runInContext(command, context), select: (id, checked) => change({ dataset: { selectAgent: id }, checked }), change, refresh: () => vm.runInContext('refresh()', context) };
}

const posts = instance => instance.calls.filter(call => call.method === 'POST' && call.route !== '/kernel/api/provider/models' && call.route !== '/runtime/models/prepare' && call.route !== '/runtime/capabilities/refresh');

test('WorkBuddy local repair is separate from inventory edits and reports a no-op honestly', async () => {
  const instance = await setup({ready:true, desktop:true, agents:[{id:'workbuddy', name:'WorkBuddy', detected:true, connected:true, catalog:inventory()}]}, route => {
    if (route === '/runtime/agents/workbuddy/reenable-models') return {body:{changed:0}};
  });
  const {overlay} = instance.elements;
  const mounted = [];
  const query = overlay.querySelector;
  overlay.querySelector = selector => selector === '.inventory-modal .recommendation-header'
    ? {insertAdjacentHTML: (_position, html) => mounted.push(html)} : query(selector);
  instance.run('openModelInventory("workbuddy")');
  assert.match(mounted.at(-1), /重新启用自定义模型/);
  const repairs = () => posts(instance).filter(call => call.route === '/runtime/agents/workbuddy/reenable-models');
  instance.run('toggleModelVisibility("workbuddy", "acu-runtime/gpt-6.1-sol")');
  assert.equal(instance.run('inventoryDirty()'), true);
  await instance.run('reenableWorkBuddyModels()');
  assert.equal(repairs().length, 0);
  instance.run('toggleModelVisibility("workbuddy", "acu-runtime/gpt-6.1-sol")');
  await instance.run('reenableWorkBuddyModels()');
  assert.equal(repairs().length, 1);
  assert.match(mounted.at(-1), /未找到可清除的本地禁用标记，未修改配置/);
  assert.match(mounted.at(-1), /普通首页新建任务对照/);
  assert.match(mounted.at(-1), /企业限制，请联系管理员/);
});

test('native GPT proxy is a single opt-in switch and displays verified state', async () => {
  const state = { ready: true, desktop: true };
  let usable = false;
  let enabled = false;
  const instance = await setup(state, (route, options) => {
    if (route !== '/runtime/native-gpt-proxy') return;
    if (options.method === 'POST') enabled = usable && JSON.parse(options.body).enabled;
    return { body: { supported: true, enabled, message: usable ? '' : '未找到可用代理' } };
  });
  await instance.run('loadNativeGPTProxy()');
  const row = () => instance.run('nativeGPTProxySetting()');
  assert.equal((row().match(/role="switch"/g) || []).length, 1);
  assert(!row().includes('checked'));
  assert.equal(posts(instance).length, 0);
  instance.change({ id: 'native-gpt-proxy', checked: true });
  await new Promise(resolve => setImmediate(resolve));
  assert(!row().includes('checked'));
  assert(row().includes('未找到可用代理'));
  usable = true;
  await instance.run('loadNativeGPTProxy(true)');
  assert(row().includes('checked'));
  await instance.run('loadNativeGPTProxy(false)');
  assert(!row().includes('checked'));
  assert.deepEqual(posts(instance).map(call => JSON.parse(call.body).enabled), [true, true, false]);
});

const inventory = () => ({ models: [
  { id: 'acu-runtime/acu-auto', name: 'acu-auto', group: 'ACU', inUse: true },
  { id: 'acu-runtime/gpt-6.1-sol', name: 'gpt-6.1-sol', group: 'ACU' },
  { id: 'acu-runtime/image', name: 'Image', group: 'ACU', hidden: true },
  { id: 'auto/image', name: 'Image', group: 'Routing groups' },
  { id: 'openai/native', name: 'Native GPT', group: 'ChatGPT', own: true },
] });

test('WorkBuddy lists exact ACU additions without needing a default model field', async () => {
  const instance = await setup({ ready: true, agents: [{ id: 'workbuddy', name: 'WorkBuddy', detected: true, connected: true, catalog: inventory() }] });
  const html = instance.elements.app.innerHTML;
  for (const phrase of ['model-flow compact-flow', 'acu-auto', 'gpt-6.1-sol', 'WorkBuddy 原生模型', '保留', '查看全部模型']) assert(html.includes(phrase), phrase);
  for (const phrase of ['默认 / 角色路由', '另有', '同名模型按来源区分', '新增模型各有来源', '未提供完整原生模型', '当前没有统一替换']) assert(!html.includes(phrase), phrase);
  assert(!html.includes('data-agent-model="workbuddy"'));
  instance.run('openModelInventory("workbuddy")');
  const modal = instance.elements.overlay.innerHTML;
  for (const phrase of ['acu-runtime/image', 'Native GPT', '只显示我勾选的模型', '隐藏未使用', '已隐藏']) assert(modal.includes(phrase), phrase);
  assert(!modal.includes('<table'));
  assert(!modal.includes('<h3>'));
  assert.equal(posts(instance).length, 0);
});


test('inventory toggles model visibility inline without opening native settings', async () => {
  const state = { ready: true, agents: [{ ...codex(), connected: true, catalog: inventory() }] };
  const instance = await setup(state);
  instance.run('openModelInventory("codex")');
  const target = { closest: selector => selector === '[data-model-visibility]' ? { dataset: { agentId: 'codex', modelId: 'acu-runtime/gpt-6.1-sol' } } : null };
  instance.listeners.overlay.click({ target });
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(posts(instance).length, 0);
  await instance.run('saveInventoryDraft()');
  const writes = posts(instance);
  assert.equal(writes.at(-1).route, '/runtime/agents/models');
  assert.deepEqual(JSON.parse(writes.at(-1).body).operations, [{ hidden: ['acu-runtime/gpt-6.1-sol', 'acu-runtime/image'] }]);
  assert.equal(instance.elements.overlay.innerHTML.includes('data-native-model-list'), false);
});
test('native GPT-6.2 models can be individually enabled without revealing hidden siblings', async () => {
  for (const only of [false, true]) {
    const catalog = { own: true, ownHidden: true, only, models: [
      { id: 'acu-runtime/acu-auto', inUse: true },
      { id: 'codex/gpt-6.2-sol', own: true },
      { id: 'codex/gpt-6.2-astra', own: true },
      { id: 'codex/gpt-6-astra', own: true },
    ] };
    const instance = await setup({ ready: true, agents: [{ ...codex(), connected: true, catalog }] });
    instance.run('openModelInventory("codex"); toggleModelVisibility("codex", "codex/gpt-6.2-sol")');
    assert.equal(instance.run('ui.inventoryEditor.catalog.ownHidden'), false);
    assert.equal(instance.run('ui.inventoryEditor.catalog.models[1].hidden'), false);
    assert.equal(instance.run('ui.inventoryEditor.catalog.models[2].hidden'), true);
    instance.run('toggleModelVisibility("codex", "codex/gpt-6.2-astra")');
    await instance.run('saveInventoryDraft()');
    const operations = JSON.parse(posts(instance).at(-1).body).operations;
    assert.deepEqual(operations, [only
      ? { shown: ['acu-runtime/acu-auto', 'codex/gpt-6.2-sol', 'codex/gpt-6.2-astra'] }
      : { hidden: ['codex/gpt-6-astra'] }, { ownHidden: false }]);
  }
});
test('native GPT-6.2 individual hides are retained in the native visibility payload', async () => {
  const catalog = { own: true, models: [{ id: 'codex/gpt-6.2-sol', own: true }, { id: 'codex/gpt-6.2-astra', own: true }] };
  const instance = await setup({ ready: true, agents: [{ ...codex(), connected: true, catalog }] });
  instance.run('openModelInventory("codex"); toggleModelVisibility("codex", "codex/gpt-6.2-sol")');
  await instance.run('saveInventoryDraft()');
  assert.deepEqual(JSON.parse(posts(instance).at(-1).body).operations, [{ hidden: ['codex/gpt-6.2-sol'] }]);
});
test('models kept out by native source visibility use upstream widen when enabled', async () => {
  for (const only of [false, true]) {
    const catalog = { only, models: [
      { id: 'acu-runtime/acu-auto', inUse: true },
      ...['gemini-4-carbon', 'gemini-4-argon', 'gpt-6.2-sol', 'gpt-6.2-astra'].map(id => ({ id: 'acu-runtime/' + id, hidden: true, kept: true })),
    ] };
    const instance = await setup({ ready: true, agents: [{ ...codex(), connected: true, catalog }] });
    instance.run('openModelInventory("codex")');
    for (const id of ['gemini-4-carbon', 'gemini-4-argon', 'gpt-6.2-sol', 'gpt-6.2-astra'])
      instance.run(`toggleModelVisibility("codex", "acu-runtime/${id}")`);
    await instance.run('saveInventoryDraft()');
    const op = JSON.parse(posts(instance).at(-1).body).operations[0];
    assert.deepEqual(op.widen, catalog.models.slice(1).map(m => m.id));
    if (only) assert.deepEqual(op.shown, catalog.models.map(m => m.id));
    else assert.deepEqual(op.hidden, []);
  }
});
test('Codex inventory flags and order use safe Runtime writes without a setup detour', async () => {
  const instance = await setup({ ready: true, agents: [{ ...codex(), connected: true, catalog: inventory() }] });
  instance.run('openModelInventory("codex")');
  for (const [command, expected] of [
    ['toggleInventoryFlag("codex", "only")', { agent: 'codex', only: true }],
    ['toggleInventoryFlag("codex", "only")', { agent: 'codex', only: false }],
    ['toggleInventoryFlag("codex", "own")', { agent: 'codex', ownHidden: true }],
    ['moveInventoryModel("codex", "acu-runtime/gpt-6.1-sol", "up")', { agent: 'codex', order: ['acu-runtime/gpt-6.1-sol', 'acu-runtime/acu-auto', 'auto/image'] }],
  ]) {
    instance.run(command);
    await new Promise(resolve => setImmediate(resolve));
    assert.equal(posts(instance).length, 0);
  }
  await instance.run('saveInventoryDraft()');
  assert.equal(posts(instance).length, 1);
  assert.equal(posts(instance)[0].route, '/runtime/agents/models');
  assert(!posts(instance).some(call => call.route.startsWith('/kernel/api/agent-models/')));
  assert(!posts(instance).some(call => call.route === '/runtime/agents/configure'));
});
test('failed inventory batch retains draft for retry without changing saved selection', async () => {
  const instance = await setup({ ready: true, agents: [{ ...codex(), connected: true, catalog: inventory() }] }, async route => route === '/runtime/agents/models' ? { ok: false, status: 409, body: { error: 'fixture write failed' } } : undefined);
  instance.run('openModelInventory("codex"); toggleInventoryFlag("codex", "only")');
  await instance.run('saveInventoryDraft()');
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(instance.run('!!ui.status.agents[0].catalog.only'), false);
  assert.equal(instance.run('ui.inventorySaving'), false);
  assert.equal(instance.run('ui.inventoryEditor.catalog.only'), true);
  assert.equal(instance.run('ui.inventoryEditor.error'), 'fixture write failed');
});
test('inventory drafts survive status polling and can be discarded without a write', async () => {
  const state = { ready: true, agents: [{ ...codex(), connected: true, catalog: inventory() }] };
  const instance = await setup(state);
  instance.run('openModelInventory("codex"); toggleInventoryFlag("codex", "only")');
  state.agents = [{ ...state.agents[0], restartRequired: true, catalog: inventory() }];
  await instance.refresh();
  assert.equal(instance.run('ui.inventoryEditor.catalog.only'), true);
  assert.equal(instance.run('!!ui.status.agents[0].catalog.only'), false);
  instance.run('closeOverlay()');
  assert.equal(instance.run('ui.inventoryLeaving'), true);
  assert.equal(instance.run('ui.inventory'), 'codex');
  instance.run('ui.inventoryDiscarding = true; closeOverlay(); ui.inventoryDiscarding = false');
  assert.equal(instance.run('ui.inventory'), null);
  assert.equal(posts(instance).length, 0);
});
test('reverting a draft avoids a write and ordering alone does not rewrite visibility', async () => {
  const instance = await setup({ ready: true, agents: [{ ...codex(), connected: true, catalog: inventory() }] });
  instance.run('openModelInventory("codex"); toggleInventoryFlag("codex", "only"); toggleInventoryFlag("codex", "only")');
  assert.equal(instance.run('inventoryDirty()'), false);
  await instance.run('saveInventoryDraft()');
  assert.equal(posts(instance).length, 0);
  instance.run('moveInventoryModel("codex", "acu-runtime/gpt-6.1-sol", "up")');
  assert.equal(instance.run('inventoryOperations().length'), 1);
  assert.equal(instance.run('Object.keys(inventoryOperations()[0])[0]'), 'order');
});
test('inventory blocks duplicate saves, polling and dismissal while the batch is running', async () => {
  let finish;
  const pending = new Promise(resolve => { finish = resolve; });
  const instance = await setup({ ready: true, agents: [{ ...codex(), connected: true, catalog: inventory() }] }, async route => route === '/runtime/agents/models' ? pending : undefined);
  instance.run('openModelInventory("codex"); toggleInventoryFlag("codex", "only")');
  const saving = instance.run('saveInventoryDraft()');
  await instance.run('saveInventoryDraft()');
  instance.run('closeOverlay(); toggleInventoryFlag("codex", "own")');
  const reads = instance.calls.length;
  await instance.refresh();
  assert.equal(instance.calls.length, reads);
  assert.equal(instance.run('ui.inventory'), 'codex');
  assert.equal(instance.run('!!ui.inventoryEditor.catalog.ownHidden'), false);
  assert.equal(posts(instance).length, 1);
  finish({body:{...inventory(),only:true}});
  await saving;
  assert.equal(instance.run('ui.inventorySaving'), false);
  assert.equal(instance.run('inventoryDirty()'), false);
});
test('disconnected and drifted Agents never claim their catalog was added', async () => {
  for (const [connected, needsRepair, label] of [[false, false, '可添加'], [true, true, '待核对']]) {
    const instance = await setup({ ready: true, agents: [{ ...codex(), connected, needsRepair, catalog: inventory() }] });
    assert(instance.elements.app.innerHTML.includes(label));
    assert(!instance.elements.app.innerHTML.includes('已加入列表'));
  }
});

test('inventory shows role destinations and group candidates without claiming native bypass', async () => {
  const instance = await setup({ ready: true, routingGroups: [{ ref: 'auto/image', members: ['custom/image', 'acu-runtime/image'], patterns: ['image-*'] }], agents: [{ ...codex(), connected: true, loginMode: 'api', catalog: inventory(), roles: [{ key: 'model', value: 'acu-runtime/acu-auto', ref: 'acu-runtime/acu-auto' }, { key: 'subagent', value: 'auto/image', ref: 'auto/image' }] }] });
  instance.run('openModelInventory("codex")');
  const modal = instance.elements.overlay.innerHTML;
  for (const phrase of ['flow-arrow', '默认模型', 'acu-auto', '高级配置', '原生模型说明']) assert(modal.includes(phrase), phrase);
  assert(!modal.includes('隐藏模型也不等于禁止显式调用'));
  assert.equal(posts(instance).length, 0);
});

test('inventory preserves namespaced identity and escapes model labels', async () => {
  const catalog = inventory();
  catalog.models[0].name = '<img src=x onerror=alert(1)>';
  const instance = await setup({ ready: true, agents: [{ ...codex(), connected: true, catalog }] });
  instance.run('openModelInventory("codex")');
  assert(!instance.elements.overlay.innerHTML.includes('<img src=x'));
  assert(instance.elements.overlay.innerHTML.includes('&lt;img'));
  assert(instance.elements.overlay.innerHTML.includes('acu-runtime/image'));
  assert(!instance.elements.overlay.innerHTML.includes('data-model-id="auto/image"'));
});

test('id-only agent catalogs render the recommended section before other ACU models', async () => {
  const choice = { id: 'acu-runtime', models: ['acu-auto', 'gpt-6.2-sol', 'gpt-6.1-sol'] };
  const agent = { ...codex(), connected: true, catalog: { models: [
    { id: 'acu-runtime/gpt-6.1-sol' },
    { id: 'acu-runtime/acu-auto' },
    { id: 'acu-runtime/gpt-6.2-sol' },
  ] } };
  const instance = await setup({ ready: true, connection: { ...connected(), choices: [choice] }, agents: [agent] });
  instance.run('openModelInventory("codex")');
  const html = instance.elements.overlay.innerHTML;
  assert.match(html, /data-inventory-section>推荐模型<\/li>[\s\S]*acu-runtime\/acu-auto/);
  assert.match(html, /data-inventory-section>其他可选<\/li>[\s\S]*acu-runtime\/gpt-6\.1-sol/);
});

test('catalog polling refreshes an open inventory and reports unavailable data', async () => {
  const state = { ready: true, agents: [{ ...codex(), connected: true, catalog: inventory() }] };
  const instance = await setup(state);
  instance.run('openModelInventory("codex")');
  state.agents = [{ ...codex(), connected: true, catalogError: '模型清单暂未读取到' }];
  await instance.refresh();
  assert(instance.elements.overlay.innerHTML.includes('模型清单暂未读取到'));
  assert(!instance.elements.overlay.innerHTML.includes('acu-runtime/image'));
  assert.equal(posts(instance).length, 0);
});

test('empty route facts produce no filler sections or invented native retention', async () => {
  const instance = await setup({ ready: true, agents: [{ ...codex(), connected: true, catalog: { models: [] } }] });
  instance.run('openModelInventory("codex")');
  const html = instance.elements.overlay.innerHTML;
  for (const phrase of ['当前没有统一替换', '未列出额外', '这不是历史', '未提供完整', '原生模型保留', '<h3>']) assert(!html.includes(phrase), phrase);
  assert.equal(posts(instance).length, 0);
});

test('model search filters the single list and survives status updates without writes', async () => {
  const state = { ready: true, agents: [{ ...codex(), connected: true, catalog: inventory() }] };
  const instance = await setup(state);
  instance.run('openModelInventory("codex")');
  const rows = [{ dataset: { flowSearch: 'acu-auto acu' } }, { dataset: { flowSearch: 'gpt-6.1-sol acu' } }];
  const empty = {};
  instance.elements.overlay.querySelectorAll = selector => selector === '[data-flow-search]' ? rows : [];
  instance.elements.overlay.querySelector = selector => selector === '[data-flow-empty]' ? empty : null;
  instance.listeners.overlay.input({ target: { id: 'inventory-search', value: 'GPT' } });
  assert(rows[0].hidden);
  assert(!rows[1].hidden);
  assert(empty.hidden);
  state.agents = [{ ...state.agents[0], restartRequired: true }];
  await instance.refresh();
  assert(instance.elements.overlay.innerHTML.includes('value="GPT"'));
  instance.listeners.overlay.input({ target: { id: 'inventory-search', value: 'no-match' } });
  assert(!empty.hidden);
  instance.run('closeOverlay()');
  instance.run('openModelInventory("codex")');
  assert(!instance.elements.overlay.innerHTML.includes('value="no-match"'));
  assert.equal(posts(instance).length, 0);
});

test('desktop automatically starts one kernel and polls startup progress', async () => {
  const state = { desktop: true, ready: false, starting: false };
  const instance = await setup(state);
  assert.equal(posts(instance).length, 1);
  assert.equal(posts(instance)[0].route, '/runtime/kernel/start');
  assert(instance.elements.app.innerHTML.includes('正在准备 ACU · 50%'));
  assert.equal(instance.timers.at(-1).milliseconds, 1500);
  await instance.refresh();
  assert.equal(posts(instance).length, 1);
  state.ready = true; state.starting = false;
  await instance.refresh();
  assert.equal(instance.timers.at(-1).milliseconds, 4000);
});

test('an existing desktop kernel and developer mode do not trigger installation', async () => {
  for (const state of [{ desktop: true, ready: true }, { desktop: false, ready: false }]) assert.equal(posts(await setup(state)).length, 0);
});

test('home only shows the connection toolbar and compact agent controls', async () => {
  const instance = await setup({ ready: true, desktop: true, agents: [codex()] });
  const html = instance.elements.app.innerHTML;
  for (const phrase of ['启用的 API Key', '登录 ACU', '一键配置', 'ACU 接入未开启', '点击查看推荐配置并开启', '原生配置']) assert(html.includes(phrase));
  assert.equal((html.match(/class="flow-number/g) || []).length, 3);
  for (const phrase of ['步骤 1', '步骤 2', '步骤 3', '打开 Agent 试用']) assert(html.includes(phrase));
  for (const phrase of ['已识别现有连接', '不需要再次添加 Key', '首次接入可能调整', 'CODING AGENT', '当前通道', '第 1 步', '已选 1 个', 'data-step=']) assert(!html.includes(phrase));
});

test('home shows per-Agent routes, native model options and a visible route toggle', async () => {
  const instance = await setup({ ready: true, connection: { known: true, configured: false, choices: [] }, agents: [{ ...codex(), connected: true, model: 'acu/auto', modelOptions: [{ value: 'acu/auto', ref: 'acu/auto', label: 'acu-auto', group: 'ACU' }, { value: 'chatgpt', label: 'ChatGPT' }] }] });
  const html = instance.elements.app.innerHTML;
  for (const phrase of ['本机路由已配置', 'data-agent-model="codex"', 'ChatGPT', 'ACU 接入已开启', '点击关闭并还原原配置', 'route-switch', '高级配置']) assert(html.includes(phrase));
  assert(!html.includes('ACU 路由已开启'));
  assert(!html.includes('id="agent-model-codex" data-agent-model="codex" aria-label="Codex 模型" disabled'));
  await instance.run('openDisconnectDialog("codex")');
  assert(instance.elements.overlay.innerHTML.includes('Codex 关闭 ACU 接入'));
  assert(instance.elements.overlay.innerHTML.includes('将要还原的配置'));
  assert.equal(posts(instance).length, 0, 'opening restore preview must not write configuration');
});

test('compact model flow exposes a subtask model selector', async () => {
  const instance = await setup({ ready: true, agents: [{ ...codex(), connected: true, model: 'acu-runtime/acu-auto', roles: [{ key: 'model', value: 'acu-runtime/acu-auto', ref: 'acu-runtime/acu-auto', name: 'acu-auto' }, { key: 'subagent', value: 'acu-runtime/gpt-6.1-sol', ref: 'acu-runtime/gpt-6.1-sol', name: 'gpt-6.1-sol' }] }] });
  const html = instance.elements.app.innerHTML;
  assert(html.includes('子任务模型'));
  assert(html.includes('id="agent-subagent-codex"'));
  assert(html.includes('data-agent-role="subagent"'));
});
test('route toggle closes WorkBuddy through a contained Runtime confirmation', async () => {
  const state = { ready: true, agents: [{ id: 'workbuddy', name: 'WorkBuddy', detected: true, connected: true }] };
  const instance = await setup(state, async (route, options) => {
    if (route === '/kernel/api/agents/preview/workbuddy') return { body: { changes: [{ op: '-', text: '"vendor": "magpie"' }] } };
    if (route === '/kernel/api/agents/disconnect/workbuddy') { state.agents[0].connected = false; return { body: { agents: [{ id: 'workbuddy', wired: false }] } }; }
    return undefined;
  });
  await instance.run('openDisconnectDialog("workbuddy")');
  assert(instance.elements.overlay.innerHTML.includes('WorkBuddy 移除附加模型'));
  await instance.run('confirmDisconnect()');
  assert.equal(instance.elements.overlay.innerHTML, '');
  assert(instance.elements.toast.textContent.includes('移除附加模型'));
  assert(!instance.elements.app.innerHTML.includes('附加模型已开启'));
  assert.equal(posts(instance).filter(call => call.route.includes('disconnect/workbuddy')).length, 1);
});

test('disconnect errors remain in the modal and do not blank the homepage', async () => {
  const instance = await setup({ ready: true, agents: [{ id: 'workbuddy', name: 'WorkBuddy', detected: true, connected: true }] }, async route => route === '/kernel/api/agents/preview/workbuddy' ? { ok: false, status: 500, body: { error: '内核拒绝修改' } } : undefined);
  await instance.run('openDisconnectDialog("workbuddy")');
  assert(instance.elements.overlay.innerHTML.includes('无法读取还原预览'));
  assert(instance.elements.app.innerHTML.includes('WorkBuddy'));
  await instance.run('confirmDisconnect()');
  assert(instance.elements.app.innerHTML.includes('WorkBuddy'));
});

test('kernel error text shows ACU内核 in the restore preview modal', async () => {
  const instance = await setup({ ready: true, agents: [{ id: 'workbuddy', name: 'WorkBuddy', detected: true, connected: true }] }, async route => route === '/kernel/api/agents/preview/workbuddy' ? { ok: false, status: 409, body: { error: 'Magpie 未就绪' } } : undefined);
  await instance.run('openDisconnectDialog("workbuddy")');
  const html = instance.elements.overlay.innerHTML;
  assert(html.includes('ACU内核 未就绪'));
  assert(!/magpie/i.test(html));
});

test('Codex picker shows ACU内核 for a kernel-named option and keeps its value', async () => {
  const instance = await setup({ ready: true, agents: [{ ...codex(), connected: true, model: 'magpie', modelOptions: [{ value: 'magpie', label: 'Magpie 默认' }, { value: 'chatgpt', label: 'ChatGPT' }] }] });
  const html = instance.elements.app.innerHTML;
  assert(html.includes('ACU内核 默认'));
  assert(html.includes('value="magpie"'));
  assert(!html.includes('Magpie 默认'));
});

const loginOptions = () => [{ value: '', label: 'ChatGPT' }, { value: 'chatgpt', label: 'Always ChatGPT' }, { value: 'api', label: 'magpie API' }, { value: 'gateway', label: 'Always magpie' }];

test('Codex card offers 登录方式 beside 高级配置 and lists the four kernel modes with the current one marked', async () => {
  const instance = await setup({ ready: true, agents: [{ ...codex(), connected: true, loginMode: 'api', loginOptions: loginOptions() }] });
  const card = instance.elements.app.innerHTML;
  assert(card.includes('data-action="login-mode"'));
  assert(card.indexOf('高级配置') < card.indexOf('登录方式'));
  assert(!card.includes('可以尝试切换登录方式'));
  instance.run('openLoginMode("codex")');
  const html = instance.elements.overlay.innerHTML;
  for (const value of ['', 'chatgpt', 'api', 'gateway']) assert(html.includes(`data-login-choice="${value}"`), value);
  for (const label of ['ChatGPT', '始终 ChatGPT', 'ACU内核 API', '始终 ACU内核']) assert(html.includes(label), label);
  assert(!/magpie/i.test(html.replace(/data-login-choice="[^"]*"/g, '')));
  assert.equal((html.match(/aria-checked="true"/g) || []).length, 1);
  assert(/aria-checked="true" data-login-choice="api"/.test(html));
  assert(html.includes('<span class="login-tag">当前</span>'));
  assert(/data-confirm-login disabled/.test(html));
});

test('Codex login entry is absent for other Agents and when the kernel reports no modes', async () => {
  const instance = await setup({ ready: true, agents: [{ ...codex(), connected: true }, { id: 'claude', name: 'Claude Code', detected: true, connected: true, loginOptions: loginOptions() }] });
  assert(!instance.elements.app.innerHTML.includes('登录方式'));
  instance.run('openLoginMode("claude")');
  assert.equal(instance.elements.overlay.innerHTML, '');
});

test('known Codex drift identifies the affected route without recommending a login change', async () => {
  for (const [driftKind, expected] of [['proxied', '代理阻止'], ['unwired', '模型配置'], ['replaced', '更改所选模型'], ['outside', '外部设置'], ['unreachable', '无法连接']]) {
    const instance = await setup({ ready: true, agents: [{ ...codex(), connected: true, needsRepair: true, driftKind, loginMode: '', loginOptions: loginOptions() }] });
    const html = instance.elements.app.innerHTML;
    assert(html.includes('ACU内核报告接入异常') && html.includes(expected));
    assert(!html.includes('可以尝试切换登录方式'));
    assert.equal(posts(instance).length, 0);
  }
});

test('接入异常 alert offers the same entry, suggests 始终 ACU内核 and changes nothing by itself', async () => {
  const instance = await setup({ ready: true, agents: [{ ...codex(), connected: true, needsRepair: true, loginMode: '', loginOptions: loginOptions() }] });
  assert(instance.elements.app.innerHTML.includes('可以尝试切换登录方式'));
  instance.run('openLoginMode("codex", true)');
  const html = instance.elements.overlay.innerHTML;
  assert(html.includes('ACU内核报告了接入异常'));
  assert(/data-login-choice="gateway"[^>]*>.*?可尝试/.test(html));
  assert(html.includes('aria-checked="true" data-login-choice=""'));
  assert.equal(posts(instance).length, 0);
});

test('confirming 始终 ACU内核 sends the kernel value once, verifies the echo and reads the mode back', async () => {
  const state = { ready: true, agents: [{ ...codex(), connected: true, needsRepair: true, loginMode: '', loginOptions: loginOptions() }] };
  const instance = await setup(state, async (route, options) => {
    if (route !== '/api/set') return;
    const input = JSON.parse(options.body);
    state.agents[0].loginMode = input.value;
    state.agents[0].needsRepair = false;
    return { body: { agents: [{ id: 'codex', wired: true, fields: [{ key: 'login', value: input.value }] }] } };
  });
  instance.run('openLoginMode("codex", true)');
  instance.run('chooseLoginMode("gateway")');
  assert.equal(posts(instance).length, 0);
  await instance.run('confirmLoginMode()');
  assert.deepEqual(posts(instance).map(call => call.route), ['/api/set']);
  assert.deepEqual(JSON.parse(posts(instance)[0].body), { agent: 'codex', field: 'login', value: 'gateway' });
  assert.equal(instance.run('ui.status.agents[0].loginMode'), 'gateway');
  assert.equal(instance.elements.overlay.innerHTML, '');
  assert(instance.elements.toast.textContent.includes('始终 ACU内核'));
  assert(!instance.elements.app.innerHTML.includes('可以尝试切换登录方式'));
});

test('a failed or unconfirmed login switch stays in the dialog with the error and keeps the old mode', async () => {
  for (const reply of [{ ok: false, status: 409, body: { error: 'Magpie 未就绪' } }, { body: { agents: [{ id: 'codex', fields: [{ key: 'login', value: '' }] }] } }]) {
    const state = { ready: true, agents: [{ ...codex(), connected: true, loginMode: '', loginOptions: loginOptions() }] };
    const instance = await setup(state, route => route === '/api/set' ? reply : undefined);
    instance.run('openLoginMode("codex")');
    instance.run('chooseLoginMode("gateway")');
    await instance.run('confirmLoginMode()');
    const html = instance.elements.overlay.innerHTML;
    assert(html.includes('切换未完成'));
    assert(html.includes('ACU内核 未就绪') || html.includes('ACU内核尚未确认所选登录方式'));
    assert(!/magpie/i.test(html.replace(/data-login-choice="[^"]*"/g, '')));
    assert.equal(instance.run('ui.status.agents[0].loginMode'), '');
    assert.equal(instance.run('ui.loginMode.saving'), false);
  }
});

test('choosing the default ChatGPT mode (explicit empty value) is confirmed only when the ready status reads "" back', async () => {
  const state = { ready: true, agents: [{ ...codex(), connected: true, loginMode: 'gateway', loginOptions: loginOptions() }] };
  const instance = await setup(state, async (route, options) => {
    if (route !== '/api/set') return;
    const input = JSON.parse(options.body);
    state.agents[0].loginMode = input.value;
    return { body: { agents: [{ id: 'codex', wired: true, fields: [{ key: 'login', value: input.value }] }] } };
  });
  instance.run('openLoginMode("codex")');
  instance.run('chooseLoginMode("")');
  assert(!/data-confirm-login disabled/.test(instance.elements.overlay.innerHTML));
  await instance.run('confirmLoginMode()');
  assert.deepEqual(JSON.parse(posts(instance)[0].body), { agent: 'codex', field: 'login', value: '' });
  assert.equal(instance.run('ui.status.agents[0].loginMode'), '');
  assert(instance.elements.toast.textContent.includes('已切换为「ChatGPT」'));
});

test('a ready status without the login field never confirms a switch, even when /api/set echoed the chosen value', async () => {
  const state = { ready: true, agents: [{ ...codex(), connected: true, loginMode: 'gateway', loginOptions: loginOptions() }] };
  const instance = await setup(state, async (route, options) => {
    if (route !== '/api/set') return;
    const input = JSON.parse(options.body);
    // The kernel echoes the chosen empty value, but the next ready status carries no login field.
    delete state.agents[0].loginMode;
    return { body: { agents: [{ id: 'codex', wired: true, fields: [{ key: 'login', value: input.value }] }] } };
  });
  instance.run('openLoginMode("codex")');
  instance.run('chooseLoginMode("")');
  await instance.run('confirmLoginMode()');
  assert.equal(instance.run('ui.status.ready'), true);
  assert.equal(instance.run('"loginMode" in ui.status.agents[0]'), false);
  const toast = instance.elements.toast.textContent;
  assert.equal(toast, '已提交，但就绪状态中没有回读到登录方式，无法确认已切换，请重新检测。');
  assert(!toast.includes('登录方式已切换为'));
});

test('a missing login field marks no mode as current and offers no confirmation until one is chosen', async () => {
  const instance = await setup({ ready: true, agents: [{ ...codex(), connected: true, loginOptions: loginOptions() }] });
  instance.run('openLoginMode("codex")');
  const html = instance.elements.overlay.innerHTML;
  assert(!html.includes('login-tag">当前'));
  assert.equal((html.match(/aria-checked="true"/g) || []).length, 0);
  assert(/data-confirm-login disabled/.test(html));
  await instance.run('confirmLoginMode()');
  assert.equal(posts(instance).length, 0);
});

test('re-selecting the current login mode never writes', async () => {
  const instance = await setup({ ready: true, agents: [{ ...codex(), connected: true, loginMode: 'api', loginOptions: loginOptions() }] });
  instance.run('openLoginMode("codex")');
  await instance.run('confirmLoginMode()');
  assert.equal(posts(instance).length, 0);
});

test('connection management always uses acucompute.com and keeps key replacement inline', async () => {
  const instance = await setup({ ready: true, desktop: true, account: { loggedIn: true, username: 'example' }, connection: connected() });
  instance.run('ui.connectionOpen=true; render()');
  const html = instance.elements.app.innerHTML;
  assert(html.includes('acucompute.com'));
  assert(!html.includes('id="account-site"'));
  assert(html.indexOf('选择 API Key') < html.indexOf('更换 Key'));
});

test('an unconnected Agent opens a per-Agent recommendation instead of the batch picker', async () => {
  const instance = await setup({ ready: true, connection: connected(), agents: [{ ...codex(), connected: false }] });
  await instance.run('configureAgent("codex")');
  const html = instance.elements.overlay.innerHTML;
  for (const phrase of ['Codex 接入 ACU', '原有模型', 'ACU 模型', '默认模型', '看图', '读文档', '联网搜索', '同意并接入', '已有聊天保留原来的模型']) assert(html.includes(phrase), phrase);
  assert(!html.includes('同步辅助模型'));
  assert(html.includes('id="setup-tools"'));
  assert.equal(posts(instance).length, 0);
  await instance.run('confirmSetup()');
  assert.deepEqual(JSON.parse(posts(instance)[0].body), { agent: 'codex', provider: 'acu-runtime', model: 'acu-auto', auxiliary: false });
});

test('WorkBuddy recommendation explains that model choice stays inside WorkBuddy', async () => {
  const instance = await setup({ ready: true, connection: connected(), agents: [{ id: 'workbuddy', name: 'WorkBuddy', detected: true, connected: false, modelOptions: [] }] });
  await instance.run('configureAgent("workbuddy")');
  const html = instance.elements.overlay.innerHTML;
  assert(html.includes('WorkBuddy 接入 ACU'));
  assert(html.includes('仍由你在 WorkBuddy 任务内选择'));
  assert(html.includes('同意并添加模型'));
  assert(!html.includes('id="setup-model"'));
  assert(!html.includes('→ acu-auto → ACU'));
});

test('recommendation follows the selected model and only offers supported Agent options', async () => {
  const connection = connected();
  connection.choices[0].models.push('image-only-not-supported');
  const instance = await setup({ ready: true, connection, agents: [codex()] });
  await instance.run('configureAgent("codex")');
  assert(!instance.elements.overlay.innerHTML.includes('image-only-not-supported'));
  instance.listeners.overlay.change({ target: { id: 'setup-model', value: 'gpt-6.1-sol' } });
  assert(instance.elements.overlay.innerHTML.includes('Codex → gpt-6.1-sol → ACU'));
  assert(instance.elements.overlay.innerHTML.includes('gpt-6.1-sol 的识图取决于模型能力'));
  await instance.run('confirmSetup()');
  assert.equal(JSON.parse(posts(instance)[0].body).model, 'gpt-6.1-sol');
});

test('empty native model options use native connect without guessing a default', async () => {
  const instance = await setup({ ready: true, agents: [{ ...codex(), modelOptions: [] }] });
  await instance.run('configureAgent("codex")');
  assert(instance.elements.overlay.innerHTML.includes('使用 ACU内核原生接入'));
  assert(!instance.elements.overlay.innerHTML.includes('data-confirm-setup disabled'));
  await instance.run('confirmSetup()');
  assert.equal(JSON.parse(posts(instance)[0].body).model, '');
});

test('WorkBuddy needs no default model even while optional settings are loading', async () => {
  const connection = connected();
  connection.choices[0].models = [];
  let resolveSettings;
  const pending = new Promise(resolve => { resolveSettings = resolve; });
  const instance = await setup({ready:true, connection, agents:[{id:'workbuddy',name:'WorkBuddy',detected:true}]}, route => {
    if (route === '/api/settings') return pending;
    if (route === '/runtime/agents/configure') return {body:{agents:[{id:'workbuddy',wired:true}]}};
  });
  const opening = instance.run('configureAgent("workbuddy")');
  await new Promise(resolve => setImmediate(resolve));
  assert(instance.run('ui.setup.loading'));
  assert(!instance.elements.overlay.innerHTML.includes('data-confirm-setup disabled'));
  await instance.run('confirmSetup()');
  resolveSettings({body:{}});
  await opening;
  assert.equal(JSON.parse(posts(instance)[0].body).model, '');
  assert.equal(instance.run('ui.results.find(r=>r.id==="workbuddy").ok'), true);
});

test('one-click shows connected on native success without blocking catalog or tools', async () => {
  const instance = await setup({ ready: true, agents: [{ ...codex(), connected: true }] }, async route => {
    if (route === '/runtime/agents/configure') return { body: { agents: [{ id: 'codex', wired: true, drift: { kind: 'bypassed' } }] } };
    if (route === '/runtime/models/recommendations/sync') return { body: inventory() };
  });
  instance.run('ui.setup = {provider:"acu-runtime",model:"acu-auto",agents:new Set(["codex"]),tools:true}');
  await instance.run('confirmSetup()');
  assert.equal(instance.run('ui.results[0].ok'), true);
  assert.equal(instance.run('ui.results[0].message'), '已接入');
  assert(posts(instance).some(call => call.route === '/runtime/capabilities/prepare'));
  assert(posts(instance).some(call => call.route === '/runtime/models/recommendations/sync'));
});

test('summary shows each canonical model once without removing provider catalog entries', async () => {
  const catalog={models:[{id:'acu-runtime/gpt-6.2-sol',name:'GPT-6.2 Sol'},{id:'other/gpt-6.2-sol',name:'GPT-6.2-Sol'},{id:'acu-runtime/gpt-6.2-astra',name:'GPT-6.2 Astra'}]};
  const agent={...codex(),connected:true,catalog};
  const instance=await setup({ready:true,agents:[agent]});
  const html=instance.run('agentModelSummary(ui.status.agents[0], "")');
  assert.equal((html.match(/class="model-example">GPT-6.2(?:-| )Sol/g)||[]).length,1);
  assert.equal(instance.run('ui.status.agents[0].catalog.models.length'),3);
});

test('drifted connected Codex retains one-click configuration without manual repair action', async () => {
  const instance=await setup({ready:true,agents:[{...codex(),connected:true,needsRepair:true}]});
  assert(instance.elements.app.innerHTML.includes('data-action="apply-agents"'));
  assert(!instance.elements.app.innerHTML.includes('核对并重新接入'));
  assert.equal(posts(instance).length,0);
});

test('capability preview reads shared settings without modifying tools or claiming success', async () => {
  const settings = { vision: 'off', imageGen: 'missing/image', imageGenMissing: 'missing/image', imageGenAuto: 'fixture/draw', imageGenModels: [{ id: 'fixture/draw', name: '示例生图', pname: '已有来源' }], searchAPIs: [{ name: '关闭的搜索', ready: true, off: true }, { name: '已有搜索', ready: true }] };
  const instance = await setup({ ready: true, agents: [codex()] }, async route => route === '/api/settings' ? { body: settings } : undefined);
  await instance.run('configureAgent("codex")');
  const html = instance.elements.overlay.innerHTML;
  for (const phrase of ['未启用', '示例生图 · 已有来源', '已有搜索', '配置状态', '同时添加 ACU 内核生图 MCP', '可在媒体设置中检查']) assert(html.includes(phrase), phrase);
  assert(!html.includes('已有配置 ≠ 已验证可用'));
  assert(!html.includes('关闭的搜索'));
  assert(!html.includes('missing/image'));
  assert.equal(posts(instance).length, 0);
});

test('unreadable capability settings stay unknown and never fabricate enabled services', async () => {
  const instance = await setup({ ready: true, agents: [codex()] }, async route => route === '/api/settings' ? { ok: false, body: { error: 'offline' } } : undefined);
  await instance.run('configureAgent("codex")');
  assert(instance.elements.overlay.innerHTML.includes('暂未读取到配置'));
  assert(instance.elements.overlay.innerHTML.includes('待确认'));
  assert.equal(instance.run('ui.setup.loading'), false);
  assert.equal(posts(instance).length, 0);
});

test('a dismissed recommendation does not reopen when settings arrive', async () => {
  let resolveSettings;
  const pending = new Promise(resolve => { resolveSettings = resolve; });
  const instance = await setup({ ready: true, agents: [codex()] }, async route => route === '/api/settings' ? pending : undefined);
  const opening = instance.run('configureAgent("codex")');
  await new Promise(resolve => setImmediate(resolve));
  assert(instance.run('ui.setup.loading'));
  instance.run('closeOverlay()');
  resolveSettings({ body: {} });
  await opening;
  assert.equal(instance.elements.overlay.innerHTML, '');
});

test('completed connection keeps management secondary', async () => {
  const instance = await setup({ ready: true, desktop: true, account: { loggedIn: true, username: 'example' }, agents: [codex()] });
  const html = instance.elements.app.innerHTML;
  assert(html.includes('连接配置已完成'));
  assert.match(html, /<button [^>]*account-name" data-action="manage-connection"[^>]*aria-expanded="false"[^>]*>example/);
  instance.listeners.app.click({ target: { closest: selector => selector === '[data-action]' ? { dataset: { action: 'manage-connection' } } : null } });
  assert.match(instance.elements.app.innerHTML, /data-action="account-switch"[^>]*>切换登录/);
  assert.equal(posts(instance).length, 0);
  assert(html.includes('class="text-button connection-manage"'));
  assert(!html.includes('button primary" data-action="manage-connection"'));
});

test('native model choices and in-app model pickers are not falsely shown as gateway routing', async () => {
  const instance = await setup({ ready: true, agents: [{ ...codex(), connected: true, model: 'chatgpt', modelOptions: [{ value: 'chatgpt', label: 'ChatGPT' }] }, { id: 'workbuddy', name: 'WorkBuddy', connected: true, detected: true }] });
  assert(instance.elements.app.innerHTML.includes('ChatGPT'));
  assert(instance.elements.app.innerHTML.includes('原来源'));
  assert(instance.elements.app.innerHTML.includes('WorkBuddy 原生模型'));
  assert(instance.elements.app.innerHTML.includes('附加模型已开启'));
  assert(!instance.elements.app.innerHTML.includes('经 ACU Runtime 本机网关'));
});

test('homepage keeps account management inline and hides developer-only details', async () => {
  const instance = await setup({ ready: true, desktop: true, agents: [codex()] });
  let html = instance.elements.app.innerHTML;
  for (const phrase of ['我的工作区', '开发说明', '内核已就绪', '内核路径', '发布与跨平台', '模型与工具配置']) assert(!html.includes(phrase));
  assert(html.includes('登录 ACU'));
  instance.listeners.app.click({ target: { closest: selector => selector === '[data-action]' ? { dataset: { action: 'manage-connection' } } : null } });
  html = instance.elements.app.innerHTML;
  assert(html.includes('管理连接'));
  assert(html.includes('ACU API Key'));
  assert(!html.includes('data-page="connection"'));
});

test('home model change calls only native set and preserves other model roles and Key', async () => {
  const state = { ready: true, agents: [{ ...codex(), connected: true, model: 'acu/auto', modelOptions: [{ value: 'acu/auto' }, { value: 'chatgpt' }] }] };
  const instance = await setup(state, async (route, options) => {
    if (route !== '/api/set') return;
    const input = JSON.parse(options.body);
    state.agents[0].model = input.value;
    return { body: { agents: [{ id: 'codex', wired: true, fields: [{ key: 'model', value: input.value }] }] } };
  });
  await instance.run('setAgentModel("codex", "chatgpt")');
  assert.deepEqual(posts(instance).map(call => call.route), ['/api/set']);
  assert.deepEqual(JSON.parse(posts(instance)[0].body), { agent: 'codex', field: 'model', value: 'chatgpt' });
  assert.equal(instance.run('ui.status.agents[0].model'), 'chatgpt');
});

test('unchanged model is a no-op; fresh choices and disconnected agents go to Magpie', async () => {
  const state = { ready: true, agents: [{ ...codex(), connected: true, model: 'acu/auto', modelOptions: [{ value: 'acu/auto' }, { value: 'chatgpt' }] }] };
  const instance = await setup(state);
  await instance.run('setAgentModel("codex", "acu/auto")');
  await instance.run('setAgentModel("codex", "unexpected")');
  state.agents[0].connected = false;
  await instance.run('setAgentModel("codex", "chatgpt")');
  assert.deepEqual(posts(instance).map(call => JSON.parse(call.body).value), ['unexpected','chatgpt']);
});

test('model change must verify the native response and never claims failed writes succeeded', async () => {
  const instance = await setup({ ready: true, agents: [{ ...codex(), connected: true, model: 'old', modelOptions: [{ value: 'new' }] }] }, async route => route === '/api/set' ? { body: { agents: [{ id: 'codex', wired: true, fields: [{ key: 'model', value: 'old' }] }] } } : undefined);
  await instance.run('setAgentModel("codex", "new")');
  assert(instance.elements.toast.textContent.includes('ACU内核尚未确认所选模型'));
  assert.equal(instance.run('ui.applying'), false);
});

test('one click previews options, and only confirmation configures selected agents', async () => {
  const state = { ready: true, agents: [codex(), { id: 'workbuddy', name: 'WorkBuddy', detected: true, connected: true }] };
  const instance = await setup(state, async (route, options) => {
    if (route !== '/runtime/agents/configure') return;
    const input = JSON.parse(options.body);
    state.agents.find(agent => agent.id === input.agent).connected = true;
    return { body: { agents: [{ id: input.agent, wired: true }] } };
  });
  await instance.run('applyAgents()');
  assert.equal(posts(instance).length, 0);
  assert(instance.elements.overlay.innerHTML.includes('确认配置'));
  assert(instance.elements.overlay.innerHTML.includes('data-setup-agent="codex"'));
  assert(!instance.elements.overlay.innerHTML.includes('role="switch"'));
  assert.equal(instance.run('ui.setup.model'), 'acu-auto');
  await instance.run('confirmSetup()');
  assert.deepEqual(posts(instance).map(call => call.route), ['/runtime/agents/configure', '/runtime/capabilities/prepare', '/runtime/models/recommendations/sync']);
  assert.deepEqual(JSON.parse(posts(instance)[0].body), { agent: 'codex', provider: 'acu-runtime', model: 'acu-auto', auxiliary: false });
  assert.equal(instance.run('ui.selected.has("codex")'), false);
});

test('a preserved Codex connection only syncs its own source suffix after confirmed setup and never waits', async () => {
  let finishLabels;
  const labels = new Promise(resolve => { finishLabels = resolve; });
  const instance = await setup({ ready: true, desktop: true, agents: [{ ...codex(), connected: true }] }, async route => {
    if (route === '/api/settings') return { body: { agentSuffix: { codex: 'off', workbuddy: 'off' } } };
    if (route === '/api/settings/agent-suffix') return labels;
    if (route === '/runtime/models/recommendations/sync') return { ok: false, status: 409, body: { error: '模型清单暂不可用' } };
  });
  const labelCalls = () => instance.calls.filter(call => call.route === '/api/settings' || call.route === '/api/settings/agent-suffix');
  await instance.run('refresh(false, true)');
  assert.equal(labelCalls().length, 0, 'startup and polling must not sync labels');
  instance.select('codex', true);
  await instance.run('applyAgents()');
  assert.equal(labelCalls().length, 0, 'preview must not sync labels');
  await instance.run('confirmSetup()');
  assert.equal(instance.run('ui.applying'), false);
  assert.equal(instance.run('ui.results.find(result => result.id === "codex").ok'), true);
  assert.deepEqual(JSON.parse(posts(instance).find(call => call.route === '/runtime/agents/configure').body), { agent: 'codex', provider: 'acu-runtime', model: '', auxiliary: false, preserve: true });
  assert.deepEqual(labelCalls().map(call => [call.method, call.route, call.body && JSON.parse(call.body)]), [
    ['GET', '/api/settings', undefined], ['POST', '/api/settings/agent-suffix', { agent: 'codex', mode: 'on' }],
  ]);
  assert(!posts(instance).some(call => /model-labels|\/provider\/name/.test(call.route)));
  const before = instance.run('JSON.stringify(ui.results)');
  finishLabels({ ok: false, status: 503, body: { error: '标签失败' } });
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(instance.run('JSON.stringify(ui.results)'), before);
  assert(!instance.elements.toast.textContent?.includes('标签失败'));
});

test('one-click WorkBuddy setup does not touch model names or suffix settings', async () => {
  const instance = await setup({ ready: true, agents: [{ id: 'workbuddy', name: 'WorkBuddy', detected: true }] });
  await instance.run('applyAgents()');
  await instance.run('confirmSetup()');
  assert.equal(instance.run('ui.results.find(result => result.id === "workbuddy").ok'), true);
  assert(!instance.calls.some(call => /model-labels|\/provider\/name|\/api\/settings/.test(call.route)));
});

test('cancelling the configuration dialog never writes any configuration', async () => {
  const instance = await setup({ ready: true, agents: [codex()] });
  await instance.run('applyAgents()');
  instance.run('closeOverlay()');
  await instance.run('confirmSetup()');
  assert.equal(posts(instance).length, 0);
  assert.equal(instance.elements.overlay.innerHTML, '');
});

test('dialog model and auxiliary switches are sent exactly as chosen', async () => {
  const instance = await setup({ ready: true, agents: [codex()] }, async route => route === '/runtime/agents/configure' ? { body: { agents: [{ id: 'codex', wired: true }] } } : undefined);
  await instance.run('applyAgents()');
  instance.listeners.overlay.change({ target: { id: 'setup-model', value: 'gpt-6.1-sol' } });
  instance.listeners.overlay.change({ target: { id: 'setup-auxiliary', checked: true } });
  await instance.run('confirmSetup()');
  assert.equal(JSON.parse(posts(instance)[0].body).model, 'gpt-6.1-sol');
  assert.equal(JSON.parse(posts(instance)[0].body).auxiliary, false);
  assert.equal(JSON.parse(posts(instance).find(c=>c.route==='/runtime/agents/configure-roles').body).auxiliary,true);
});

test('dialog Agent switches can include an already connected WorkBuddy', async () => {
  const instance = await setup({ ready: true, agents: [codex(), { id: 'workbuddy', name: 'WorkBuddy', detected: true, connected: true }] });
  await instance.run('applyAgents()');
  instance.listeners.overlay.change({ target: { dataset: { setupAgent: 'workbuddy' }, checked: true } });
  assert.equal(instance.run('ui.setup.agents.has("workbuddy")'), true);
  assert(instance.elements.overlay.innerHTML.includes('保留现有模型'));
});

test('deleting a local Key removes its check and blocks setup on the next poll', async () => {
  const state = { ready: true, agents: [codex()], connection: connected() };
  const instance = await setup(state);
  assert(instance.elements.app.innerHTML.includes('quick-check complete'));
  state.connection = { known: true, configured: false, choices: [] };
  await instance.run('refresh(false, true)');
  assert(!instance.elements.app.innerHTML.includes('quick-check complete'));
  await instance.run('applyAgents()');
  assert.equal(instance.run('ui.setup'), null);
  assert.equal(posts(instance).length, 0);
});

test('a revoked remote Key cannot retain a check merely because it is stored', async () => {
  const connection = { ...connected(), configured: false, error: 'Key 已失效，请更换' };
  const instance = await setup({ ready: true, connection, agents: [codex()] });
  assert(!instance.elements.app.innerHTML.includes('quick-check complete'));
  assert(instance.elements.app.innerHTML.includes('Key 已失效'));
  assert.equal(instance.run('activeChoice()'), undefined);
});

test('a deleted selected Key is not silently replaced with a different Key', async () => {
  const state = { ready: true, connection: connected() };
  const instance = await setup(state);
  instance.change({ id: 'quick-key', value: 'local:acu-runtime' });
  state.connection = { known: true, configured: true, provider: 'other', choices: [{ id: 'other', name: 'Other ACU', models: ['acu-auto'] }] };
  await instance.run('refresh(false, true)');
  assert.equal(instance.run('activeChoice()'), undefined);
});

test('status read failures clear a previously connected indicator', async () => {
  let failed = false;
  const instance = await setup({ ready: true }, async route => failed && route === '/runtime/status' ? { ok: false, body: { error: 'Connection unavailable' } } : undefined);
  failed = true;
  await instance.run('refresh(false, true)');
  assert(!instance.elements.app.innerHTML.includes('quick-check complete'));
  assert(instance.elements.app.innerHTML.includes('已保存 ACU 连接'));
  assert.equal(instance.run('activeChoice().id'), 'acu-runtime');
});

test('an expired website login is visible even when kernel status includes an error', async () => {
  const state = { ready: true, desktop: true, agents: [codex()] };
  const instance = await setup(state);
  Object.assign(state, { ready: false, error: '内核未连接', agents: [], connection: { known: false },
    account: { loggedIn: true, needsLogin: true, error: '官网登录已过期；已配置的 API Key 不受影响。' } });
  await instance.run('refresh(false, true)');
  const html = instance.elements.app.innerHTML;
  for (const text of ['内核未连接', '重新登录 ACU', '官网登录已过期', '已保存 ACU 连接', '上次检测']) assert(html.includes(text), text);
  for (const text of ['正在准备 ACU', '正在检测应用', '安装并配置 ChatGPT']) assert(!html.includes(text), text);
});

test('confirmed setup keeps progress across tray navigation and leaves a retryable result after a busy gateway', async () => {
  const state = { ready: true, desktop: true, agents: [codex()] };
  let release;
  const waiting = new Promise(resolve => { release = resolve; });
  const instance = await setup(state, async route => {
    if (route !== '/runtime/agents/configure') return;
    await waiting;
    return { ok: false, status: 409, body: { error: '本机网关仍有请求或工具在运行；未更改 Codex 配置' } };
  });
  await instance.run('applyAgents()');
  assert.equal(instance.calls.filter(c => c.route === '/runtime/models/prepare').length, 0);
  const run = instance.run('confirmSetup()');
  const agents = state.agents;
  Object.assign(state, { ready:false, routePhase:'等待现有请求结束', agents:[], connection:{known:false},
    account:{loggedIn:false, needsLogin:true, error:'登录已失效'} });
  await instance.run('refresh(false, true)');
  instance.listeners.window['acu:show-main']({detail:'view=overview'});
  const pending = instance.elements.app.innerHTML;
  for (const text of ['等待现有请求结束', '已保存 ACU 连接', '登录已失效', '上次检测']) assert(pending.includes(text), text);
  for (const text of ['正在准备 ACU', '正在检测应用', '安装其他 Agent', '首次下载约 1 GB']) assert(!pending.includes(text), text);
  Object.assign(state, { ready:true, routePhase:'', agents, connection:connected(), account:{loggedIn:true} });
  release(); await run;
  assert(instance.elements.app.innerHTML.includes('未更改 Codex 配置'));
  assert(instance.elements.app.innerHTML.includes('重试未完成应用'));
  assert(!instance.calls.some(c => c.route === '/runtime/models/prepare'));
});

for (const platform of ['darwin','windows']) test(`${platform}: native setup precedes optional catalog and survives its failure`, async () => {
  const agents = [codex(), {id:'workbuddy',name:'WorkBuddy',detected:true}];
  const instance = await setup({ready:true, desktop:true, platform, agents}, (route, options) => {
    if (route === '/runtime/agents/configure') return {body:{agents:[{id:JSON.parse(options.body).agent,wired:true}]}};
    if (route === '/runtime/models/prepare') return {ok:false,status:409,body:{error:'目录暂不可用'}};
    if (route === '/kernel/api/agent-models/codex') return {ok:false,status:503,body:{error:'无法读取模型列表'}};
    if (route === '/runtime/capabilities/prepare') return {body:{id:1,phase:'complete',message:'工具已就绪'}};
  });
  await instance.run('applyAgents()');
  await instance.run('confirmSetup()');
  const order = instance.calls.filter(c => c.method === 'POST').map(c => c.route);
  assert.deepEqual(order.slice(0,4), ['/runtime/agents/configure','/runtime/agents/configure','/runtime/capabilities/prepare','/runtime/models/prepare']);
  for (const {id} of agents) assert.equal(instance.run(`ui.results.find(r=>r.id==="${id}").ok`),true);
  assert.equal(instance.run('ui.results.find(r=>r.id==="推荐模型").ok'),false);
  assert(order.includes('/runtime/capabilities/prepare'));
});

test('background polling does not recreate the page when state is unchanged', async () => {
  const instance = await setup({ ready: true });
  instance.elements.app.innerHTML = 'unchanged DOM marker';
  await instance.run('refresh(false, true)');
  assert.equal(instance.elements.app.innerHTML, 'unchanged DOM marker');
});

test('polling preserves in-progress dialog selections', async () => {
  const state = { ready: true, agents: [codex()] };
  const instance = await setup(state);
  await instance.run('applyAgents()');
  instance.run('ui.setup.model = "gpt-6.1-sol"');
  state.connection = { known: true, configured: false, choices: [] };
  await instance.run('refresh(false, true)');
  assert.equal(instance.run('ui.setup.model'), 'gpt-6.1-sol');
  assert(instance.elements.overlay.innerHTML.includes('确认配置'));
});

test('partial failures do not undo successful Agent configuration', async () => {
  const state = { ready: true, agents: [codex(), { id: 'claude', name: 'Claude Code', detected: true }] };
  const instance = await setup(state, async (route, options) => {
    if (route !== '/runtime/agents/configure') return;
    if (JSON.parse(options.body).agent === 'claude') return { ok: false, body: { error: 'fixture write failure' } };
    state.agents[0].connected = true;
    return { body: { agents: [{ id: 'codex', wired: true }] } };
  });
  await instance.run('applyAgents();');
  await instance.run('confirmSetup()');
  assert(instance.elements.app.innerHTML.includes('fixture write failure'));
  assert.equal(instance.run('ui.selected.has("codex")'), false);
  assert.equal(instance.run('ui.selected.has("claude")'), true);
  assert(!posts(instance).some(call => call.route.includes('disconnect')));
});

test('repeated confirmations cannot start concurrent writes', async () => {
  let release;
  const waiting = new Promise(resolve => { release = resolve; });
  const instance = await setup({ ready: true, agents: [codex()] }, async route => {
    if (route !== '/runtime/agents/configure') return;
    await waiting;
    return { body: { agents: [{ id: 'codex', wired: true }] } };
  });
  await instance.run('applyAgents()');
  const first = instance.run('confirmSetup()');
  await instance.run('confirmSetup()');
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(posts(instance).length, 1);
  release(); await first;
});

test('native setup failure still blocks that Agent', async () => {
  const instance = await setup({ ready: true, agents: [codex()] }, async route => route === '/runtime/agents/configure' ? { ok:false, status:409, body:{error:'ACU内核尚未确认所选接入配置'} } : undefined);
  await instance.run('applyAgents()'); await instance.run('confirmSetup()');
  assert.equal(instance.run('ui.results[0].ok'), false);
  assert.equal(instance.run('ui.results[0].message'), 'ACU内核尚未确认所选接入配置');
});

test('account dropdown selection prepares a Key without writing Agent files', async () => {
  const instance = await setup({ ready: true }, async route => route === '/runtime/connection' ? { body: { ok: true } } : undefined);
  instance.change({ id: 'quick-key', value: 'account:9' });
  await new Promise(resolve => setImmediate(resolve));
  assert.deepEqual(posts(instance).map(call => [call.route, call.body]), [['/runtime/connection', '{"id":9}']]);
});

test('account page is management only, without a duplicated numbered step', async () => {
  const instance = await setup({ ready: true });
  instance.run('ui.page="connection"; render()');
  assert(instance.elements.app.innerHTML.includes('管理连接'));
  assert.equal(instance.run('ui.page'), 'overview');
  assert(!instance.elements.app.innerHTML.includes('data-page="connection"'));
  assert(!instance.elements.app.innerHTML.includes('第 1 步'));
});






test('workbench omits local routing choices but preserves the exact active advanced value', async () => {
  const agent = { ...codex(), connected: true, model: 'acu-runtime/gpt-6.1-sol', modelOptions: [
    { value: 'auto/sol', ref: 'auto/sol', label: 'Sol', group: 'Routing groups' },
    { value: 'special-route', ref: 'smart/sol', label: 'Smart Sol' },
    { value: 'acu-runtime/claude-opus-5-5', ref: 'acu-runtime/claude-opus-5-5', label: 'Claude Opus 5.5', group: 'ACU' },
    { value: 'acu-runtime/glm-5.3-flash', ref: 'acu-runtime/glm-5.3-flash', label: 'GLM-5.3-Flash', group: 'ACU' },
    { value: 'acu-runtime/gpt-6.1-sol', ref: 'acu-runtime/gpt-6.1-sol', label: 'Sol', group: 'ACU' },
    { value: 'native-sol', label: 'Sol', group: 'OpenAI' }
  ] };
  const instance = await setup({ ready: true, connection: { known: true, configured: true, provider: 'acu-runtime', choices: [{ id: 'acu-runtime', name: 'ACU', models: ['acu-auto', 'gpt-6.1-sol', 'glm-5.3-flash', 'claude-opus-5-5'] }] }, agents: [agent], routingGroups: [{ ref: 'smart/sol' }] });
  let html = instance.run('agentModelSelect(ui.status.agents[0])');
  assert(!html.includes('value="auto/sol"'));
  assert(!html.includes('value="special-route"'));
  assert(html.includes('Sol · ACU'));
  assert(html.includes('Sol · Codex 原生'));
  assert(html.indexOf('label="推荐模型 · ACU"') < html.indexOf('GLM-5.3-Flash · ACU'));
  assert(html.indexOf('Claude Opus 5.5 · ACU') < html.indexOf('GLM-5.3-Flash · ACU'));
  assert(html.indexOf('推荐模型 · ACU') < html.indexOf('Codex 原生'));
  agent.model = 'special-route';
  html = instance.run('agentModelSelect(ui.status.agents[0])');
  assert(html.includes('value="special-route" selected'));
  assert(html.includes('当前高级配置'));
  assert(!html.includes('Routing groups'));
  assert.equal(posts(instance).length, 0);
});

test('ordinary inventory excludes routing groups and bulk actions preserve their visibility', async () => {
  const catalog = inventory();
  catalog.models.push({ id: 'auto/hidden', name: 'Hidden route', group: 'Routing groups', hidden: true });
  const instance = await setup({ ready: true, agents: [{ ...codex(), connected: true, catalog }] });
  instance.run('openModelInventory("codex")');
  const html = instance.elements.overlay.innerHTML;
  assert(!html.includes('data-model-id="auto/image"'));
  assert(!html.includes('Routing groups'));
  assert(!html.includes('自动选择'));
  instance.run('bulkInventory("codex", "hide"); bulkInventory("codex", "hide")');
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(posts(instance).length, 0);
  const payload = instance.run('inventoryOperations()[0]');
  assert(!payload.hidden.includes('auto/image'));
  assert(payload.hidden.includes('auto/hidden'));
});


test('recommendations do not rewrite native model visibility', async () => {
  const instance = await setup({ ready: true, agents: [codex()] }, async (route, options) => {
    if (route === '/kernel/api/agent-models/codex' && !options.method) return { body: { models: [
      { id: 'acu-runtime/gpt-6.1-sol', hidden: true },
      { id: 'acu-runtime/gpt-image-1' },
      { id: 'acu-runtime/old-active', inUse: true },
      { id: 'auto/image' }, { id: 'other/hidden', hidden: true }
    ] } };
  });
  await instance.run('configureAgent("codex")');
  assert(!posts(instance).some(call=>call.route.startsWith('/kernel/api/agent-models/')));
  assert.equal(instance.run('recommendedModels({ models: ["gpt-image-1", "gpt-6.1-sol", "glm-5.3-flash"] }).length'), 0);
});

test('DeepSeek Flash and Pro are both recommended while legacy variants are omitted', async () => {
  const instance = await setup({ ready: true, agents: [codex()] });
  const models = instance.run('recommendedACUModels');
  assert(models.includes('deepseek-v4-pro'));
  assert(models.includes('deepseek-v4.1-flash'));
  assert(!models.includes('deepseek-v4.1-flash-1017'));
  assert(!models.includes('deepseek-v4-flash'));
});

test('Fable 5.2 is recommended ahead of 5.1 and respects the account model list', async () => {
  const instance = await setup({ ready: true, agents: [codex()] });
  assert.equal(instance.run('recommendedModels({ models: ["claude-fable-5", "claude-fable-5-1", "claude-opus-5-5"] }).join(",")'), 'claude-opus-5-5');
  assert.equal(instance.run('recommendedModels({ models: ["claude-fable-5-1", "claude-fable-5-2"] }).join(",")'), 'claude-fable-5-2');
  assert.equal(instance.run('recommendedModels({ models: ["claude-fable-5"] }).length'), 0);
  const options = [
    {value:'acu-runtime/claude-fable-5',ref:'acu-runtime/claude-fable-5',label:'Fable 5'},
    {value:'acu-runtime/claude-fable-5-1',ref:'acu-runtime/claude-fable-5-1',label:'Fable 5.1'},
  ];
  instance.run('ui.status.connection.choices[0].models = ["claude-fable-5", "claude-fable-5-1"]');
  instance.run(`ui.status.agents[0].modelOptions = ${JSON.stringify(options)}`);
  const html = instance.run('agentModelSelect(ui.status.agents[0])');
  assert(html.includes('value="acu-runtime/claude-fable-5-1"'));
  assert(html.includes('value="acu-runtime/claude-fable-5"'));
  instance.run('ui.status.agents[0].model = "acu-runtime/claude-fable-5"');
  const selected = instance.run('agentModelSelect(ui.status.agents[0])');
  assert(selected.includes('value="acu-runtime/claude-fable-5" selected'));
  assert.equal(posts(instance).length, 0);
});

test('new frontier Gemini models and Fable 5.2 are recommended in the saved deterministic order', async () => {
  const instance = await setup({ready:true,agents:[codex()]});
  const models=['acu-auto','claude-fable-5-2','claude-opus-5-5','deepseek-v4.1-flash','gemini-4-hydrogen','gpt-6.2-astra','gpt-6.2-sol'];
  assert.equal(instance.run('recommendedModels({models:'+JSON.stringify(models.slice().reverse())+'}).join(",")'),models.join(','));
  assert.equal(instance.run('recommendedModels({models:["gemini-4-hydrogen","gpt-6-astra","claude-fable-5-2"]}).join(",")'),'claude-fable-5-2,gemini-4-hydrogen');
  assert.equal(instance.run('recommendedModels({models:["gemini-4-carbon","gemini-4-argon","gemini-4-future","unknown"]}).length'),0);
});

test('the recommendation set keeps independent Terra, Luna, Haiku and Pro tiers', async () => {
  const instance = await setup({ready:true,agents:[codex()]});
  const models = instance.run('recommendedACUModels');
  for (const model of ['gpt-6.1-terra','gpt-6-luna','claude-haiku-5-5','deepseek-v4-pro','glm-5.3','kimi-k3.1-pro','grok-4.7']) assert(models.includes(model), model);
  assert(!models.includes('gpt-6.1-sol'));
});

test('Carbon can be enabled manually from all models and stays outside recommendations', async () => {
  const carbon = 'acu-runtime/gemini-4-carbon';
  const choice = { ...connected().choices[0], models: ['acu-auto', 'gemini-4-carbon'] };
  const agent = { ...codex(), connected: true, catalog: { models: [
    { id: 'acu-runtime/acu-auto' }, { id: carbon, hidden: true, kept: true },
  ] }, modelOptions: [...codex().modelOptions, { value: carbon, ref: carbon }] };
  const instance = await setup({ready:true,connection:{...connected(),choices:[choice]},agents:[agent]});
  const select = instance.run('agentModelSelect(ui.status.agents[0])');
  assert(!select.includes(carbon));
  instance.run('openModelInventory("codex"); toggleModelVisibility("codex","acu-runtime/gemini-4-carbon")');
  assert.equal(instance.run('ui.inventoryEditor.catalog.models[1].hidden'), false);
  await instance.run('saveInventoryDraft()');
  assert.deepEqual(JSON.parse(posts(instance).at(-1).body).operations, [{ hidden: [], widen: [carbon] }]);
});

for (const model of ['gpt-6.2-sol', 'gpt-6.2-astra']) for (const agentID of ['codex', 'claude', 'hermes', 'workbuddy']) {
  test(`${agentID} one-click configuration exposes and saves exact ${model} without offering models absent from the Key`, async () => {
    const choice = { id: 'acu-runtime', name: 'ACU', models: ['acu-auto', model, 'gpt-6.1-sol'] };
    const agent = { id: agentID, name: agentID, detected: true, connected: false, modelOptions: choice.models.map(id => ({ value: `acu-runtime/${id}`, ref: `acu-runtime/${id}` })) };
    const instance = await setup({ ready: true, connection: { known: true, configured: true, provider: choice.id, choices: [choice] }, agents: [agent] }, async (route, options) => {
      if (route === '/runtime/agents/configure') return { body: { agents: [{ id: agentID, wired: true }] } };
      if (route === `/kernel/api/agent-models/${agentID}` && !options.method) return { body: { models: choice.models.map(id => ({ id: `acu-runtime/${id}`, hidden: id === 'gpt-6.1-sol' })) } };
      if (route === '/runtime/capabilities') return { body: capabilityFixture() };
    });
    await instance.run(`configureAgent("${agentID}")`);
    assert(instance.elements.overlay.innerHTML.includes(model));
    const other = model === 'gpt-6.2-sol' ? 'gpt-6.2-astra' : 'gpt-6.2-sol';
    assert(!instance.elements.overlay.innerHTML.includes(other));
    if (agentID !== 'workbuddy') instance.listeners.overlay.change({ target: { id: 'setup-model', value: model } });
    await instance.run('confirmSetup()');
    const configured = JSON.parse(posts(instance).find(call => call.route === '/runtime/agents/configure').body);
    assert.equal(configured.model, agentID === 'workbuddy' ? 'acu-auto' : model);
    assert(!posts(instance).some(call=>call.route===`/kernel/api/agent-models/${agentID}`));
  });
}

test('single-agent confirmation preserves the default unless the user explicitly picks a model', async () => {
  const agent = {...codex(), connected:true, model:'acu-runtime/acu-auto'};
  const instance = await setup({ready:true, agents:[agent]}, (route, options) => {
    if (route !== '/runtime/agents/configure') return;
    const body = JSON.parse(options.body);
    if (!body.preserve) agent.model = `acu-runtime/${body.model}`;
    return {body:{agents:[{id:'codex',wired:true}]}};
  });
  await instance.run('configureAgent("codex")');
  assert.match(instance.elements.overlay.innerHTML, /<option value="" selected>保留当前模型/);
  await instance.run('confirmSetup()');
  assert.equal(agent.model, 'acu-runtime/acu-auto');
  await instance.run('configureAgent("codex")');
  instance.listeners.overlay.change({target:{id:'setup-model',value:'gpt-6.1-sol'}});
  await instance.run('confirmSetup()');
  assert.equal(agent.model, 'acu-runtime/gpt-6.1-sol');
  assert(!instance.elements.app.innerHTML.includes('data-action="agent-configure"'));
});

for (const agentID of ['codex', 'claude', 'hermes', 'workbuddy']) {
  test(`${agentID} one-click preserves available superseded defaults and auxiliary roles`, async () => {
    const models = ['acu-auto','gpt-6.2-sol','gpt-6.2-astra','gpt-6-sol','gpt-6.1-sol','claude-opus-4-8','claude-opus-5-5','gpt-5.6-sol'];
    const agent = { id:agentID, name:agentID, detected:true, connected:true,
      model: agentID === 'workbuddy' ? '' : 'old-native-option',
      modelOptions:[{value:'old-native-option',ref:'acu-runtime/claude-opus-4-8'}],
      roles:agentID === 'claude' ? [{key:'opus',ref:'acu-runtime/claude-opus-4-8'}] : [],
    };
    const catalog = { models:models.map(id=>({id:'acu-runtime/'+id,hidden:id.startsWith('gpt-6')})).concat([
      {id:'other/claude-opus-4-8'}, {id:'codex/claude-opus-4-8',own:true},
    ]) };
    const instance = await setup({ready:true, connection:{...connected(),choices:[{id:'acu-runtime',models}]}, agents:[agent]}, async(route,options)=>{
      if(route==='/runtime/agents/configure') return {body:{agents:[{id:agentID,wired:true}]}};
      if(route==='/runtime/models/recommendations/sync') return {body:catalog};
      if(route===`/kernel/api/agent-models/${agentID}`&&!options.method)return {body:structuredClone(catalog)};
    });
    instance.run(`ui.selected = new Set(["${agentID}"])`);
    await instance.run('applyAgents()'); instance.run('ui.setup.tools=false'); await instance.run('confirmSetup()');
    const config=JSON.parse(posts(instance).find(call=>call.route==='/runtime/agents/configure').body);
    assert.equal(config.model,'');
    assert.equal(config.preserve,true);
    assert(!posts(instance).some(call=>call.route==='/runtime/agents/configure-roles'));
    assert(!posts(instance).some(call=>call.route==='/runtime/agents/models'));
    assert.equal(instance.run('ui.results[0].ok'),true);
    assert.equal(instance.run('recommendedModels(ui.status.connection.choices[0]).includes("claude-opus-4-8")'),false);
  });
}

test('supersession requires the successor in the Key', async () => {
  const choice={id:'acu-runtime',models:['acu-auto','claude-opus-4-8']};
  const instance=await setup({ready:true,connection:{...connected(),choices:[choice]},agents:[codex()]});
  assert.equal(instance.run('successorACUModel(ui.status.connection.choices[0],"claude-opus-4-8")'),'');
  assert.equal(instance.run('successorACUModel({models:["claude-opus-5-5"]},"claude-opus-4-8")'),'claude-opus-5-5');
});

test('inventory groups actual id-only rows and retains older names in other choices', async () => {
  const old = 'claude-opus-5.5', current = 'claude-opus-5-5', provider = 'acu-runtime';
  for (const [hasCurrent, inUse] of [[true,false],[true,true],[false,false]]) {
    const ids = hasCurrent ? [old,current] : [old];
    const models = ids.map(id => ({id:`${provider}/${id}`, name:id, inUse:id===old && inUse, hidden:id===old && !inUse}));
    models.push({id:`other/${old}`,name:old});
    const agent = {...codex(),catalog:{models}};
    const instance = await setup({ready:true,connection:{...connected(),choices:[{id:provider,models:ids}]},agents:[agent]});
    instance.run('openModelInventory("codex")');
    const html = instance.elements.overlay.innerHTML;
    assert.equal(html.includes(`data-model-id="${provider}/${old}"`), !inUse);
    assert(html.includes(`data-model-id="other/${old}"`));
    if (hasCurrent) assert.match(html,/data-inventory-section>推荐模型<\/li>[\s\S]*?data-model-id="acu-runtime\/claude-opus-5-5"[\s\S]*?data-inventory-section>其他可选<\/li>/);
  }
});

for (const agentID of ['codex', 'claude', 'hermes', 'workbuddy']) for (const only of [false, true]) {
  test(`${agentID} passes scoped sync to Runtime without posting native visibility, only=${only}`, async () => {
    const targets = ['gpt-6.2-sol', 'gpt-6.2-astra', 'gemini-4-argon', 'gemini-4-hydrogen'];
    const models = ['acu-auto', ...targets, 'gemini-4-carbon'];
    const current = 'acu-runtime/acu-auto';
    const agent = { ...codex(), id: agentID, name: agentID, connected: true, model: current };
    const catalog = { only, ownHidden: true, models: [
      { id: current, inUse: true },
      ...targets.map(id => ({ id: 'acu-runtime/' + id, hidden: true, kept: true })),
      { id: 'acu-runtime/gemini-4-carbon', hidden: true, kept: true },
      { id: 'acu-runtime/old-hidden', hidden: true },
      { id: 'other/visible' }, { id: 'other/hidden', hidden: true },
      { id: 'codex/native-hidden', own: true, hidden: true },
    ] };
    const instance = await setup({ ready: true, connection: { known: true, configured: true, provider: 'acu-runtime', choices: [{ id: 'acu-runtime', models }] }, agents: [agent] }, async (route, options) => {
      if (route === '/runtime/agents/configure') return { body: { agents: [{ id: agentID, wired: true }] } };
      if (route === '/runtime/models/prepare') return {body:{added:targets,enabled:models}};
      if (route === '/runtime/models/recommendations/sync') return {body:catalog};
      if (route === `/kernel/api/agent-models/${agentID}` && !options.method) return { body: structuredClone(catalog) };
    });
    instance.run(`ui.selected = new Set(["${agentID}"])`);
    await instance.run('applyAgents();');
    assert(!instance.calls.some(call => call.route === '/runtime/models/prepare'), 'preview must not write');
    instance.run('ui.setup.tools = false');
    await instance.run('confirmSetup()');
    const prep = JSON.parse(instance.calls.find(call => call.route === '/runtime/models/prepare').body);
    assert.deepEqual(prep, {provider:'acu-runtime',agents:[agentID]});
    const sync = JSON.parse(posts(instance).find(call=>call.route==='/runtime/models/recommendations/sync').body);
    assert.equal(sync.agent, agentID);
    assert(!sync.recommended.includes('gemini-4-carbon'));
    assert(!sync.recommended.includes('gemini-4-argon'));
    assert(!('added' in sync));
    assert.equal(JSON.parse(posts(instance).find(call => call.route === '/runtime/agents/configure').body).preserve, true);
    const shown = posts(instance).filter(call=>call.route===`/kernel/api/agent-models/${agentID}`).map(call=>JSON.parse(call.body));
    assert.deepEqual(shown, []);
    assert.equal(instance.run('ui.status.agents[0].model'), current);
    assert.equal(instance.run('ui.results[0].ok'), true);
  });
}

test('WorkBuddy one-click does not attempt to reveal a previously hidden legacy model', async () => {
  const choice = {id:'acu-runtime',name:'ACU',models:['acu-auto','claude-fable-5','claude-fable-5-1']};
  const catalog = {models:[
    {id:'acu-runtime/acu-auto'},
    {id:'acu-runtime/claude-fable-5-1',hidden:true},
    {id:'acu-runtime/claude-fable-5'},
    {id:'acu-runtime/old-active',inUse:true},
    {id:'other/private-model'},
  ]};
  const instance = await setup({ready:true,connection:{known:true,configured:true,provider:choice.id,choices:[choice]},agents:[{id:'workbuddy',name:'WorkBuddy',detected:true,connected:false,modelOptions:[]}]}, async (route, options) => {
    if(route==='/runtime/agents/configure') return {body:{agents:[{id:'workbuddy',wired:true}]}};
    if(route==='/runtime/models/prepare') return {body:{added:['claude-fable-5-1']}};
    if(route==='/kernel/api/agent-models/workbuddy'&&!options.method) return {body:catalog};
    if(route==='/runtime/capabilities') return {body:capabilityFixture()};
  });
  await instance.run('configureAgent("workbuddy")');
  assert(instance.elements.overlay.innerHTML.includes('claude-fable-5-1'));
  await instance.run('confirmSetup()');
  assert(!posts(instance).some(c=>c.route==='/kernel/api/agent-models/workbuddy'));
});

test('repeated WorkBuddy setup requests scoped sync without changing native visibility in the browser', async () => {
  const choice={id:'acu-runtime',name:'ACU',models:['acu-auto','claude-fable-5','claude-fable-5-1']};
  const instance=await setup({ready:true,connection:{known:true,configured:true,provider:choice.id,choices:[choice]},agents:[{id:'workbuddy',name:'WorkBuddy',detected:true,connected:true,modelOptions:[]}]},async(route,options)=>{
    if(route==='/runtime/agents/configure')return {body:{agents:[{id:'workbuddy',wired:true}]}};
    if(route==='/runtime/models/prepare') return {body:{added:['claude-fable-5-1']}};
    if(route==='/kernel/api/agent-models/workbuddy'&&!options.method)return {body:{only:true,models:[
      {id:'acu-runtime/acu-auto'}, {id:'acu-runtime/claude-fable-5-1',hidden:true},
      {id:'acu-runtime/claude-fable-5',inUse:true}, {id:'acu-runtime/old-hidden',hidden:true},
      {id:'other/visible'}, {id:'other/hidden',hidden:true},
    ]}};
    if(route==='/runtime/capabilities')return {body:capabilityFixture()};
  });
  instance.run('ui.selected = new Set(["workbuddy"])');
  await instance.run('applyAgents()');await instance.run('confirmSetup()');
  const configure=posts(instance).find(call=>call.route==='/runtime/agents/configure');
  assert.equal(JSON.parse(configure.body).preserve,true);
  assert(!posts(instance).some(c=>c.route==='/kernel/api/agent-models/workbuddy'));
});

test('desktop settings exposes compatibility update status and the check action', async () => {
  const instance = await setup({ desktop: true, version: '0.1.15', update: { supported: true, phase: 'available', current: '0.1.15', kernel: 'v0.1.3150', release: { version: '0.1.16' } } });
  instance.run('ui.page="settings"; render()');
  const html = instance.elements.app.innerHTML;
  for (const phrase of ['应用更新', '0.1.15', 'v0.1.3150', '0.1.16', '更新并重启', '检查更新']) assert(html.includes(phrase), phrase);
  assert(html.includes('本机 Key 和 Agent 配置会保留'));
  assert(!instance.elements.app.innerHTML.includes('GitHub'));
});

test('Mac settings retains Runtime update controls without duplicate Agent installation information', async () => {
 const instance=await setup({desktop:true,platform:'darwin',version:'0.1.113',update:{supported:true,phase:'available',release:{version:'0.1.114'}}});
 instance.run('ui.page="settings"; render()');
 const html=instance.elements.app.innerHTML;
 assert(!html.includes('Agent 安装与更新'));
 assert(!html.includes('在工作台各 Agent 卡片查看当前版本与可用更新'));
 assert(html.includes('更新并重启'));
});

const capabilityFixture = () => ({ vision: 'native/vision', imageGen: 'off', visionModels: [{ id: 'acu-runtime/gpt-6.1-sol', name: 'GPT Sol' }], imageModels: [], tools: [], searchReady: false, searchURL: '', messages: ['PDF 继续使用应用文件工具'] });

test('bulk setup prepares kernel MCP only for confirmed agents and can opt out', async () => {
  for (const enabled of [true, false]) {
    const instance = await setup({ ready: true, agents: [codex()] }, async route => {
      if (route === '/runtime/agents/configure') return { body: { agents: [{ id: 'codex', wired: true }] } };
      if (route === '/runtime/capabilities') return { body: capabilityFixture() };
    });
    await instance.run('applyAgents()');
    assert.equal(instance.run('ui.setup.tools'), true);
    if (!enabled) instance.listeners.overlay.change({ target: { id: 'setup-tools', checked: false } });
    await instance.run('confirmSetup()');
    const tools = posts(instance).filter(call => call.route === '/runtime/capabilities/prepare');
    assert.equal(tools.length, enabled ? 1 : 0);
    if (enabled) {
      assert.deepEqual(JSON.parse(tools[0].body), { provider: 'acu-runtime', agents: ['codex'], videoOnly:false });
      assert.equal(instance.run('ui.applying'),false);
      assert(instance.elements.app.innerHTML.includes('图片、视频与搜索'));
    }
  }
});

test('capability manager preserves untouched external models and sends only explicit changes', async () => {
  const instance = await setup({ ready: true, agents: [codex()] }, async route => route.startsWith('/runtime/capabilities') ? { body: capabilityFixture() } : undefined);
  await instance.run('openCapabilities()');
  assert.equal(posts(instance).length, 0);
  assert(instance.elements.app.innerHTML.includes('native/vision（当前来源）'));
  assert(instance.elements.app.innerHTML.includes('待配置'));
  instance.listeners.app.change({ target: { dataset: { capability: 'vision' }, value: 'acu-runtime/gpt-6.1-sol' } });
  await instance.run('saveCapabilities()');
  assert.deepEqual(JSON.parse(posts(instance)[0].body), { provider: 'acu-runtime', modelsOnly: true, vision: 'acu-runtime/gpt-6.1-sol' });
});

test('opening capabilities refreshes an old catalog and keeps the selected model', async () => {
 const old={...capabilityFixture(),imageGen:'acu-runtime/image-2.5',imageModels:[{id:'acu-runtime/image-2.5'}]};
 const fresh={...old,imageModels:[...old.imageModels,{id:'acu-runtime/image-2.6'}]};
 const instance=await setup({ready:true,agents:[codex()]},async route=>route==='/runtime/capabilities/refresh'?{body:fresh}:route.startsWith('/runtime/capabilities')?{body:old}:undefined);
 await instance.run('openCapabilities()');
 assert.equal(instance.calls.filter(c=>c.route==='/runtime/capabilities/refresh').length,1);
 assert(instance.elements.app.innerHTML.includes('acu-runtime/image-2.6'));
 assert.equal(instance.run('ui.capabilities.view.imageGen'),'acu-runtime/image-2.5');
 assert(instance.elements.app.innerHTML.includes('data-refresh-capability-models'));
 assert.equal(posts(instance).length,0);
});

test('catalog refresh failure retains cached choices and drafts and can retry', async () => {
 let fail=true;
 const view=capabilityFixture();
 const instance=await setup({ready:true,agents:[codex()]},async route=>route==='/runtime/capabilities/refresh'?(fail?{ok:false,body:{error:'模型列表未更新，请重试'}}:{body:{...view,imageModels:[{id:'new-image'}]}}):route.startsWith('/runtime/capabilities')?{body:view}:undefined);
 await instance.run('openCapabilities()');
 assert(instance.elements.app.innerHTML.includes('模型列表未更新'));
 instance.change({dataset:{capability:'vision'},value:'off'});
 fail=false;await instance.run('refreshCapabilityModels()');
 assert.equal(instance.run('ui.capabilities.draft.vision'),'off');
 assert(instance.elements.app.innerHTML.includes('new-image'));
 assert.equal(instance.run('ui.capabilities.error'),'');
});

test('capability save failure remains visible and retryable', async () => {
  const instance = await setup({ ready: true, agents: [codex()] }, async (route, options) => route.startsWith('/runtime/capabilities') ? options.method === 'POST' ? { ok: false, body: { error: '部分 Agent 写入失败' } } : { body: capabilityFixture() } : undefined);
  await instance.run('openCapabilities()');
  instance.listeners.app.change({ target: { dataset: { capability: 'vision' }, value: 'off' } });
  await instance.run('saveCapabilities()');
  assert(instance.elements.app.innerHTML.includes('部分 Agent 写入失败'));
  assert.equal(instance.run('ui.capabilities.saving'), false);
});

test('free search hides dependency choices and remains automatic on a fresh machine', async () => {
  const view = { ...capabilityFixture(), freeSearchAvailable: false };
  const instance = await setup({ ready: true, agents: [codex()] }, async route => route.startsWith('/runtime/capabilities') ? { body: view } : undefined);
  await instance.run('openCapabilities()');
  const html = instance.elements.app.innerHTML;
  assert(html.includes('通用工具'));
  assert(!html.includes('data-capability="freeSearch"'));
  assert(!html.includes('data-capability-agent'));
  assert(!html.includes('searchURL'));
  for (const phrase of ['uvx', '安装 uv', '需先安装']) assert(!html.includes(phrase), phrase);
  assert(!html.includes('data-capability="freeSearch" checked disabled'));
});


test('configured apps show status and explicit actions without switches or ACU pending warnings', async () => {
 const view = {...capabilityFixture(), freeSearchConfigured: true, tools: ['acu-vision','acu-image','acu-free-search'].map(name => ({name, agents:['codex']}))};
 const instance = await setup({ready:true,agents:[codex()]}, async route => route.startsWith('/runtime/capabilities') ? {body:view} : undefined);
 await instance.run('openCapabilities()');
 const html=instance.elements.app.innerHTML;
 for(const phrase of ['已接入 ✓','一键检查并补齐','使用免费搜索','保存模型设置','高级设置']) assert(html.includes(phrase),phrase);
 for(const phrase of ['3/3','ACU 搜索待配置','扫描件','HTTP','MCP','searchURL']) assert(!html.includes(phrase),phrase);
 assert(html.includes('data-video-enabled'));
 assert(html.includes('data-save-capabilities disabled'));
 await instance.run('saveCapabilities()');assert.equal(posts(instance).length,0);
 await instance.run('configureCapabilities("check")');
 assert.deepEqual(JSON.parse(posts(instance)[0].body),{provider:'acu-runtime',agents:['codex']});
});

test('unified tool check preserves success and retries only the failed agent', async () => {
 const view = {...capabilityFixture(),tools:['acu-vision','acu-image','acu-free-search'].map(name=>({name,agents:['codex']}))};
 let fail=true;
 const instance=await setup({ready:true,agents:[codex(),{id:'claude',name:'Claude Code',detected:true}]},async (route,options)=>route.startsWith('/runtime/capabilities') ? options.method==='POST'&&JSON.parse(options.body).agents[0]==='claude'&&fail?{ok:false,body:{error:'工具写入失败'}}:{body:view}:undefined);
 await instance.run('openCapabilities()');
 assert.equal((instance.elements.app.innerHTML.match(/data-configure-capabilities=/g)||[]).length,1);
 assert(instance.elements.app.innerHTML.includes('data-configure-video-reading'));
 await instance.run('configureCapabilities("check")');
 assert.deepEqual(posts(instance).map(call=>JSON.parse(call.body).agents),[['codex'],['claude']]);
 assert(instance.elements.app.innerHTML.includes('已接入 ✓'));
 assert(instance.elements.app.innerHTML.includes('需要处理'));
 assert(instance.elements.app.innerHTML.includes('工具写入失败'));
 assert(instance.elements.app.innerHTML.includes('data-configure-capabilities="claude"'));
 assert(!instance.elements.app.innerHTML.includes('data-configure-capabilities="codex"'));
 fail=false;await instance.run('configureCapabilities("claude")');
 assert.deepEqual(JSON.parse(posts(instance).at(-1).body).agents,['claude']);
 assert(!instance.elements.app.innerHTML.includes('data-configure-capabilities="claude"'));
 assert(!instance.elements.app.innerHTML.includes('重新配置'));
});

test('desktop automatically prepares missing video reading once and respects explicit disabled preference',async()=>{
 for(const enabled of [true,false]){
  const view={...capabilityFixture(),videoReadingReady:false,videoReadingEnabled:enabled};
  const instance=await setup({desktop:true,ready:true,agents:[{...codex(),connected:true}]},async(route,options)=>route.startsWith('/runtime/capabilities')?{body:view}:undefined);
  await new Promise(resolve=>setImmediate(resolve));
  const writes=()=>posts(instance).filter(call=>call.route==='/runtime/capabilities/prepare'&&JSON.parse(call.body).videoOnly);
  assert.equal(writes().length,enabled?1:0);
  if(enabled)assert.deepEqual(JSON.parse(writes()[0].body),{provider:'acu-runtime',agents:['codex'],videoOnly:true});
  await instance.refresh();await new Promise(resolve=>setImmediate(resolve));
  assert.equal(writes().length,enabled?1:0,'polling must not repeatedly rewrite tool assignments');
 }
});

test('repeated one-click setup preserves connected app model and visibility by default',async()=>{
 const instance=await setup({ready:true,agents:[{...codex(),connected:true}]},async route=>route==='/runtime/agents/configure'?{body:{agents:[{id:'codex',wired:true}]}}:route==='/runtime/capabilities'?{body:capabilityFixture()}:undefined);
 instance.run('ui.selected = new Set(["codex"])');
 await instance.run('applyAgents()');await instance.run('confirmSetup()');
 const writes = posts(instance);
 const configure = writes.findIndex(call=>call.route==='/runtime/agents/configure');
 assert.equal(writes.filter(call=>call.route==='/runtime/agents/configure').length,1);
 assert(configure < writes.findIndex(call=>call.route==='/runtime/models/recommendations/sync'));
 assert(writes.findIndex(call=>call.route==='/runtime/capabilities/prepare') > configure);
 assert.equal(JSON.parse(writes[configure].body).preserve,true);
 assert(!posts(instance).some(call=>call.route==='/kernel/api/agent-models/codex'));
});


test('capability advanced search opens the kernel search section',async()=>{
 const instance=await setup({ready:true,agents:[codex()]},async route=>route.startsWith('/runtime/capabilities')?{body:capabilityFixture()}:undefined);
 await instance.run('openCapabilities()');
 instance.listeners.app.click({target:{closest:selector=>selector==='[data-capability-native]'?{dataset:{capabilityNative:'settings'}}:null}});
 assert(instance.elements.app.innerHTML.includes('iframe'));
 assert(!instance.elements.app.innerHTML.includes('searchList'));
 assert(instance.elements.app.innerHTML.includes('tab=models'));
 assert.equal(posts(instance).length,0);
});

test('custom tool settings are named and tool reconfiguration does not submit model drafts',async()=>{
 const view={...capabilityFixture(),tools:[{name:'acu-vision',agents:['codex'],custom:true}]};
 const instance=await setup({ready:true,agents:[codex()]},async route=>route.startsWith('/runtime/capabilities')?{body:view}:undefined);
 await instance.run('openCapabilities()');
 assert(instance.elements.app.innerHTML.includes('自定义设置'));
 instance.listeners.app.change({target:{dataset:{capability:'vision'},value:'off'}});
 await instance.run('configureCapabilities("check")');
 assert.deepEqual(JSON.parse(posts(instance)[0].body),{provider:'acu-runtime',agents:['codex']});
 assert.equal(instance.run('ui.capabilities.draft.vision'),'off');
});


test('capabilities is a management page with a local model form and two external advanced actions',async()=>{
 const instance=await setup({ready:true,agents:[codex()]},async route=>route.startsWith('/runtime/capabilities')?{body:capabilityFixture()}:undefined);
 await instance.run('openCapabilities()');
 const html=instance.elements.app.innerHTML;
 for(const phrase of ['id="capability-page"','常用模型','data-capability-model-form','返回工作台','模型与搜索设置','工具与应用分配']) assert(html.includes(phrase),phrase);
 assert.equal(instance.elements.overlay.innerHTML,'');
 assert(!html.includes('data-close'));
 assert(html.indexOf('</form>')<html.indexOf('<h2>通用工具</h2>'));
 assert(html.indexOf('</form>')<html.indexOf('<h2>高级设置</h2>'));
 assert.equal((html.match(/data-capability-native=/g)||[]).length,2);
});

test('unsaved model changes can be discarded on return without writing',async()=>{
 const instance=await setup({ready:true,agents:[codex()]},async route=>route.startsWith('/runtime/capabilities')?{body:capabilityFixture()}:undefined);
 await instance.run('openCapabilities()');
 instance.change({dataset:{capability:'vision'},value:'off'});
 instance.run('returnFromCapabilities()');
 assert(instance.elements.overlay.innerHTML.includes('保存模型修改？'));
 assert.equal(instance.run('ui.page'),'capabilities');
 instance.run('ui.capabilityNext()');
 assert.equal(instance.run('ui.page'),'overview');
 assert.equal(posts(instance).length,0);
});

test('returning a model to its saved value clears the draft and leaves without a prompt',async()=>{
 const instance=await setup({ready:true,agents:[codex()]},async route=>route.startsWith('/runtime/capabilities')?{body:capabilityFixture()}:undefined);
 await instance.run('openCapabilities()');
 instance.change({dataset:{capability:'vision'},value:'off'});
 instance.change({dataset:{capability:'vision'},value:'native/vision'});
 instance.run('returnFromCapabilities()');
 assert.equal(instance.run('ui.page'),'overview');assert.equal(instance.elements.overlay.innerHTML,'');
});

test('save before advanced navigation only continues after a successful save',async()=>{
 const instance=await setup({ready:true,agents:[codex()]},async (route,options)=>route.startsWith('/runtime/capabilities')?{body:{...capabilityFixture(),...(route==='/runtime/capabilities'&&options.method==='POST'?{vision:'off'}:{})}}:undefined);
 await instance.run('openCapabilities()');
 instance.change({dataset:{capability:'vision'},value:'off'});
 instance.run('openCapabilityAdvanced("settings")');
 assert(instance.elements.overlay.innerHTML.includes('保存并继续'));
 assert.equal(posts(instance).length,0);
 await instance.run('saveCapabilities()');instance.run('ui.capabilityNext()');
 assert(instance.elements.app.innerHTML.includes('iframe'));
 assert.deepEqual(JSON.parse(posts(instance)[0].body),{provider:'acu-runtime',modelsOnly:true,vision:'off'});
});


test('save-and-leave failure keeps the page and unsaved draft',async()=>{
 const instance=await setup({ready:true,agents:[codex()]},async (route,options)=>route.startsWith('/runtime/capabilities')?options.method==='POST'?{ok:false,body:{error:'保存失败'}}:{body:capabilityFixture()}:undefined);
 await instance.run('openCapabilities()');instance.change({dataset:{capability:'vision'},value:'off'});instance.run('openCapabilityAdvanced("settings")');
 instance.listeners.overlay.click({target:{closest:selector=>selector==='[data-capability-save-leave]'?{}:null}});
 await new Promise(resolve=>setImmediate(resolve));
 assert.equal(instance.run('ui.page'),'capabilities');assert.equal(instance.run('ui.capabilities.draft.vision'),'off');
 assert(instance.elements.app.innerHTML.includes('保存失败'));assert(!instance.elements.app.innerHTML.includes('iframe'));
 assert.equal(instance.elements.overlay.innerHTML,'');
});


test('single-agent tool retry is unavailable before a failure',async()=>{
 const instance=await setup({ready:true,agents:[codex()]},async route=>route.startsWith('/runtime/capabilities')?{body:capabilityFixture()}:undefined);
 await instance.run('openCapabilities()');await instance.run('configureCapabilities("codex")');assert.equal(posts(instance).length,0);
});

test('empty desktop offers domestic install and never installs without a click', async()=>{
 const instance=await setup({ready:true,desktop:true,agents:[]});
 assert(instance.elements.app.innerHTML.includes('安装并配置 WorkBuddy'));
 assert(instance.elements.app.innerHTML.includes('国内官方下载'));
 assert(instance.elements.app.innerHTML.includes('安装并配置 ChatGPT'));
 assert.equal(posts(instance).length,0);
});

test('installed agents keep their existing flow with optional installation collapsed',async()=>{
 const instance=await setup({ready:true,desktop:true,agents:[codex()]});
 const html=instance.elements.app.innerHTML;
 assert(!html.includes('class="agent-install-panel"'));
 assert(html.includes('data-agent-section="install" >'));
 assert(html.includes('安装并配置 WorkBuddy'));
 assert(html.includes('data-agent-section="other" >'));
 assert(html.includes('TapNow'));
 assert(html.includes('data-native-focus="agentsInstall"'));
 assert(html.includes('data-native-tab="mcp"'));
 assert(html.includes('安装工具与 MCP'));
 assert(!instance.run('ui.selected.has("tapnow")'));
 assert.equal(posts(instance).length,0);
});

test('install action supplies selected ACU model and keeps credentials out of request',async()=>{
 const instance=await setup({ready:true,desktop:true,agents:[]},async(route,options)=>route==='/runtime/agents/install'&&options.method==='POST'?{body:{agent:'workbuddy',phase:'downloading',message:'正在下载'}}:undefined);
 await instance.run('installAgent("workbuddy")');
 const call=posts(instance).find(c=>c.route==='/runtime/agents/install');
 assert.deepEqual(JSON.parse(call.body),{agent:'workbuddy',provider:'acu-runtime',model:'acu-auto'});
 assert(!call.body.includes('sk-'));
});

test('supported desktop update stays on its own Agent card, never inside first-install recommendations',async()=>{
 const state={desktop:true,platform:'windows',ready:true,agents:[{id:'workbuddy',name:'WorkBuddy',detected:true}],agentInstall:{agent:'workbuddy',phase:'downloading',update:true,downloaded:50,total:100,message:'verbose download mechanism'}};
 const instance=await setup(state);await instance.refresh();
 assert.equal(instance.run('agentInstallPanel(1)'),'');
 const card=instance.run('agentCard(ui.status.agents[0])');
 assert(card.includes('WorkBuddy · 下载中 50%'));
 assert(card.includes('取消更新'));
 assert(!card.includes('verbose download mechanism'));
 assert(!instance.run('homeUpdates()').includes('ChatGPT · 下载中'));
 assert(!instance.elements.app.innerHTML.includes('安装并配置 WorkBuddy'));
 assert(!instance.elements.app.innerHTML.includes('还没有可用的 Agent'));
});

test('initial install guidance names the selected app and retries that same app',async()=>{
 const instance=await setup({desktop:true,platform:'windows',ready:true,agents:[]});
 instance.run('ui.agentInstall={agent:"codex",phase:"downloading",downloaded:40,total:100}');
 let html=instance.run('agentInstallPanel(0)');
 assert(html.includes('正在安装 ChatGPT'));assert(!html.includes('WorkBuddy'));assert(html.includes('取消安装'));
 instance.run('ui.agentInstall={agent:"codex",phase:"error",message:"下载中断"}');
 html=instance.run('agentInstallPanel(0)');assert(html.includes('重试安装 ChatGPT'));assert(html.includes('data-agent-id="codex"'));assert(!html.includes('WorkBuddy'));
 instance.run('ui.agentInstall={agent:"codex",phase:"complete"}');
 assert.equal(instance.run('agentInstallPanel(1)'),'');
});

test('desktop checks releases once at startup and never installs without confirmation', async()=>{
 const instance=await setup({desktop:true,ready:true,agents:[codex()],update:{supported:true,phase:'idle'}});
 await instance.refresh();await instance.refresh();
 assert.equal(posts(instance).filter(c=>c.route==='/runtime/update/check').length,1);
 assert(!posts(instance).some(c=>c.route==='/runtime/update/install'));
});

test('Mac manual update keeps the downloaded installer actionable', async()=>{
 const state={desktop:true,platform:'darwin',arch:'amd64',ready:true,agents:[codex()],update:{supported:true,phase:'manual',message:'安装包已下载'}};
 const instance=await setup(state);
 assert(instance.run('homeUpdates()').includes('data-action="open-runtime-installer"'));
 assert(instance.run('settingsPage()').includes('打开安装包'));
 assert(!posts(instance).some(c=>c.route==='/runtime/update/check'));
 state.update={supported:true,phase:'error',message:'当前版本仍可使用'};
 await instance.refresh();
 assert(instance.run('settingsPage()').includes('/download/mac-intel'));
});

test('new release notifies once and remains available on homepage after dismissal', async()=>{
 const state={desktop:true,ready:true,agents:[codex()],update:{supported:true,phase:'available',release:{version:'0.1.99',notes:'fixture'}}};
 const instance=await setup(state);
 assert(instance.elements.overlay.innerHTML.includes('更新到 ACU Runtime 0.1.99'));
 assert.equal(posts(instance).length,0);
 instance.run('closeOverlay()');await instance.refresh();
 assert.equal(instance.elements.overlay.innerHTML,'');
 assert(instance.elements.app.innerHTML.includes('更新 Runtime 与内核'));
 assert(instance.elements.app.innerHTML.includes('全部更新'));
 await instance.run('updateAgents([],true)');
 await instance.elements['confirm-action'].onclick();
 assert.equal(posts(instance).filter(c=>c.route==='/runtime/update/install').length,1);
});

test('release notification waits for Agent installation and is shown after completion',async()=>{
 const state={desktop:true,ready:true,agents:[codex()],agentInstall:{agent:'codex',phase:'downloading'},update:{supported:true,phase:'available',release:{version:'0.1.99'}}};
 const instance=await setup(state);
 assert.equal(instance.elements.overlay.innerHTML,'');
 assert.equal(instance.run('ui.notifiedUpdate'),undefined);
 state.agentInstall={agent:'codex',phase:'complete'};
 await instance.refresh();
 assert(instance.elements.overlay.innerHTML.includes('更新到 ACU Runtime 0.1.99'));
 assert(!posts(instance).some(c=>c.route==='/runtime/update/install'));
});

test('Windows settings update follows the updater while the full Runtime status is blocked', async () => {
  const available = { supported: true, phase: 'available', release: { version: '0.1.193' } };
  const state = { desktop: true, platform: 'windows', ready: true, agents: [codex()], update: available };
  let finishStatus;
  let updater = { ...available, phase: 'downloading', downloaded: 0, total: 0 };
  const instance = await setup(state, async (route, options) => {
    if (route === '/runtime/status' && finishStatus) await finishStatus.promise;
    if (route === '/runtime/update/install' && options.method === 'POST') {
      return { status: 202, body: { ...available, phase: 'downloading' } };
    }
    if (route === '/runtime/update') return { body: updater };
  });
  instance.run('closeOverlay(); ui.page = "settings"; render()');
  const updatePanel = instance.elements['settings-runtime-update'] = { innerHTML: '' };
  const button = { dataset: { action: 'install-update' } };
  instance.listeners.app.click({ target: { closest: selector => selector === '[data-action]' ? button : null } });
  assert.match(instance.elements.overlay.innerHTML, /立即更新/);
  assert.equal(posts(instance).length, 0);

  finishStatus = Promise.withResolvers();
  const refresh = instance.refresh();
  const confirm = instance.elements['confirm-action'].onclick();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(posts(instance).filter(call => call.route === '/runtime/update/install').length, 1);
  assert.match(updatePanel.innerHTML, /正在下载更新/);

  updater = { ...updater, downloaded: 1048576, total: -1 };
  await instance.timers.at(-1).callback();
  assert.match(updatePanel.innerHTML, /已下载 1.0 MB/);
  updater = { ...updater, downloaded: 5, total: 10 };
  await instance.timers.at(-1).callback();
  assert.match(updatePanel.innerHTML, /正在下载更新 50%/);
  updater = { ...updater, phase: 'restarting' };
  await instance.timers.at(-1).callback();
  assert.match(updatePanel.innerHTML, /正在更新并重新启动/);
  updater = { ...updater, phase: 'error', message: '无法启动更新安装程序' };
  await instance.timers.at(-1).callback();
  assert.match(updatePanel.innerHTML, /无法启动更新安装程序/);
  finishStatus.resolve();
  await Promise.all([confirm, refresh]);
  assert.match(instance.run('settingsPage()'), /无法启动更新安装程序/);
});

test('Windows settings update surfaces the current Agent installation conflict', async () => {
  const instance = await setup({
    desktop: true, platform: 'windows', ready: true, agents: [codex()],
    agentInstall: { agent: 'workbuddy', phase: 'downloading' },
    update: { supported: true, phase: 'available', release: { version: '0.1.193' } },
  }, async route => route === '/runtime/update/install' ? {
    ok: false, status: 409, body: { error: '请等待 Agent 安装完成后再更新 Runtime' },
  } : undefined);
  instance.run('ui.page = "settings"; render()');
  const button = { dataset: { action: 'install-update' } };
  instance.listeners.app.click({ target: { closest: selector => selector === '[data-action]' ? button : null } });
  assert.match(instance.elements.overlay.innerHTML, /立即更新/);
  await instance.elements['confirm-action'].onclick();
  assert.match(instance.elements.toast.textContent, /请等待 Agent 安装完成后再更新 Runtime/);
});

test('Windows settings update keeps endpoint responses across concurrent full refreshes', async () => {
  const update = { supported: true, phase: 'available', release: { version: '0.1.193' } };
  const state = { desktop: true, platform: 'windows', ready: true, agents: [codex()], update };
  const started = Promise.withResolvers();
  const progress = Promise.withResolvers();
  const instance = await setup(state, route => {
    if (route === '/runtime/update/install') return started.promise;
    if (route === '/runtime/update') return progress.promise;
  });
  const confirm = instance.elements['confirm-action'].onclick();
  await instance.refresh();
  started.resolve({ status: 202, body: { ...update, phase: 'downloading' } });
  await confirm;
  assert.equal(instance.run('ui.status.update.phase'), 'downloading');

  const poll = instance.timers.at(-1).callback();
  await instance.refresh();
  progress.resolve({ body: { ...update, phase: 'downloading', downloaded: 5, total: 10 } });
  await poll;
  assert.equal(instance.run('ui.status.update.downloaded'), 5);
});

test('homepage offers only native confirmed Agent updates and labels Codex CLI explicitly',async()=>{
 const instance=await setup({desktop:true,ready:true,agents:[codex(),{id:'claude',name:'Claude Code',detected:true}]},async route=>route==='/runtime/agents/versions'?{body:{agents:{codex:{version:'1',latest:'2',update:true},claude:{version:'2',latest:'2',update:false}}}}:undefined);
 await instance.run('checkAgentVersions()');
 assert(instance.elements.app.innerHTML.includes('更新 Codex CLI'));
 assert(!instance.elements.app.innerHTML.includes('更新 Claude Code'));
 assert(instance.elements.app.innerHTML.includes('全部更新'));
 assert.equal(posts(instance).length,0);
 await instance.run('updateAgents(["codex"])');
 assert(instance.elements.overlay.innerHTML.includes('Codex CLI'));
 assert.equal(posts(instance).length,0);
 await instance.elements['confirm-action'].onclick();
 assert.equal(posts(instance).filter(c=>c.route==='/kernel/api/agents/cli/codex').length,1);
 assert(!posts(instance).some(c=>c.route.includes('/api/set')||c.route.includes('/runtime/agents/configure')));
});

test('all Agent updates retain individual failures and postpone Runtime restart',async()=>{
 const instance=await setup({desktop:true,ready:true,agents:[codex(),{id:'claude',name:'Claude Code',detected:true}],update:{supported:true,phase:'available',release:{version:'0.1.99'}}},async(route,options)=>route==='/runtime/agents/versions'?{body:{agents:{codex:{version:'1',latest:'2',update:true},claude:{version:'1',latest:'2',update:true}}}}:route==='/kernel/api/agents/cli/codex'&&options.method==='POST'?{ok:false,body:{error:'fixture failed'}}:undefined);
 instance.run('closeOverlay()');await instance.run('checkAgentVersions()');
 await instance.run('updateAgents(["codex","claude"],true)');
 await instance.elements['confirm-action'].onclick();
 assert(posts(instance).some(c=>c.route==='/kernel/api/agents/cli/claude'));
 assert(!posts(instance).some(c=>c.route==='/runtime/update/install'));
 assert(instance.elements.app.innerHTML.includes('fixture failed'));
 assert(instance.elements.app.innerHTML.includes('更新完成'));
});

test('ChatGPT desktop feed cannot create a Runtime update offer or install request',async()=>{
 const instance=await setup({desktop:true,platform:'windows',ready:true,agents:[codex()]},async(route,options)=>route==='/runtime/agents/versions'?{body:{agents:{chatgpt:{version:'26.1106.6628.0',latest:'26.1112.100.0',update:true,installed:true,desktop:true}}}}:route==='/runtime/agents/install'?{body:{agent:'codex',phase:'complete',update:true,message:'official'}}:undefined);
 await instance.run('checkAgentVersions()');
 const html=instance.elements.app.innerHTML;
 assert(!html.includes('更新 ChatGPT 桌面端'));
 assert(!instance.run('homeUpdates()').includes('项可更新'));
 await instance.run('updateAgents(["chatgpt"])');
 assert.equal(instance.elements.overlay.innerHTML,'');
 await instance.run('installAgent("codex",true)');
 assert(!posts(instance).some(c=>c.route==='/runtime/agents/install'));
 assert(!posts(instance).some(c=>c.route.includes('/api/set')||c.route.includes('/agents/configure')));
});
test('current or unconfirmed desktop versions never show an update button',async()=>{
 for(const info of [{version:'26.1106.6628.0',latest:'26.1106.6628.0',update:false,installed:true},{version:'26.1106.6628.0',error:'unavailable',update:false,installed:true}]){
  const instance=await setup({desktop:true,platform:'windows',ready:true,agents:[codex()]},async route=>route==='/runtime/agents/versions'?{body:{agents:{chatgpt:info}}}:undefined);
  await instance.run('checkAgentVersions()');
  assert(!instance.elements.app.innerHTML.includes('更新 ChatGPT 桌面端 ·'));
 }
});

test('supported desktop update clears old offer and completion banner without restarting Runtime',async()=>{
 let installed=false;
 const state={desktop:true,platform:'windows',ready:true,agents:[{id:'workbuddy',name:'WorkBuddy',detected:true}]};
 const instance=await setup(state,async route=>route==='/runtime/agents/versions'?{body:{agents:{'workbuddy-desktop':{version:installed?'2.0':'1.0',latest:'2.0',update:!installed,installed:true,desktop:true}}}}:route==='/runtime/agents/install'?(installed=true,{body:{agent:'workbuddy',phase:'complete',update:true,message:'WorkBuddy 已更新'}}):undefined);
 await instance.run('checkAgentVersions()');
 await instance.run('updateAgents(["workbuddy-desktop"])');await instance.elements['confirm-action'].onclick();
 assert(!instance.elements.app.innerHTML.includes('更新 ChatGPT 桌面端 ·'));
 assert(!instance.elements.app.innerHTML.includes('更新完成，请按应用提示重新打开'));
 assert(instance.elements.app.innerHTML.includes('WorkBuddy 桌面端 2.0 · 已是最新'));
 assert(!instance.run('homeUpdates()').includes('已更新至'));
 state.agentInstall={agent:'workbuddy',phase:'complete',update:true,message:'old completion'};
 await instance.refresh();
 assert(!instance.run('homeUpdates()').includes('old completion'),'status polling must not revive completion banner');
 assert(!posts(instance).some(c=>c.route==='/runtime/desktop/quit'||c.route==='/runtime/update/install'));
});

test('retired ChatGPT desktop failure does not revive update prompts on polling',async()=>{
 const state={desktop:true,platform:'windows',ready:true,agents:[codex()],agentInstall:{agent:'codex',phase:'error',update:true,message:'新版安装包未同步'}};
 const instance=await setup(state);await instance.refresh();
 assert(!instance.elements.app.innerHTML.includes('新版安装包未同步'));
 assert(!instance.elements.app.innerHTML.includes('重试更新'));
 assert(!instance.elements.app.innerHTML.includes('更新 ChatGPT'));
});

test('network changes never create ChatGPT desktop update prompts',async()=>{
 let offline=false;
 const instance=await setup({desktop:true,platform:'windows',ready:true,agents:[codex()]},async route=>route==='/runtime/agents/versions'?{body:{agents:{chatgpt:offline?{version:'26.1106.6628.0',installed:true,desktop:true,update:false,error:'最新版本暂时无法确认'}:{version:'26.1106.6628.0',latest:'26.1111.2228.0',installed:true,desktop:true,update:true}}}}:undefined);
 await instance.run('checkAgentVersions()');offline=true;await instance.run('checkAgentVersions()');
 assert(!instance.elements.app.innerHTML.includes('26.1106.6628.0 → 26.1111.2228.0'));
 assert(!instance.elements.app.innerHTML.includes('最新版本暂时无法确认'));
 assert(!instance.elements.app.innerHTML.includes('已是最新'));
});

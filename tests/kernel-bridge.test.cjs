const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const vm = require('node:vm');
const source = fs.readFileSync(path.join(__dirname, '../web/kernel-bridge.js'), 'utf8');

function setup(action = '', connected = true, agent = 'codex', modelsAvailable = true, detachedEntry = false) {
  const callbacks = new Map();
  const clicks = [];
  const notes = [];
  let sequence = 0;
  let expanded = false;
  const control = name => ({ onclick() {}, click() { clicks.push(name); if (name === 'details') expanded = true; } });
  const target = {
    classList: { add() {} }, scrollIntoView() {},
    append() { clicks.push('attach-native-entry'); },
    querySelector(selector) {
      if (selector === '.ag-conn[aria-checked="true"]' && connected) return control('native-disconnect-confirmation');
      if (selector === '.ag-link[aria-expanded="false"]' && !expanded && !detachedEntry) return control('details');
      if (selector === '.ag-models' && expanded && modelsAvailable) return control('model-picker');
      return null;
    },
  };
  vm.runInNewContext(source, {
    URLSearchParams, Node: { TEXT_NODE: 3, ELEMENT_NODE: 1 }, NodeFilter: { SHOW_TEXT: 4 },
    ...(detachedEntry ? { state: { agents: [{ id: agent, models: { listed: 3 } }] }, modelsEntry: () => control('model-picker') } : {}),
    location: { search: `?acu-view=agents&acu-agent=${agent}&acu-action=${action}` },
    document: {
      body: { dataset: {}, classList: { add() {} }, prepend: element => notes.push(element.textContent) },
      getElementById: () => ({ hidden: false }),
      querySelector: selector => selector.includes('.row.agent') ? target : null,
      querySelectorAll: () => [],
      createTreeWalker: () => ({ nextNode: () => false }),
      createElement: () => ({ setAttribute() {} }),
    },
    MutationObserver: class { observe() {} disconnect() {} },
    setInterval: callback => { callbacks.set(++sequence, callback); return sequence; },
    clearInterval: id => callbacks.delete(id),
  });
  return { clicks, notes, tick: () => [...callbacks.values()].forEach(callback => callback()) };
}

test('stopping opens the existing native confirmation, never directly disconnects', () => {
  const instance = setup('disconnect');
  instance.tick();
  instance.tick();
  assert.deepEqual(instance.clicks, ['native-disconnect-confirmation']);
  assert.deepEqual(instance.notes, []);
});

test('model settings expands the native Agent component without toggling its route', () => {
  const instance = setup();
  instance.tick(); instance.tick(); instance.tick();
  assert.deepEqual(instance.clicks, ['details']);
});

test('model inventory opens the original picker exactly once without connecting the Agent', () => {
  for (const connected of [true, false]) {
    const instance = setup('models', connected);
    for (let index = 0; index < 45; index++) instance.tick();
    assert.deepEqual(instance.clicks, ['details', 'model-picker']);
    assert.deepEqual(instance.notes, []);
  }
});

test('missing native model picker reports a safe fallback without mutation', () => {
  const instance = setup('models', false, 'workbuddy', false);
  for (let index = 0; index < 45; index++) instance.tick();
  assert.deepEqual(instance.clicks, ['details']);
  assert.equal(instance.notes.length, 1);
  assert(instance.notes[0].includes('尚未修改任何配置'));
});

test('disconnected Agent reuses the native model-entry component without connecting', () => {
  const instance = setup('models', false, 'codex', false, true);
  for (let index = 0; index < 45; index++) instance.tick();
  assert.deepEqual(instance.clicks, ['attach-native-entry', 'model-picker']);
  assert.deepEqual(instance.notes, []);
});

test('an already disconnected or incompatible Agent is never silently reconnected', () => {
  const instance = setup('disconnect', false);
  for (let index = 0; index < 42; index++) instance.tick();
  assert.deepEqual(instance.clicks, []);
  assert.equal(instance.notes.length, 1);
  assert(instance.notes[0].includes('尚未修改任何配置'));
});

test('unrecognized actions and Agent names cannot trigger a native disconnect', () => {
  for (const [action, agent] of [['connect', 'codex'], ['disconnect', 'unexpected']]) {
    const instance = setup(action, true, agent);
    instance.tick(); instance.tick();
    assert(!instance.clicks.includes('native-disconnect-confirmation'));
  }
});

test('install and MCP deep links reuse native controls after the kernel cleans its URL', () => {
  for (const library of [false, true]) {
    const timers = new Map(); let seq = 0, clicked = 0;
    let open = false;
    const button = { textContent: 'MCP servers', onclick() {}, getAttribute: () => open ? 'true' : 'false', click() { open = true; clicked++; } };
    const install = {children:[{}],getClientRects:()=>[{}],scrollIntoView(){},querySelector:()=>open?null:{onclick(){},click(){open=true;clicked++;}}};
    vm.runInNewContext(source, {
      URLSearchParams, Node:{TEXT_NODE:3,ELEMENT_NODE:1},NodeFilter:{SHOW_TEXT:4},
      location:{search:'?view=library'},
      acuKernelQuery: library ? '?acu-view=library&tab=mcp' : '?acu-view=agents&acu-focus=agentsInstall',
      document:{body:{classList:{add(){}},dataset:{}},getElementById:id=>id==='agentsInstall'?install:{hidden:false},
        querySelector:s=>s.includes('data-market')&&open?{}:null,querySelectorAll:()=>[button],createTreeWalker:()=>({nextNode:()=>false})},
      MutationObserver:class{observe(){}disconnect(){}},
      setInterval:fn=>{timers.set(++seq,fn);return seq;},clearInterval:id=>timers.delete(id),
    });
    for(let i=0;i<3;i++)for(const fn of [...timers.values()])fn();
    assert.equal(clicked,1);
  }
});

test('embedded kernel page shows ACU内核 in visible text, title and aria-label but keeps commands', () => {
  const attrs = (map) => ({ getAttribute: name => map[name] ?? null, setAttribute: (name, value) => { map[name] = value; } });
  const plain = { nodeType: 3, nodeValue: 'Magpie 正在运行', parentElement: { closest: () => null } };
  const command = { nodeType: 3, nodeValue: 'magpie provider set acu', parentElement: { closest: () => ({}) } };
  const button = { nodeType: 1, ...attrs({ title: 'Open Magpie settings', 'aria-label': 'Magpie 更新', placeholder: 'magpie' }) };
  const link = { nodeType: 1, ...attrs({ title: 'https://github.com/yetone/magpie' }) };
  const body = { nodeType: 1, dataset: {}, classList: { add() {} }, ...attrs({}), querySelectorAll: () => [button, link] };
  let queue = [plain, command];
  vm.runInNewContext(source, {
    URLSearchParams, Node: { TEXT_NODE: 3, ELEMENT_NODE: 1 }, NodeFilter: { SHOW_TEXT: 4 },
    location: { search: '?acu-view=agents' },
    document: {
      body: Object.assign(body, { classList: { add() {} } }),
      getElementById: () => ({ hidden: false }),
      querySelector: () => null,
      querySelectorAll: () => [],
      createTreeWalker: () => { let index = -1; return { nextNode() { index += 1; this.currentNode = queue[index]; return Boolean(this.currentNode); }, currentNode: null }; },
    },
    MutationObserver: class { observe() {} disconnect() {} },
    setInterval: () => 1, clearInterval() {},
  });
  assert.equal(plain.nodeValue, 'ACU内核 正在运行');
  assert.equal(command.nodeValue, 'magpie provider set acu');
  assert.equal(button.getAttribute('title'), 'Open ACU内核 settings');
  assert.equal(button.getAttribute('aria-label'), 'ACU内核 更新');
  assert.equal(button.getAttribute('placeholder'), 'ACU内核');
  assert.equal(link.getAttribute('title'), 'https://github.com/yetone/magpie');
});

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { createRequire } = require('node:module');
const root = process.env.ACU_TEST_WORKSPACE || '/tmp/acu-recommended-models-browser';
const { chromium } = process.env.PLAYWRIGHT_MODULE ? require(process.env.PLAYWRIGHT_MODULE) : createRequire(path.join(root, 'package.json'))('playwright');
const web = path.resolve(__dirname, '../web');
const output = path.join(root, 'output/runtime-recommendations');
fs.mkdirSync(output, { recursive: true });

const recommended = [
  'acu-auto', 'claude-fable-5-2', 'claude-haiku-5-5', 'claude-opus-5-5',
  'deepseek-v4-pro', 'deepseek-v4.1-flash', 'gemini-4-hydrogen', 'glm-5.3',
  'gpt-6-luna', 'gpt-6.1-terra', 'gpt-6.2-astra', 'gpt-6.2-sol', 'grok-4.7', 'kimi-k3.1-pro',
];
const legacy = ['claude-fable-5', 'claude-fable-5-1', 'claude-opus-4-8', 'gemini-4-carbon', 'gpt-6.1-sol'];

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const theme of ['light', 'dark']) for (const width of [390, 1440]) for (const connected of [false, true]) for (const agentId of ['workbuddy','codex','claude','hermes']) {
      const page = await browser.newPage({ viewport: { width, height: 950 }, colorScheme: theme });
      const errors = [], syncs = [], configurations = [], directWrites = [];
      let priceReads = 0;
      let publishPrices;
      const setupPrices = new Promise(resolve => { publishPrices = resolve; });
      page.on('pageerror', error => errors.push(error.message));
      const choice = { id: 'acu-runtime', name: 'ACU', masked: 'fixture', models: [...legacy, ...recommended].reverse().filter(model => !connected || model !== 'gpt-6-luna') };
      const compatible = choice.models.filter(model => !connected || agentId !== 'claude' || model !== 'grok-4.7');
      const agent = { id: agentId, name: agentId, detected: true, connected, wired: connected, model: connected ? 'acu-runtime/claude-fable-5' : '', modelOptions: compatible.map(model=>({value:'acu-runtime/'+model,ref:'acu-runtime/'+model})) };
      const repairing = agentId === 'codex' && connected && theme === 'dark';
      if (agentId === 'codex' && connected) { agent.needsRepair = true; agent.driftKind = 'unwired'; }
      const catalog = { models: compatible.map(model => ({ id: 'acu-runtime/'+model, hidden: connected && model === 'gemini-4-hydrogen' })) };
      await page.route('http://recommendations.test/**', async route => {
        const request = route.request();
        const url = new URL(request.url());
        if (url.pathname === '/runtime/status') return route.fulfill({ json: { ready: true, desktop: false, agents: [{ ...agent, catalog }], connection: { known: true, configured: true, provider: choice.id, choices: [choice] } } });
        if (url.pathname === '/runtime/billing/prices') {
          if (++priceReads === 2) await setupPrices;
          return route.fulfill({ json: { models: [{ model_name: 'gpt-6.2-sol', payable: { input_cny_per_million: 0.674, output_cny_per_million: 3.37, model_multiplier: '2.5' }, comparison_reference: { source_type: 'official', input_cny_per_million: 13.48, output_cny_per_million: 67.4 } }] } });
        }
        if (request.method() === 'POST' && /^\/kernel\/api\/(provider\/models|agent-models\/)/.test(url.pathname)) {
          directWrites.push(url.pathname);
          return route.fulfill({status:409,json:{error:'unexpected native catalog write'}});
        }
        if (url.pathname === '/runtime/models/prepare') {
          assert.deepEqual(request.postDataJSON(), {provider:choice.id,agents:[agentId]});
          return route.fulfill({json:{ok:true,enabled:choice.models,dropped:[]}});
        }
        if (url.pathname === '/runtime/models/recommendations/sync') {
          syncs.push(request.postDataJSON());
          if (repairing) catalog.models.find(row => row.id === 'acu-runtime/gpt-6.1-sol').hidden = true;
          return route.fulfill({json:catalog});
        }
        if (url.pathname === '/runtime/agents/configure') {
          const body = request.postDataJSON();
          configurations.push(body);
          assert.equal(syncs.length, 0, 'use the native configure result before syncing recommendations');
          if (agentId === 'codex' && connected && !repairing) agent.needsRepair=false;
          if (body.preserve !== true && agentId !== 'workbuddy') agent.model = `acu-runtime/${body.model}`;
          catalog.models = catalog.models.map(model => model.id === `acu-runtime/${body.model}` ? { ...model, hidden: false } : model);
          return route.fulfill({ json: { agents: [{ id: agentId, wired: true, ...(repairing ? {drift:{kind:'proxied'}} : {}) }] } });
        }
        if (url.pathname === '/kernel/api/agent-models/'+agentId) return route.fulfill({ json: catalog });
        if (url.pathname === '/runtime/capabilities') return route.fulfill({ json: { searchReady: true, tools: [] } });
        if (url.pathname.startsWith('/runtime/') || url.pathname.startsWith('/api/')) return route.fulfill({ json: {} });
        const file = path.join(web, url.pathname === '/' ? 'index.html' : url.pathname.replace('/ui/', ''));
        if (!fs.existsSync(file)) return route.fulfill({ status: 404, body: '' });
        return route.fulfill({ contentType: file.endsWith('.js') ? 'text/javascript' : file.endsWith('.css') ? 'text/css' : 'text/html', body: fs.readFileSync(file, 'utf8').replace('__ACU_TOKEN__', 'fixture') });
      });
      await page.goto('http://recommendations.test/');
      await page.locator('[data-action="apply-agents"]').click();
      await page.locator('.setup-adjustments > summary').click();
      for (const model of choice.models) assert.equal(await page.locator(`#setup-model option[value="${model}"]`).count(),1);
      assert.equal(await page.locator('#setup-model').inputValue(), 'acu-auto');
      const selected = theme === 'light' ? 'gpt-6.2-sol' : 'gpt-6.2-astra';
      if (!connected && agentId !== 'workbuddy') {
        await page.locator('#setup-model').selectOption(selected);
      }
      await page.locator('#setup-model').focus();
      const selection = await page.locator('#setup-model').inputValue();
      publishPrices();
      await page.waitForFunction(() => document.querySelector('#setup-model option[value="gpt-6.2-sol"]')?.textContent === 'gpt-6.2-sol · ACU · x0.05');
      assert.equal(await page.locator('#setup-model').inputValue(), selection);
      assert.equal(await page.locator('#setup-model option[value="acu-auto"]').textContent(), 'acu-auto');
      assert.equal(await page.evaluate(() => document.activeElement.id), 'setup-model');
      assert.equal(priceReads, 2);
      assert(await page.locator('body').evaluate(body => body.scrollWidth <= innerWidth));
      assert(await page.locator('.setup-modal').evaluate(modal => modal.scrollWidth <= modal.clientWidth));
      await page.screenshot({ path: path.join(output, `${agentId}-${connected ? 'existing' : 'fresh'}-${theme}-${width}.png`), fullPage: true });
      const visibilitySaved = page.waitForResponse(response => response.url().endsWith('/runtime/models/recommendations/sync') && response.request().method() === 'POST');
      await page.locator('[data-confirm-setup]').click();
      await visibilitySaved;
      await page.locator('.setup-results').getByText('已接入', {exact:true}).waitFor();
      assert.equal(configurations.length, 1);
      assert.equal(configurations[0].model, connected ? '' : agentId !== 'workbuddy' ? selected : 'acu-auto');
      assert.equal(configurations[0].preserve === true, connected);
      if (connected && agentId !== 'workbuddy') assert.equal(agent.model,'acu-runtime/claude-fable-5');
      assert.equal(syncs.length, 1);
      assert.equal(syncs[0].agent, agentId);
      assert.equal(syncs[0].recommended.length, 14);
      assert(!syncs[0].recommended.includes('gpt-6.1-sol'));
      assert(!('added' in syncs[0]));
      await page.locator('[data-action="model-inventory"]').click();
      await page.locator('.inventory-modal').getByText(/· ACU · x0\.05$/).first().waitFor();
      const sections = page.locator('[data-inventory-section]');
      assert.deepEqual(await sections.allTextContents(), ['推荐模型','其他可选']);
      const groups = await page.locator('.inventory-modal .model-flow > li').evaluateAll(rows => {
        const groups = {};
        let group = '';
        for (const row of rows) {
          if (row.hasAttribute('data-inventory-section')) {
            group = row.textContent;
            groups[group] = [];
          } else if (group) {
            const marker = row.querySelector('[data-model-id]');
            if (marker) groups[group].push(marker.dataset.modelId.split('/')[1]);
          }
        }
        return groups;
      });
      assert.deepEqual(groups['推荐模型'], recommended.filter(model => compatible.includes(model)).sort((a,b)=>a.localeCompare(b)));
      assert.deepEqual(groups['其他可选'], legacy);
      if (repairing) {
        assert(await page.locator('.inventory-modal [data-model-id="acu-runtime/gpt-6.1-sol"]').count());
        assert.equal(catalog.models.find(row=>row.id === 'acu-runtime/gpt-6.1-sol').hidden,true);
        assert(!await page.getByText('接入状态待核对', {exact:false}).count());
      }
      assert.deepEqual([...syncs[0].recommended].sort(), [...recommended].sort());
      assert.deepEqual(directWrites, []);
      if (!connected && agentId === 'codex' && theme === 'light' && width === 1440) {
        await page.locator('.inventory-modal [data-close]').first().click();
        await page.locator('[data-action="agent-toggle"][data-agent-id="codex"]').click();
        await page.waitForFunction(() => document.querySelector('#setup-model option[value="gpt-6.2-sol"]')?.textContent === 'gpt-6.2-sol · ACU · x0.05');
        await page.locator('#setup-model').selectOption('gpt-6.2-sol');
        assert.equal(await page.locator('#setup-model').inputValue(), 'gpt-6.2-sol');
        assert.equal(priceReads, 3);
      }
      assert.deepEqual(errors, []);
      await page.close();
    }
    console.log('PASS: 32 combinations: 14 candidates, Key/Agent filtering, alphabetical recommendation and legacy groups, preserved defaults and scoped sync.');
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });

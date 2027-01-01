const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { createRequire } = require('node:module');
const workspace = process.env.ACU_TEST_WORKSPACE || path.resolve(__dirname, '../..');
const { chromium } = process.env.PLAYWRIGHT_MODULE ? require(process.env.PLAYWRIGHT_MODULE) : createRequire(path.join(workspace, '.build/package.json'))('playwright');
fs.mkdirSync(path.join(workspace, '.build'), { recursive: true });
const web = path.resolve(__dirname, '../web');
const trayKernel = `<!doctype html><head><script src="/ui/kernel-host.js"></script>
  <link rel="stylesheet" href="/ui/theme.css"><link rel="stylesheet" href="/ui/kernel-embed.css">
  <script src="/ui/kernel-bridge.js" defer></script></head>
  <body class="panel" data-ptab="agents"><nav id="ptabs"><button data-ptab="stats"><span>用量</span></button></nav>
  <main id="view-agents"><section id="panelUsage"><div class="pu-bar">
    <div class="segs"><button class="opt">今天</button></div><button class="sess-pick">供应商筛选</button>
    <span class="grow"></span><button class="pu-again" aria-label="刷新本机统计">⟳</button>
    <button data-feature="usage">内核用量入口</button></div><p>原有本机统计图表</p></section></main>
  <script>
    const usage = query => fetch('/kernel/api/usage/requests?' + query);
    document.querySelector('[data-ptab="stats"]').onclick = () => { document.body.dataset.ptab = 'stats'; };
    document.querySelector('.opt').onclick = () => usage('period=today');
    document.querySelector('.sess-pick').onclick = () => usage('provider=fixture');
    document.querySelector('.pu-again').onclick = () => usage('period=today&provider=fixture');
  </script></body>`;
async function main() {
  const browser = await chromium.launch({ headless: true });
  const context = await browser.newContext({ viewport: { width: 1280, height: 960 } });
  const page = await context.newPage();
  await page.clock.install();
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  let account = { loggedIn: true, identity: 'fixture-login', username: '隔离测试账号', site: 'https://console.acucompute.com', selected: 9 };
  let redeemCalls = 0, balanceQuota = 10000000, storeCalls = 0;
  let failAccount = false, failPrices = false, localLoads = 0, coldPrices = false, emptyPrices = false, delayPrices = false, comparisonMode = 'official';
  let trayBillingGate, releaseTrayBilling, emptyBilling = '';
  let releaseProbes;
  const probeGate = new Promise(resolve => { releaseProbes = resolve; });
  let probeMode = 'delayed';
  const calls = [];
  const prices = [{ model_name: 'acu-auto', display_name: 'ACU Auto' }, { model_name: 'fixture-sol', display_name: '测试 Sol', payable: { model_multiplier: '0.06', price_version: 'test-static-v1', input_cny_per_million: 0.8088, output_cny_per_million: 4.044, cached_input_cny_per_million: 0.04044, cache_write_cny_per_million: 1.011, context_tiers: { thresholdTokens: 272000, longContext: { inputPricePerMillion: 1.6176, outputPricePerMillion: 6.066 } } }, reference: { source_type: 'platform' } }];
  prices.push({model_name:'cheap',payable:{output_cny_per_million:'0.25'}},{model_name:'premium',payable:{output_cny_per_million:25}},{model_name:'free',payable:{output_cny_per_million:0}},{model_name:'unknown',payable:{output_cny_per_million:'unavailable'}});
  prices[1].capability_benchmark = { benchmark:'Artificial Analysis Intelligence Index v5.0.1', score:52.5, observed_at:'2026-11-16', source_url:'https://artificialanalysis.ai/models/fixture-sol', variants:[{name:'Fixture Sol (High)',score:52.5},{name:'Fixture Sol (Medium)',score:48}] };
  prices[1].comparison_reference = { input_cny_per_million: 13.48, output_cny_per_million: 67.4, fx_cny_per_usd: 6.74, source_type: 'public', observed_at: '2026-11-16' };
  prices.find(model=>model.model_name==='premium').capability_benchmark = { benchmark:'Artificial Analysis Intelligence Index v5.0.1', score:61.8, observed_at:'2026-11-16', source_url:'javascript:alert(1)', variants:[{name:'Premium <test>',score:61.8}] };
  prices.find(model=>model.model_name==='cheap').capability_benchmark = { score:null };
  await page.context().route('http://billing.test/**', async route => {
    const url = new URL(route.request().url());
    calls.push(url.pathname + url.search);
    const json = body => route.fulfill({ json: url.pathname === '/runtime/billing/account' && !emptyBilling ? { ...body, balanceQuota, topupLink: 'https://store.example.test/acu', redemptionEnabled: true } : body });
    if (url.pathname === '/runtime/status') return json({ ready: true, desktop: true, account, agents: [], connection: { known: true, choices: [] } });
    if (url.pathname === '/runtime/desktop/action') {
      const action = route.request().postDataJSON();
      if (action.action === 'main') {
        assert.equal(action.query, 'view=usage&tab=account');
        await page.evaluate(query => window.dispatchEvent(new CustomEvent('acu:show-main', { detail: query })), action.query);
      }
      return json({ ok: true });
    }
    if (url.pathname === '/runtime/billing/store') {
      assert.equal(route.request().method(), 'POST');
      storeCalls++;
      return json({ ok: true });
    }
    if (url.pathname === '/runtime/billing/redeem') {
      assert.deepEqual(route.request().postDataJSON(), { code: 'test-code', identity: 'fixture-login' });
      if (++redeemCalls === 1) return route.fulfill({ status: 422, json: { error: '兑换未成功，请核对兑换码。' } });
      balanceQuota += 500000;
      return json({ addedQuota: 500000 });
    }
    if (url.pathname === '/runtime/billing/account') {
      assert.equal(route.request().headers()['x-acu-token'], 'fixture-token');
      if (route.request().headers().referer?.endsWith('/panel') && trayBillingGate) await trayBillingGate;
      if (failAccount) return route.fulfill({ status: 503, contentType: 'application/json', body: '{"error":"隔离网络失败"}' });
      if (emptyBilling === 'unknown') return json({ loggedIn: true, days: 7, page: 1, warnings: { overview: '账户统计暂不可用' } });
      if (emptyBilling === 'zero') return json({ loggedIn: true, days: 7, page: 1, cnyPerQuota: .00001348, balanceQuota: 0, overview: { chargeCny: '0', count: 0 } });
      if (comparisonMode !== 'official') return json({loggedIn:true,days:Number(url.searchParams.get('days')),page:Number(url.searchParams.get('page')),balanceQuota:10000000,cnyPerQuota:.00001348,updatedAt:1794490000,overview:{chargeCny:'3',count:1,models:[{model:'sol',count:1,chargeCny:'3'}],comparison:comparisonMode==='missing'?{referenceCny:'0',chargeCny:'0',savedCny:'0',savedPercent:null,count:0,basis:'unavailable'}:{referenceCny:'2',chargeCny:'3',savedCny:'-1',savedPercent:'-50',count:1,basis:'platform'}},logs:[],total:0,warnings:{}});
      return json({ loggedIn: true, site: account.site, username: account.username, balanceQuota: 10000000, cnyPerQuota: 0.00001348, days:Number(url.searchParams.get('days')),page:Number(url.searchParams.get('page')), updatedAt: Math.floor(Date.now()/1000), overview:{chargeCny:'26.101194',count:1791,comparison:{referenceCny:'130',chargeCny:'25',savedCny:'105',savedPercent:'80.77',count:1772,basis:'official'},models:[{model:'GPT-6.1 Sol',count:900,chargeCny:'14.20'},{model:'Fable 5.2',count:500,chargeCny:'7.50'},{model:'DeepSeek V4.1 Flash',count:300,chargeCny:'3.10'},{model:'gpt-image-2.6',count:40,chargeCny:'1.10'},{model:'model-with-a-very-long-name-to-check-mobile-layout',count:40,chargeCny:'.15'},{model:'other',count:11,chargeCny:'.051194'}]}, summary: { user_charge_cny: '26.101194', exact_charge_count: 1772, legacy_charge_count: 19 }, logs: [{ model_name: 'fixture-sol', token_name: '开发 Key', created_at: 1794490000, prompt_tokens: 1000, completion_tokens: 300, chargeCny: '0.00000000123', priceVersion: 'old-price-v1' }, { model_name: 'legacy', token_name: '其他 Key', quota: 1000 }], total: 21, warnings: {} });
    }
    if (url.pathname === '/runtime/billing/prices') {
      if (delayPrices && !url.searchParams.has('cached')) await new Promise(resolve => setTimeout(resolve, 1000));
      return json({ models: coldPrices ? null : emptyPrices ? [] : prices, updatedAt: coldPrices ? 0 : 1794490000, warning: failPrices ? '隔离价格刷新失败' : '' });
    }
    if (url.pathname === '/runtime/billing/model-probe-summary') {
      if (probeMode === 'delayed') await probeGate;
      if (probeMode === 'offline') return json({ models: null });
      return json({ generatedAt: Math.floor(Date.now() / 1000), models: { 'fixture-sol': { buckets: 'ngrgnngr', latencyMs: 2000, protocol: 'responses' } }, stale: probeMode === 'stale' });
    }
    if (url.pathname === '/runtime/account/logout') { account = {}; return json({ ok: true }); }
    if (url.pathname === '/kernel/') {
      if (url.searchParams.get('acu-surface') === 'tray') return route.fulfill({ contentType: 'text/html', body: trayKernel });
      localLoads++;
      return route.fulfill({ contentType: 'text/html', body: '<h1>原有本机用量统计</h1><input aria-label="原有筛选" value="今天">' });
    }
    const file = url.pathname === '/' ? path.join(web, 'index.html') : url.pathname === '/panel' ? path.join(web, 'panel.html') : path.join(web, url.pathname.replace('/ui/', ''));
    if (!fs.existsSync(file)) return json({});
    return route.fulfill({ contentType: file.endsWith('.js') ? 'text/javascript' : file.endsWith('.css') ? 'text/css' : 'text/html', body: fs.readFileSync(file,'utf8').replace('__ACU_TOKEN__','fixture-token') + (file === path.join(web, 'app.js') ? '\nglobalThis.testBillingRender = () => render();' : '') });
  });
  try {
    await page.goto('http://billing.test/');
    await page.getByRole('button', { name: '用量与费用', exact: true }).click();
    const accountTab = page.getByRole('button', { name: 'ACU 账户', exact: true });
    const localTab = page.getByRole('button', { name: '本机用量', exact: true });
    assert.equal(await accountTab.getAttribute('aria-current'), 'page');
    await page.getByText('¥134.80', { exact: true }).waitFor();
    await localTab.click();
    await page.frameLocator('iframe').getByRole('heading', { name: '原有本机用量统计' }).waitFor();
    await page.getByText('¥134.8', { exact: true }).waitFor();
    const before = localLoads;
    await page.waitForResponse(response => response.url().endsWith('/runtime/status'));
    assert.equal(localLoads, before, 'status polling must preserve local iframe');
    await page.getByRole('button', { name: '工作台', exact: true }).click();
    await page.getByRole('button', { name: '用量与费用', exact: true }).click();
    assert.equal(await accountTab.getAttribute('aria-current'), 'page');
    await page.getByText('¥134.80', { exact: true }).waitFor();
    assert.equal(await page.getByText('未设额度上限', { exact: true }).count(),0);
    await page.getByText('¥105.00',{exact:true}).waitFor();
    await page.getByText('−80.8%',{exact:true}).waitFor();

    const tray = await page.context().newPage();
    const trayErrors = [];
    tray.on('pageerror', error => trayErrors.push(error.message));
    await tray.setViewportSize({ width: 460, height: 560 });
    await tray.clock.install();
    trayBillingGate = new Promise(resolve => { releaseTrayBilling = resolve; });
    await tray.goto('http://billing.test/panel');
    const frame = tray.frameLocator('#panel');
    await frame.getByRole('button', { name: '用量', exact: true }).click();
    await frame.getByText('正在读取 ACU 账户账单…', { exact: true }).waitFor();
    assert.equal(await frame.locator('.billing-account-metrics').count(), 0);
    releaseTrayBilling();
    await frame.getByText('¥134.80', { exact: true }).waitFor();
    const metricText = scope => scope.locator('.billing-account-metrics strong, .billing-account-metrics small, .billing-saving-percent').allTextContents();
    const initialMetrics = await metricText(frame);
    assert.deepEqual(initialMetrics, await metricText(page));
    assert.deepEqual(initialMetrics, ['¥134.80', '当前可用', '¥26.10', '1,791 笔消费', '¥105.00', '−80.8%']);
    await frame.getByText('查看对照', { exact: true }).click();
    assert.deepEqual(await frame.locator('.billing-comparison[open] dd').allTextContents(), ['¥130.00', '¥25.00', '1,772 / 1,791']);
    const cloudReads = () => calls.filter(call => call.startsWith('/runtime/billing/account')).length;
    const cloudBefore = cloudReads();
    for (const [control, query] of [['今天', 'period=today'], ['供应商筛选', 'provider=fixture'], ['刷新本机统计', 'period=today&provider=fixture']]) {
      await Promise.all([
        tray.waitForRequest(request => request.url().endsWith('/kernel/api/usage/requests?' + query)),
        frame.getByRole('button', { name: control, exact: true }).click(),
      ]);
    }
    assert.equal(cloudReads(), cloudBefore, 'local date, provider and refresh leave seven-day billing alone');
    assert.deepEqual(await metricText(frame), initialMetrics);
    assert(await frame.getByText('原有本机统计图表', { exact: true }).isVisible());
    await localTab.click();
    await frame.getByRole('button', { name: '打开用量', exact: true }).click();
    await page.getByText('¥134.80', { exact: true }).waitFor();
    assert.equal(await accountTab.getAttribute('aria-current'), 'page');
    const originalAccount = account;
    account = {};
    await tray.clock.fastForward(5000);
    await frame.getByText('登录 ACU 后查看账户余额与消费', { exact: true }).waitFor();
    assert.equal(await frame.locator('.billing-account-metrics').count(), 0);
    emptyBilling = 'unknown';
    account = { ...originalAccount, identity: 'isolated-empty-billing' };
    await tray.clock.fastForward(5000);
    await frame.getByText('部分账户账单暂不可用', { exact: true }).waitFor();
    assert.deepEqual(await metricText(frame), ['—', '当前可用', '—', '—', '—', '暂无可比账单']);
    assert.equal(await frame.getByText('查看对照', { exact: true }).count(), 0);
    emptyBilling = 'zero';
    account = { ...originalAccount, identity: 'isolated-zero-billing' };
    await tray.clock.fastForward(5000);
    await frame.getByText('0 笔消费', { exact: true }).waitFor();
    assert.deepEqual(await metricText(frame), ['¥0.00', '当前可用', '¥0.00', '0 笔消费', '—', '暂无可比账单']);
    await tray.close();
    assert.deepEqual(trayErrors, []);
    emptyBilling = '';
    account = originalAccount;
    await page.getByText('¥134.80', { exact: true }).waitFor();
    await page.getByText('¥105.00', { exact: true }).waitFor();

    assert.equal(await page.locator('.billing-model-ranking li').count(),5);
    await page.locator('[data-billing-models]').click();
    assert.equal(await page.locator('.billing-model-ranking li').count(),6);
    await page.locator('[data-billing-rank="count"]').click();
    assert.equal(await page.locator('.billing-rank-model strong').first().textContent(),'GPT-6.1 Sol');
    await page.locator('.billing-comparison summary').click();
    for(const theme of ['light','dark']) {await page.emulateMedia({colorScheme:theme});for(const width of [1440,920,600,390]) {await page.setViewportSize({width,height:1000});assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),`account fits ${width}`);await page.screenshot({path:path.join(workspace,`.build/billing-account-${theme}-${width}.png`),fullPage:true});}}
    await page.setViewportSize({width:1280,height:960});
    comparisonMode='missing';await page.getByRole('button',{name:'刷新账户',exact:true}).click();await page.getByText('暂无可比账单',{exact:true}).waitFor();assert.equal(await page.locator('.billing-saving-percent').count(),0);
    comparisonMode='premium';await page.getByRole('button',{name:'刷新账户',exact:true}).click();await page.getByText('较平台参考价多付',{exact:true}).waitFor();await page.getByText('+50%',{exact:true}).waitFor();assert.equal(await page.locator('.billing-saving.is-saving').count(),0);
    comparisonMode='official';await page.getByRole('button',{name:'刷新账户',exact:true}).click();await page.getByText('¥105.00',{exact:true}).waitFor();
    assert(await page.getByText('实际扣费 · old-price-v1', { exact: true }).isVisible());
    assert(await page.getByText('¥0.00000000123', { exact: true }).isVisible());
    await page.getByRole('combobox').selectOption('30');
    await page.getByText('最近 30 天消费', { exact: true }).waitFor();
    await page.getByRole('button', { name: '下一页' }).click();
    await page.getByText(/第 2 页/).waitFor();
    assert(calls.some(call => call.includes('days=30&page=2')));
    failAccount = true;
    await page.getByRole('button', { name: '刷新账户', exact: true }).click();
    await page.getByText(/刷新失败：隔离网络失败/).waitFor();
    assert(await page.getByText('¥134.80', { exact: true }).isVisible());
    await page.screenshot({ path: path.join(workspace,'.build/billing-account-preview.png'), fullPage: true });
    failAccount = false;
    const codeField = page.getByRole('textbox', { name: '输入兑换码' });
    const redeemButton = page.getByRole('button', { name: '确认兑换' });
    assert(await redeemButton.isDisabled());
    await Promise.all([
      page.waitForResponse(response => response.url().endsWith('/runtime/billing/store')),
      page.getByRole('button', { name: '打开 ACU 商店' }).click(),
    ]);
    assert.equal(storeCalls, 1);
    await codeField.fill('  test-code  ');
    await codeField.press('Enter');
    await page.getByText('兑换未成功，请核对兑换码。').waitFor();
    assert.equal(await codeField.inputValue(), '  test-code  ');
    assert.equal(await codeField.getAttribute('aria-invalid'), 'true');
    await redeemButton.click();
    await page.getByText('兑换成功，已加入当前账户。').waitFor();
    await page.getByText('¥141.54', { exact: true }).waitFor();
    assert.equal(await codeField.inputValue(), '');
    assert.equal(redeemCalls, 2);
    await page.getByRole('button', { name: '模型价格', exact: true }).click();
    await page.getByText('按实际选中模型计费', { exact: true }).waitFor();
    await page.getByRole('button', { name: '刷新价格', exact: true }).waitFor();
    assert.equal(await page.locator('[data-billing-sort]').inputValue(), 'capability_desc');
    assert.deepEqual(await page.locator('#billing-price-rows tr td:first-child strong').allTextContents(),['premium','测试 Sol','ACU Auto','cheap','free','unknown']);
    const probeRow = page.getByRole('row').filter({ hasText: '测试 Sol' });
    assert(await probeRow.locator('[data-price="output"]').isVisible(), 'prices render while the probe request is pending');
    await probeRow.locator('.billing-benchmark summary').click();
    await page.locator('[data-billing-sort]').focus();
    probeMode = 'fresh';
    releaseProbes();
    await probeRow.getByText('2.00s', { exact: true }).waitFor();
    assert.equal(await probeRow.locator('.billing-benchmark[open]').count(), 1);
    assert(await page.locator('[data-billing-sort]').evaluate(node => node === document.activeElement));
    assert.equal(await probeRow.locator('.probe-g').count(), 3);
    assert.equal(await probeRow.locator('.probe-r').count(), 2);
    assert.equal(await probeRow.locator('.probe-n').count(), 3);
    assert.equal(await page.locator('[data-probe-model="cheap"] .probe-n').count(), 8);
    assert.equal(await page.locator('[data-probe-model="acu-auto"] .billing-probe-strip').count(), 0);
    await probeRow.locator('.billing-benchmark summary').click();
    await page.screenshot({ path: path.join(workspace, '.build/billing-probe-preview.png') });
    await page.getByRole('searchbox').fill('fixture-sol');
    assert.equal(await page.locator('#billing-price-rows tr').count(), 1);
    delayPrices = true;
    await page.getByRole('button', { name: '刷新价格', exact: true }).click();
    await page.locator('[data-billing-sort]').click();
    await page.evaluate(() => { globalThis.savedPriceSort = document.querySelector('[data-billing-sort]'); });
    await page.getByRole('button', { name: '刷新价格', exact: true }).waitFor();
    assert(await page.evaluate(() => savedPriceSort === document.querySelector('[data-billing-sort]')), 'price refresh must retain the native sort select');
    assert(await page.locator('[data-billing-sort]').evaluate(node => node === document.activeElement), 'price refresh must retain sort focus');
    await page.evaluate(() => testBillingRender());
    assert(await page.evaluate(() => savedPriceSort === document.querySelector('[data-billing-sort]')), 'background app renders must retain the native sort select');
    await page.keyboard.press('Escape');
    await page.locator('[data-billing-sort]').selectOption('capability_desc');
    assert(await page.evaluate(() => savedPriceSort === document.querySelector('[data-billing-sort]')), 'sorting must not replace its own select');
    await page.locator('[data-billing-sort]').selectOption('output_asc');
    await page.getByRole('button', { name: '刷新价格', exact: true }).click();
    assert.equal(await page.getByText(/价格刷新失败/).count(), 0, 'retry clears the previous failure');
    assert.equal(await page.locator('#billing-price-rows tr').count(), 1, 'pending refresh keeps cached rows');
    await page.getByRole('searchbox').fill('fixture');
    await page.getByRole('button', { name: '刷新价格', exact: true }).waitFor();
    assert.equal(await page.getByRole('searchbox').inputValue(), 'fixture');
    assert(await page.getByRole('searchbox').evaluate(node => node === document.activeElement), 'refresh preserves search focus');
    delayPrices = false;
    assert.deepEqual(await page.locator('.billing-prices th').allTextContents(),['模型','倍率','输出价格','输入价格','缓存命中','缓存写入','48h 探针']);
    assert.equal(calls.filter(call => call === '/runtime/billing/model-probe-summary').length, 1, 'search, sort and price refresh reuse the probe snapshot');
    assert(await page.getByText('0.060×', {exact:true}).isVisible());
    const solRow = page.locator('#billing-price-rows tr');
    assert((await solRow.locator('[data-price="output"]').innerText()).startsWith('¥4.044'));
    assert((await solRow.locator('[data-price="input"]').innerText()).startsWith('¥0.8088'));
    assert((await solRow.locator('[data-price="cached"]').innerText()).startsWith('¥0.04044'));
    assert((await solRow.locator('[data-price="write"]').innerText()).startsWith('¥1.011'));
    assert((await solRow.locator('[data-price="input"]').innerText()).includes('¥1.6176'));
    assert.equal(await solRow.getByText(/272,000/).count(), 1);
    await page.getByRole('searchbox').fill('');
    assert.equal(await page.locator('[data-billing-sort]').inputValue(), 'output_asc');
    await page.locator('[data-billing-sort]').selectOption('output_asc');
    assert.deepEqual(await page.locator('#billing-price-rows tr td:first-child strong').allTextContents(),['free','cheap','测试 Sol','premium','ACU Auto','unknown']);
    await page.locator('[data-billing-sort]').selectOption('output_desc');
    assert.deepEqual(await page.locator('#billing-price-rows tr td:first-child strong').allTextContents(),['premium','测试 Sol','cheap','free','ACU Auto','unknown']);
    await page.locator('[data-billing-sort]').selectOption('name');
    assert.deepEqual(await page.locator('#billing-price-rows tr td:first-child strong').allTextContents(),['ACU Auto','cheap','测试 Sol','free','premium','unknown']);
    await page.locator('[data-billing-sort]').selectOption('capability_desc');
    assert.deepEqual(await page.locator('#billing-price-rows tr td:first-child strong').allTextContents(),['premium','测试 Sol','ACU Auto','cheap','free','unknown']);
    prices.push(
      { model_name: 'deepseek-v4-flash', payable: { output_cny_per_million: 1 }, supported_endpoint_types: ['openai'] },
      { model_name: 'qwen3.8-max', payable: { output_cny_per_million: 2 }, supported_endpoint_types: ['openai'] },
      { model_name: 'gpt-image-2', media_pricing: { unit: 'image', output_cny: 0.05, official_reference: { unit: 'image', output_usd: 0.05268, fx_cny_per_usd: 7.2912 / 1.0957, basis: 'image_medium_1k', model: 'GPT Image 2', estimated: true, source_url: 'https://developers.openai.com/api/docs/guides/image-generation#calculating-costs', fx_date: '2026-11-27', observed_at: '2026-11-29' } } },
      { model_name: 'gemini-3-pro-image', media_pricing: { unit: 'million_image_tokens', output_cny: 18, input_cny_per_million: 0.3, text_output_cny_per_million: 1.8 } },
      { model_name: 'gpt-6-sol', payable: { output_cny_per_million: 4 }, supported_endpoint_types: ['openai-response'] },
      { model_name: 'claude-sonnet-5', payable: { output_cny_per_million: 5 }, supported_endpoint_types: ['anthropic'] },
      { model_name: 'gemini-4-argon', payable: { output_cny_per_million: 6 }, supported_endpoint_types: ['gemini'] },
      { model_name: 'grok-imagine-video', media_pricing: { unit: 'second', output_cny: 0.0125, official_reference: { unit: 'second', output_usd: 0.05, fx_cny_per_usd: 7.2912 / 1.0957, basis: 'video_480p', model: 'Grok Imagine Video', source_url: 'https://docs.x.ai/developers/models/grok-imagine-video' } } }
    );
    await page.getByRole('button', { name: '刷新价格', exact: true }).click();
    await page.getByRole('button', { name: '刷新价格', exact: true }).waitFor();
    await page.locator('[data-price-filter="open_source"]').focus();
    await page.keyboard.press('Enter');
    assert.equal(await page.locator('[data-price-filter="open_source"]').getAttribute('aria-pressed'), 'true');
    assert.deepEqual(await page.locator('#billing-price-rows tr td:first-child strong').allTextContents(), ['deepseek-v4-flash', 'qwen3.8-max']);
    assert.equal(await page.locator('#billing-price-count').innerText(), '2 / 14 个模型');
    await page.locator('[data-clear-price-filters]').click();
    await page.locator('[data-price-filter="image"]').click();
    assert.deepEqual(await page.locator('#billing-price-rows tr td:first-child strong').allTextContents(), ['gemini-3-pro-image', 'gpt-image-2']);
    const imageRow = page.getByRole('row').filter({ hasText: 'gpt-image-2' });
    assert.match(await imageRow.locator('[data-price="output"]').innerText(), /¥0\.05\s+\/ 张/);
    assert.equal(await imageRow.locator('[data-price="input"]').innerText(), '—');
    assert.equal(await imageRow.locator('.billing-price-multiplier > span').innerText(), '≈0.143×');
    await imageRow.locator('.billing-price-reference summary').click();
    assert(await imageRow.getByText(/1024 × 1024 · Medium/).isVisible());
    assert(await imageRow.getByRole('link', { name: '查看官方计算器' }).isVisible());
    await imageRow.locator('.billing-price-reference summary').click();
    const geminiImage = page.getByRole('row').filter({ hasText: 'gemini-3-pro-image' });
    assert.match(await geminiImage.locator('[data-price="output"]').innerText(), /¥18\s+\/ 百万图片输出 tokens\s+¥1\.8 \/ 百万文本输出 tokens/);
    assert.match(await geminiImage.locator('[data-price="input"]').innerText(), /¥0\.3\s+\/ 百万输入 tokens/);
    assert.equal(await geminiImage.locator('.billing-price-multiplier').innerText(), '—');
    await page.locator('[data-clear-price-filters]').click();
    await page.locator('[data-price-filter="video"]').click();
    await page.locator('[data-price-filter="grok"]').click();
    assert.deepEqual(await page.locator('#billing-price-rows tr td:first-child strong').allTextContents(), ['grok-imagine-video']);
    assert.match(await page.locator('#billing-price-rows [data-price="output"]').innerText(), /¥0\.0125\s+\/ 秒（基础价）/);
    assert.equal(await page.locator('#billing-price-rows .billing-price-multiplier > span').innerText(), '0.038×');
    await page.locator('[data-clear-price-filters]').click();
    await page.locator('[data-price-filter="claude"]').click();
    await page.locator('[data-price-filter="gemini"]').click();
    assert.deepEqual(await page.locator('#billing-price-rows tr td:first-child strong').allTextContents(), ['claude-sonnet-5', 'gemini-3-pro-image', 'gemini-4-argon']);
    for (const width of [1440, 390]) {
      await page.setViewportSize({ width, height: 960 });
      assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), `price filters fit ${width}`);
      await page.screenshot({ path: path.join(workspace, `.build/billing-price-filters-${width}.png`), fullPage: true });
    }
    await page.setViewportSize({ width: 1280, height: 960 });
    await page.getByRole('searchbox').fill('gemini');
    assert.deepEqual(await page.locator('#billing-price-rows tr td:first-child strong').allTextContents(), ['gemini-3-pro-image', 'gemini-4-argon']);
    await page.getByRole('searchbox').fill('');
    await page.locator('[data-clear-price-filters]').click();
    const benchmarkDetails = page.locator('.billing-benchmark').filter({hasText:'Fixture Sol (High)'});
    assert.equal(await benchmarkDetails.getAttribute('open'),null);
    await benchmarkDetails.locator('summary').click();
    assert(await benchmarkDetails.getByText('Artificial Analysis Intelligence Index v5.0.1',{exact:true}).isVisible());
    assert(await benchmarkDetails.getByText('Fixture Sol (Medium)',{exact:true}).isVisible());
    assert.equal(await benchmarkDetails.getByRole('link',{name:'查看来源'}).getAttribute('href'),'https://artificialanalysis.ai/models/fixture-sol');
    assert.equal(await page.locator('.billing-benchmark a[href^="javascript:"]').count(),0);
    assert.equal(await page.locator('.billing-benchmark test').count(),0);
    await page.getByRole('button', { name: '刷新价格', exact: true }).click();
    await page.getByRole('button', { name: '刷新价格', exact: true }).waitFor();
    assert.equal(await page.locator('[data-billing-sort]').inputValue(),'capability_desc');
    await page.locator('[data-billing-sort]').selectOption('name');
    await page.getByRole('searchbox').fill('fixture-sol');
    failPrices = true;
    await page.getByRole('button', { name: '刷新价格' }).click();
    await page.getByText(/价格刷新失败/).waitFor();
    assert.equal(await page.locator('#billing-price-rows tr').count(), 1);
    await page.getByRole('searchbox').fill('没有这个模型');
    await page.getByText('没有匹配的模型价格。', { exact: true }).waitFor();
    await page.getByRole('searchbox').fill('');
    await page.emulateMedia({ colorScheme: 'dark' });
    await page.waitForFunction(() => {
      const value = getComputedStyle(document.documentElement).getPropertyValue('--acu-text').trim();
      return value && value !== '#202120';
    });
    await page.evaluate(() => Promise.all(document.getAnimations().map(animation => animation.finished.catch(() => {}))));
    assert.equal(
      await page.locator('.billing-tabs .active').evaluate(node => getComputedStyle(node).color),
      await page.evaluate(() => {
        const probe = document.createElement('span');
        probe.style.color = 'var(--acu-text)';
        document.body.append(probe);
        const color = getComputedStyle(probe).color;
        probe.remove();
        return color;
      }),
    );
    await page.screenshot({ path: path.join(workspace,'.build/billing-prices-dark.png'), fullPage: true });
    await page.setViewportSize({ width: 920, height: 700 });
    await page.screenshot({ path: path.join(workspace,'.build/billing-prices-narrow.png'), fullPage: true });
    await page.getByRole('button', { name: 'ACU 账户', exact: true }).click();
    await page.locator('.billing-account-menu summary').click();
    await page.getByRole('button', { name: '退出账号' }).click();
      await page.getByRole('heading', { name: '登录后查看余额与消费' }).waitFor();
    assert.equal(await page.getByText('¥134.8', { exact: true }).count(), 0);
    await page.getByRole('button', { name: '模型价格', exact: true }).click();
    await page.getByText('按实际选中模型计费', { exact: true }).waitFor();
    await page.getByRole('button', { name: '刷新价格', exact: true }).waitFor();
    coldPrices = true;
    probeMode = 'offline';
    await page.reload();
    await page.getByRole('button', { name: '用量与费用', exact: true }).click();
    await page.getByRole('button', { name: '模型价格', exact: true }).click();
    await page.getByText(/价格刷新失败/).waitFor();
    assert.equal(await page.getByText('没有匹配的模型价格。', { exact: true }).isVisible(), false, 'network failure is not an empty search');
    await page.getByRole('button', { name: 'ACU 账户', exact: true }).click();
    coldPrices = false; failPrices = false;
    await page.getByRole('button', { name: '模型价格', exact: true }).click();
    await page.getByText('按实际选中模型计费', { exact: true }).waitFor();
    await page.getByRole('button', { name: '刷新价格', exact: true }).waitFor();
    assert.equal(await page.locator('[data-probe-model="fixture-sol"]').getAttribute('aria-label'), '探针数据暂不可用');
    assert.equal(await page.locator('.billing-probe-strip').count(), 0, 'unavailable snapshots do not show false failures');
    // A restarted UI waits for the live catalog before displaying any rows.
    delayPrices = true;
    probeMode = 'stale';
    await page.reload();
    await page.getByRole('button', { name: '用量与费用', exact: true }).click();
    await page.getByRole('button', { name: '模型价格', exact: true }).click();
    assert(await page.getByRole('button', { name: '刷新中…', exact: true }).isVisible());
    assert.equal(await page.locator('#billing-price-rows tr').count(), 0);
    assert(!calls.includes('/runtime/billing/prices?cached=1'));
    await page.getByText('按实际选中模型计费', { exact: true }).waitFor();
    await page.locator('[data-probe-model="fixture-sol"] .billing-probe-latency sup').waitFor();
    await page.getByRole('button', { name: '刷新价格', exact: true }).waitFor();
    delayPrices = false;
    prices.push({ model_name: 'fixture-model-with-a-very-long-unbroken-name-for-responsive-pricing', payable: { model_multiplier: 'invalid', input_cny_per_million: -1, output_cny_per_million: 3, cached_input_cny_per_million: 0.0003042, cache_write_cny_per_million: 0, context_tiers: { thresholdTokens: 100000, longContext: { inputPricePerMillion: 2, outputPricePerMillion: 6, cachedInputPricePerMillion: 0.0006084, cacheWritePricePerMillion: 0 } } } });
    await page.getByRole('button', { name: '刷新价格', exact: true }).click();
    await page.getByRole('button', { name: '刷新价格', exact: true }).waitFor();
    const longRow = page.getByRole('row').filter({ hasText: 'fixture-model-with-a-very-long' });
    assert.equal(await longRow.locator('.billing-price-multiplier').innerText(), '—');
    assert.equal(await longRow.locator('[data-price="input"] .billing-price-value').innerText(), '—');
    assert.equal(await longRow.locator('[data-price="cached"] .billing-price-value').innerText(), '¥0.0003042');
    assert.equal(await longRow.locator('[data-price="write"] .billing-price-value').innerText(), '¥0');
    assert.equal(await longRow.getByText(/100,000/).count(), 1);
    for (const theme of ['light', 'dark']) {
      await page.emulateMedia({ colorScheme: theme });
      for (const width of [1440, 1280, 920, 600, 390]) {
        await page.setViewportSize({ width, height: 960 });
        const reference = page.locator('.billing-benchmark').filter({hasText:'Fixture Sol (High)'});
        if (await reference.getAttribute('open') === null) await reference.locator('summary').click();
        const detailsBox = await reference.boundingBox();
        const modelBox = await reference.locator('..').boundingBox();
        assert(detailsBox.x + detailsBox.width <= modelBox.x + modelBox.width + 1, `benchmark fits model column at ${width}`);
        assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), `no page overflow at ${width}`);
        assert.equal(await longRow.locator('[data-price="output"]').evaluate(node => getComputedStyle(node).textAlign), width > 1100 ? 'right' : 'left');
        const outputBox = await longRow.locator('[data-price="output"]').boundingBox();
        const inputBox = await longRow.locator('[data-price="input"]').boundingBox();
        assert(outputBox.x + outputBox.width <= inputBox.x + 1, `price columns do not overlap at ${width}`);
        assert(await longRow.locator('[data-price="write"]').isVisible());
        const probeCell = page.locator('[data-probe-model="fixture-sol"]');
        const probeBox = await probeCell.boundingBox();
        assert(probeBox.x + probeBox.width <= width, `probe summary fits ${width}`);
        assert(await longRow.locator('[data-price="output"] .billing-price-value').evaluate(node => parseFloat(getComputedStyle(node).fontSize) >= 16), 'prices stay readable');
        await page.screenshot({ path: path.join(workspace, `.build/billing-prices-${theme}-${width}.png`), fullPage: true });
      }
    }
    prices.push(
      { model_name: 'claude-opus-5.5', payable: { output_cny_per_million: 22.5 } },
      { model_name: 'claude-opus-5-5', display_name: 'Claude Opus 5.5', payable: { input_cny_per_million: 1.8872, output_cny_per_million: 9.436 }, comparison_reference: { source_type: 'official', original_currency: 'USD', source_name: 'https://platform.claude.com/docs/en/about-claude/pricing', input_cny_per_million: 26.96, output_cny_per_million: 134.8, fx_cny_per_usd: 6.74 } },
    );
    await page.getByRole('button', { name: '刷新价格', exact: true }).click();
    await page.getByRole('button', { name: '刷新价格', exact: true }).waitFor();
    await page.getByRole('searchbox').fill('claude-opus-5.5');
    const opus = page.locator('#billing-price-rows tr');
    assert.equal(await opus.count(), 1);
    assert.equal(await opus.locator('strong').innerText(), 'Claude Opus 5.5');
    assert.equal(await opus.locator('[data-price="output"]').innerText(), '¥9.436');
    assert.equal(await opus.locator('.billing-price-multiplier > span').innerText(), '0.070×');
    assert.equal(await opus.getByText(/固定结算倍率/).count(), 0);
    await opus.getByText('官方价对照', { exact: true }).click();
    assert.equal(await opus.getByRole('link', { name: '查看官方定价' }).getAttribute('href'), 'https://platform.claude.com/docs/en/about-claude/pricing');
    const deepSeekPrices = [
      { id: 'deepseek-v4-pro', fixed: '0.45', ratio: '0.020', input: 0.1782, output: 0.5346, refInput: 8.8968, refOutput: 26.6904 },
      { id: 'deepseek-v4-flash', fixed: '0.45', ratio: '0.020', input: 0.0405, output: 0.162, refInput: 2.022, refOutput: 8.088 },
      { id: 'deepseek-v4.1-flash', fixed: '0.50', ratio: '0.148', input: 0.3, output: 1.2, refInput: 2.022, refOutput: 8.088 },
      { id: 'deepseek-v4.1-flash-1017', fixed: '1.0', ratio: '1.000', input: 2.022, output: 8.088, refInput: 2.022, refOutput: 8.088 },
      { id: 'deepseek-flash', fixed: '0.55', ratio: '0.041', input: 0.0825, output: 0.33, refInput: 2.022, refOutput: 8.088 },
    ];
    for (const { id, fixed, ratio, input, output, refInput, refOutput } of deepSeekPrices) {
      const row = {
        model_name: id,
        payable: { model_multiplier: ratio, retail_model_multiplier: fixed, price_version: 'retail-fixture', input_cny_per_million: input, output_cny_per_million: output },
        comparison_reference: { source_type: 'official', original_currency: 'USD', input_cny_per_million: refInput, output_cny_per_million: refOutput, fx_cny_per_usd: 6.74 },
      };
      const existing = prices.findIndex(model => model.model_name === id);
      if (existing === -1) prices.push(row);
      else prices[existing] = row;
    }
    await page.getByRole('button', { name: '刷新价格', exact: true }).click();
    await page.getByRole('button', { name: '刷新价格', exact: true }).waitFor();
    await page.getByRole('searchbox').fill('deepseek');
    for (const { id, fixed, ratio, input, output } of deepSeekPrices) {
      const row = page.getByRole('row').filter({ has: page.getByText(id, { exact: true }) });
      assert.equal(await row.locator('.billing-price-multiplier > span').innerText(), `${Number(ratio).toFixed(3)}×`);
      assert(await row.getByText('相对厂商官价', { exact: true }).isVisible());
      assert(await row.getByText(`价格版本 retail-fixture · 结算倍率 ${Number(fixed).toFixed(3)}×`, { exact: true }).isVisible());
      assert.equal(await row.locator('[data-price="input"] .billing-price-value').innerText(), `¥${input}`);
      assert.equal(await row.locator('[data-price="output"] .billing-price-value').innerText(), `¥${output}`);
      assert.equal(await row.locator('.billing-price-reference').count(), 1);
    }
    await page.getByRole('searchbox').fill('');
    for (const [name, input, output] of [['argon', 1.1, 5.5], ['carbon', 7.414, 37.07], ['hydrogen', 5.5605, 27.8025], ['neon', 1.65, 8.25]]) {
      const model = { model_name: `gemini-4-${name}`, payable: { retail_model_multiplier: '0.55', price_version: 'gemini-fixture', input_cny_per_million: input, output_cny_per_million: output } };
      const existing = prices.findIndex(row => row.model_name === model.model_name);
      if (existing < 0) prices.push(model);
      else prices[existing] = model;
    }
    await page.getByRole('button', { name: '刷新价格', exact: true }).click();
    await page.getByRole('button', { name: '刷新价格', exact: true }).waitFor();
    await page.getByRole('searchbox').fill('gemini-4-');
    for (const [name, output] of [['argon', '5.5'], ['carbon', '37.07'], ['hydrogen', '27.8025'], ['neon', '8.25']]) {
      const row = page.getByRole('row').filter({ has: page.getByText(`gemini-4-${name}`, { exact: true }) });
      assert.equal(await row.locator('.billing-price-multiplier').innerText(), '0.550×');
      assert.equal(await row.locator('[data-price="output"] .billing-price-value').innerText(), `¥${output}`);
    }

    const astra = {
      model_name: 'gpt-6.3-astra',
      payable: { output_cny_per_million: 10 },
      comparison_reference: { source_type: 'official', input_cny_per_million: 53.92, output_cny_per_million: 269.6 },
      capability_benchmark: {
        benchmark: 'Artificial Analysis Intelligence Index v5.0.2',
        score: 64.0301395661311,
        observed_at: '2026-12-13',
        source_url: 'https://artificialanalysis.ai/models/gpt-6-3-astra',
        variants: [
          { name: 'GPT-6.3 Astra (Max)', score: 64.0301395661311 },
          { name: 'GPT-6.3 Astra (Persistent)', score: 62.9643205480681 },
          { name: 'GPT-6.3 Astra (Xhigh)', score: 62.1655488842943 },
          { name: 'GPT-6.3 Astra (High)', score: 61.0519718589323 },
          { name: 'GPT-6.3 Astra (Medium)', score: 57.2415063948594 },
          { name: 'GPT-6.3 Astra (Low)', score: 43.2449427404596 },
        ],
      },
    };
    const astraRow = page.getByRole('row').filter({ has: page.getByText(astra.model_name, { exact: true }) });
    const astraOutput = astraRow.locator('[data-price="output"] .billing-price-value');
    const refreshPrices = async () => {
      const refresh = page.getByRole('button', { name: '刷新价格', exact: true });
      await refresh.click();
      await refresh.waitFor();
    };
    await page.getByRole('searchbox').fill(astra.model_name);
    prices.push(astra);
    await refreshPrices();
    assert.equal(await astraOutput.innerText(), '¥10');
    await page.locator('[data-billing-sort]').selectOption('capability_desc');
    assert.equal(await astraRow.locator('.billing-benchmark summary').innerText(), '能力参考 · 64');
    assert(!(await astraRow.innerText()).includes('暂无同榜评分'));
    await astraRow.locator('.billing-benchmark summary').click();
    assert.equal(await astraRow.locator('.billing-benchmark li').count(), 6);
    assert.match(await astraRow.locator('.billing-benchmark').innerText(), /GPT-6\.3 Astra \(Medium\)\s+57\.2/);
    await astraRow.getByText('官方价对照', { exact: true }).click();
    const astraComparison = astraRow.locator('.billing-price-reference');
    assert.match(await astraComparison.innerText(), /独立能力评分 · 64（Artificial Analysis Intelligence Index v5\.0\.2）/);
    assert.equal(await astraComparison.getByRole('link', { name: '查看来源' }).getAttribute('href'), 'https://artificialanalysis.ai/models/gpt-6-3-astra');
    await page.getByRole('searchbox').fill('');
    const premium = prices.find(model => model.model_name === 'premium');
    const originalPremiumScore = premium.capability_benchmark.score;
    premium.capability_benchmark.score = 65;
    await refreshPrices();
    assert.equal(await page.locator('#billing-price-rows tr').first().locator('strong').textContent(), astra.model_name);
    premium.capability_benchmark.score = originalPremiumScore;
    await page.getByRole('searchbox').fill(astra.model_name);

    // A publication with visibility off omits the row from the public price catalog.
    prices.splice(prices.indexOf(astra), 1);
    await page.clock.fastForward(65000);
    await page.getByText('没有匹配的模型价格。', { exact: true }).waitFor();
    assert.equal(await astraRow.count(), 0);
    failPrices = true;
    await refreshPrices();
    await page.getByText(/价格刷新失败/).waitFor();
    assert.equal(await astraRow.count(), 0);

    failPrices = false;
    astra.payable.output_cny_per_million = 11;
    prices.push(astra);
    await page.getByRole('button', { name: 'ACU 账户', exact: true }).click();
    await page.getByRole('button', { name: '模型价格', exact: true }).click();
    await astraOutput.getByText('¥11', { exact: true }).waitFor();
    assert.equal(await page.getByRole('searchbox').inputValue(), astra.model_name);

    await page.getByRole('searchbox').fill('');
    emptyPrices = true;
    await refreshPrices();
    await page.getByText('没有匹配的模型价格。', { exact: true }).waitFor();
    assert.equal(await page.locator('#billing-price-rows tr').count(), 0);
    assert.equal(await page.getByText(/价格刷新失败/).count(), 0);
    emptyPrices = false;
    prices.push({ model_name: 'text-embedding-3-small', supported_endpoint_types: ['embeddings'], payable: { input_cny_per_million: 0.0674 }, comparison_reference: { source_type: 'official', input_cny_per_million: 0.1348 } });
    await page.getByRole('button', { name: '刷新价格', exact: true }).click();
    await page.getByRole('button', { name: '刷新价格', exact: true }).waitFor();
    await page.locator('[data-price-filter="claude"]').click();
    const embed = page.getByRole('row').filter({ hasText: 'text-embedding-3-small' });
    assert.equal(await embed.locator('[data-price="input"]').innerText(), '¥0.0674');
    assert.equal(await embed.locator('[data-price="output"]').innerText(), '—');
    assert.equal(await embed.locator('.billing-price-multiplier > span').innerText(), '0.500×');
    await page.locator('[data-clear-price-filters]').click();
    if (process.env.ACU_PUBLIC_PRICE_FIXTURE) {
      const fixture = JSON.parse(fs.readFileSync(process.env.ACU_PUBLIC_PRICE_FIXTURE, 'utf8'));
      const publicPrices = fixture.models || fixture.data;
      prices.splice(0, prices.length, ...publicPrices);
      await page.getByRole('button', { name: '刷新价格', exact: true }).click();
      await page.getByRole('button', { name: '刷新价格', exact: true }).waitFor();
      await page.locator('[data-billing-sort]').selectOption('capability_desc');
      const sorted = await page.locator('#billing-price-rows tr').evaluateAll(rows => rows.map(row=>row.querySelector('strong').textContent));
      const astraRowPublished = publicPrices.some(model => model.model_name === astra.model_name);
      if (astraRowPublished) assert(sorted[0].includes('GPT-6.3 Astra') || sorted[0] === astra.model_name);
      const firstLegacy = sorted[astraRowPublished ? 1 : 0];
      assert(firstLegacy.includes('Fable 5.2') || firstLegacy.includes('claude-fable-5-2'));
      if (process.env.ACU_GPT62_PRICE_CHECK === '1') {
        const names = await page.locator('#billing-price-rows tr').evaluateAll(rows => rows.map(row=>row.querySelector('td:first-child').textContent));
        const astraIndex = names.findIndex(name=>name.includes('gpt-6.2-astra'));
        const solIndex = names.findIndex(name=>name.includes('gpt-6.2-sol'));
        const oldAstraIndex = names.findIndex(name=>name.includes('gpt-6-astra') && !name.includes('fast'));
        assert(astraIndex > 0 && astraIndex < solIndex && solIndex < oldAstraIndex, 'new models must join capability ranking above their predecessors');
        for (const [slug,score,multiplier,standard,long] of [
          ['gpt-6.2-astra','62.1','0.040×',['¥10.784','¥2.1568','¥0.10784','¥2.696'],['¥16.176','¥4.3136','¥0.21568','¥5.392']],
          ['gpt-6.2-sol','57.3','0.050×',['¥3.37','¥0.674','¥0.0337','¥0.8425'],['¥5.055','¥1.348','¥0.0674','¥1.685']],
        ]) {
          const row = page.getByRole('row').filter({has:page.getByText(slug,{exact:true})});
          assert.equal(await row.count(),1,slug);
          assert((await row.locator('.billing-benchmark summary').innerText()).includes(score));
          assert(!(await row.innerText()).includes('暂无同榜评分'));
          assert.equal(await row.locator('.billing-price-multiplier > span').innerText(),multiplier);
          for (const [index,field] of ['output','input','cached','write'].entries()) {
            const values = await row.locator(`[data-price="${field}"]`).innerText();
            assert(values.includes(standard[index]),`${slug} ${field} standard`);
            assert(values.includes(long[index]),`${slug} ${field} long`);
          }
          assert.equal(await row.locator('.billing-context-label').filter({hasText:'272,000'}).count(),1);
          await row.locator('.billing-benchmark summary').click();
          assert((await row.locator('.billing-benchmark').innerText()).includes('Medium'));
        }
        await page.getByRole('searchbox').fill('gpt-6.2');
        assert.equal(await page.locator('#billing-price-rows tr').count(),2);
        await page.getByRole('button',{name:'刷新价格',exact:true}).click();
        await page.getByRole('button',{name:'刷新价格',exact:true}).waitFor();
        assert.equal(await page.getByRole('searchbox').inputValue(),'gpt-6.2');
        assert.equal(await page.locator('#billing-price-rows tr').count(),2);
        for (const theme of ['light','dark']) for (const width of [390,1440]) {
          await page.emulateMedia({colorScheme:theme});
          await page.setViewportSize({width,height:960});
          assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
          await page.screenshot({path:path.join(workspace,`.build/billing-gpt62-${theme}-${width}.png`),fullPage:true});
        }
        await page.getByRole('searchbox').fill('');
      }
      await page.locator('.billing-benchmark summary').first().click();
      for (const theme of ['light', 'dark']) {
        await page.emulateMedia({ colorScheme: theme });
        for (const width of [1920, 1440, 1280, 920, 600, 390, 320]) {
          await page.setViewportSize({ width, height: 960 });
          assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), `public catalog fits ${width}`);
          await page.screenshot({ path: path.join(workspace, `.build/billing-public-prices-${theme}-${width}.png`) });
        }
      }
      await page.getByRole('searchbox').fill('gpt-6');
      for (const width of [1440, 390]) {
        await page.setViewportSize({ width, height: 960 });
        await page.screenshot({ path: path.join(workspace, `.build/billing-gpt6-prices-${width}.png`), fullPage: true });
      }
      const fast = page.getByRole('row').filter({ has: page.locator('strong', { hasText: /^gpt-6-astra-fast$/ }) });
      assert.equal(await fast.locator('.billing-price-multiplier > span').textContent(), '0.040×');
      assert.equal(await fast.locator('[data-price="output"] .billing-price-value').textContent(), '¥26.96');
      await fast.locator('.billing-price-reference summary').click();
      assert(await fast.getByText('¥674', { exact: true }).isVisible());
    }
    assert.deepEqual(errors, []);
    console.log('PASS: live published price visibility and rates, empty catalogs, offline fallback, sorting, search, price tiers, historical charges, logout isolation and responsive themes.');
  } finally { await browser.close(); }
}
main().catch(error => { console.error(error); process.exitCode = 1; });

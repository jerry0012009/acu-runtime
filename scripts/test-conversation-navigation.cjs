const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.PLAYWRIGHT_MODULE);
const web = path.resolve(__dirname, '../web');
(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const width of [390, 1440]) {
      const page = await browser.newPage({ viewport: { width, height: 900 } });
      const actions = [], calls = [], errors = [];
      page.on('pageerror', error => errors.push(error.message));
      let connected = false, state = { phase: 'idle', installed: false };
      await page.route('http://conversation.test/**', async route => {
        const request = route.request(), url = new URL(request.url());
        if (url.pathname === '/runtime/status') return route.fulfill({ json: { desktop: true, ready: true, agents: [], account: { keyRequired: !connected }, connection: { known: true, configured: true, provider: 'acu-runtime', choices: [{ id:'acu-runtime', models:['gpt-6.2-sol','acu-auto'] }] } } });
        if (url.pathname.startsWith('/runtime/pi/')) {
          assert.equal(request.method(), 'POST');
          assert.equal(request.headers()['x-acu-token'], 'fixture');
          const action = url.pathname.split('/').pop();
          if (action !== 'status') {
            calls.push(action);
            assert.deepEqual(request.postDataJSON(), { provider: 'acu-runtime' });
          }
          if (action === 'install') state = {phase:'downloading',downloaded:4,total:10};
          if (action === 'sync') state = {phase:'complete',installed:true,message:'ACU 模型已同步'};
          if (action === 'open') state = {phase:'error',installed:true,message:'打开失败，请重试'};
          return route.fulfill({json:state});
        }
        if (url.pathname === '/runtime/desktop/action') { actions.push(request.postDataJSON()); return route.fulfill({ json: { ok: true } }); }
        if (url.pathname.startsWith('/runtime/')) return route.fulfill({ json: {} });
        const file = path.join(web, url.pathname === '/' ? 'index.html' : url.pathname.replace('/ui/', ''));
        if (!fs.existsSync(file)) return route.fulfill({ status: 404 });
        return route.fulfill({ contentType: file.endsWith('.js') ? 'text/javascript' : file.endsWith('.css') ? 'text/css' : 'text/html', body: fs.readFileSync(file, 'utf8').replace('__ACU_TOKEN__', 'fixture') });
      });
      await page.goto('http://conversation.test/');
      const nav = page.getByRole('navigation', { name: '主导航' });
      const parent = nav.getByRole('button', { name: 'ACU对话', exact: true });
      const button = name => page.getByRole('button', { name, exact:true });
      assert.deepEqual(await nav.locator('[data-page]').evaluateAll(items=>items.slice(0,2).map(item=>item.textContent)),['工作台','ACU对话']);
      await parent.click();
      await button('前往工作台连接 ACU').click();
      connected = true;
      await parent.click();
      const install = button('安装并打开 PI-Desktop');
      await install.waitFor();
      assert.deepEqual(calls, []);
      assert.equal(await page.locator('textarea').count(),0);
      await page.screenshot({path:`/tmp/acu-conversation-install-${width}.png`,fullPage:true});
      await install.click();
      await page.getByText('正在下载 PI-Desktop 40%',{exact:false}).waitFor();
      assert(await install.isDisabled());
      await button('工作台').click();
      await parent.click();
      await page.getByRole('progressbar').waitFor();
      state = {phase:'complete',installed:true,message:'已打开 PI-Desktop'};
      await page.getByText('已打开 PI-Desktop',{exact:true}).waitFor();
      await button('重新同步配置').click();
      await page.getByText('ACU 模型已同步').waitFor();
      await button('重新检测安装').click();
      await button('打开 PI-Desktop').click();
      await page.getByText('打开失败，请重试').waitFor();
      assert.deepEqual(calls,['install','sync','open']);
      assert(await button('打开 PI-Desktop').isEnabled());
      assert.equal(await nav.getByRole('button', { name: '图片生成', exact: true }).count(), 0);
      const children = page.getByRole('navigation', { name: 'ACU对话子栏目' });
      for (const name of ['图片生成','视频生成']) {
        await Promise.all([page.waitForResponse(response => response.url().endsWith('/runtime/desktop/action')), children.getByRole('button', {name}).click()]);
      }
      assert.deepEqual(actions.map(action => action.page), ['image-playground','video-playground']);
      assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
      await page.screenshot({path:`/tmp/acu-conversation-navigation-${width}.png`,fullPage:true});
      assert.deepEqual(errors,[]);
      await page.close();
    }
    console.log('PASS: PI-Desktop login, explicit install, progress, reuse, sync, retry and media shortcuts');
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });

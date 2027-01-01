const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.PLAYWRIGHT_MODULE);
const web = path.resolve(__dirname, '../web');
(async () => {
  const browser = await chromium.launch({ headless: true, executablePath: process.env.CHROME_BIN || undefined });
  try {
    for (const width of [390, 1440]) {
      const page = await browser.newPage({ viewport: { width, height: 900 } });
      const actions = [], errors = [];
      let attempts = 0, releases = 0, revision = 0, preparing = true;
      page.on('pageerror', error => errors.push(error.message));
      await page.route('http://conversation.test/**', async route => {
        const request = route.request(), url = new URL(request.url());
        if (url.pathname === '/runtime/status') return route.fulfill({ json: { desktop: true, platform:width === 390 ? 'darwin' : 'windows', ready: true, agents: [], account: { keyRequired: false, selected:revision }, connection: { known: true, configured: true, provider: 'acu-runtime', choices: [{ id:'acu-runtime', models:['gpt-6.2-sol','acu-auto'] }] } } });
        if (url.pathname === '/runtime/office') {
          if (request.postDataJSON().action === 'release') { releases++; return route.fulfill({json:{ok:true}}); }
          assert.equal(request.postDataJSON().action, 'url');
          if (preparing) return route.fulfill({ status: 202, json: { preparing:true, downloaded:1, total:4 } });
          if (++attempts === 1) return route.fulfill({ status: 503, json: { error: 'ACU 对话启动失败\nError: open EBADF' } });
          return route.fulfill({ json: { url: 'http://paseo.test' } });
        }
        if (url.pathname === '/runtime/desktop/action') { actions.push(request.postDataJSON()); return route.fulfill({ json: { ok: true } }); }
        if (url.pathname.startsWith('/runtime/')) return route.fulfill({ json: {} });
        const file = path.join(web, url.pathname === '/' ? 'index.html' : url.pathname.replace('/ui/', ''));
        if (!fs.existsSync(file)) return route.fulfill({ status: 404 });
        return route.fulfill({ contentType: file.endsWith('.js') ? 'text/javascript' : file.endsWith('.css') ? 'text/css' : 'text/html', body: fs.readFileSync(file, 'utf8').replace('__ACU_TOKEN__', 'fixture') });
      });
      await page.route('http://paseo.test/**', async route => {
        const url = new URL(route.request().url());
        if (url.pathname === '/') return route.fulfill({ contentType: 'text/html', body: '<!doctype html><html lang="zh-CN"><head><title>ACU 对话</title></head><body><main data-testid="paseo-native-ui">Paseo native Web UI</main></body></html>' });
        return route.fulfill({ status: 404 });
      });
      await page.goto('http://conversation.test/');
      const nav = page.getByRole('navigation', { name: '主导航' });
      await nav.getByRole('button', { name: 'ACU对话', exact: true }).click();
      await page.getByText('正在准备 ACU 对话组件… 25%').waitFor();
      preparing = false;
      await page.getByRole('alert').getByText('Error: open EBADF', { exact: false }).waitFor();
      await page.getByRole('button', { name: '重试', exact: true }).click();
      await page.getByTitle('ACU 对话').waitFor({ timeout: 10000 });
      const frame = page.frameLocator('iframe[title="ACU 对话"]');
      await frame.getByTestId('paseo-native-ui').waitFor();
      assert.equal(await frame.locator('html').getAttribute('lang'), 'zh-CN');
      assert.equal(await page.locator('iframe[title="ACU 对话"]').count(), 1);
      assert.equal(page.context().pages().length, 1);
      const children = page.getByRole('navigation', { name: 'ACU对话子栏目' });
      for (const name of ['图片生成','视频生成']) {
        await Promise.all([page.waitForResponse(response => response.url().endsWith('/runtime/desktop/action')), children.getByRole('button', {name}).click()]);
      }
      assert.deepEqual(actions.map(action => action.page), ['image-playground','video-playground']);
      assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
      await page.screenshot({path:`/tmp/acu-conversation-native-${width}.png`,fullPage:true});
      const home = nav.getByRole('button', {name:'工作台', exact:true});
      const chat = nav.getByRole('button', {name:'ACU对话', exact:true});
      await frame.locator('body').evaluate(body => body.dataset.draft = 'unsent');
      await home.click();
      await page.getByTitle('ACU 对话').waitFor({state:'hidden'});
      await chat.click();
      assert.equal(await frame.locator('body').getAttribute('data-draft'), 'unsent');
      assert.equal(attempts, 2);
      revision++;
      await home.click();
      await frame.locator('body:not([data-draft])').waitFor({state:'attached'});
      assert.equal(releases, 1);
      assert.equal(attempts, 3);
      assert.equal(await page.locator('.paseo-ui').isVisible(), false);
      await chat.click();
      await frame.getByTestId('paseo-native-ui').waitFor();
      assert.equal(attempts, 3);
      assert.deepEqual(errors,[]);
      await page.close();
    }
    console.log('PASS: embedded Paseo native Web UI, zh-CN shell, local iframe and media shortcuts');
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });

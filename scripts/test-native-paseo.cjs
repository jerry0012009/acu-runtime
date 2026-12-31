const assert = require('node:assert/strict');
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright');

const origin = process.env.PASEO_NATIVE_URL;
assert(origin, 'PASEO_NATIVE_URL is required');
const screenshot = process.env.PASEO_NATIVE_SCREENSHOT || '/tmp/acu-paseo-native-verify.png';

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ locale: 'zh-CN' });
    const page = await context.newPage();
    const socketEvents = [];
    page.on('response', response => {
      if (response.url() === origin + '/' || /api\/status|api\/ws/.test(response.url())) console.log(`Paseo response: ${response.status()} ${response.url()}`);
    });
    page.on('requestfailed', request => console.log(`Paseo request failed: ${request.url()} ${request.failure()?.errorText || ''}`));
    page.on('console', message => console.log(`Paseo console ${message.type()}: ${message.text()}`));
    page.on('websocket', socket => {
      socketEvents.push(socket.url());
      socket.on('close', () => console.log(`Paseo websocket closed: ${socket.url()}`));
    });
    await page.goto(origin + '/', { waitUntil: 'commit', timeout: 30000 });
    await page.locator('#root').waitFor({ state: 'attached', timeout: 30000 });
    await page.waitForTimeout(5000);
    await page.evaluate(() => localStorage.clear());
    await page.evaluate(src => {
      const iframe = document.createElement('iframe');
      iframe.title = 'ACU 对话';
      iframe.src = src;
      iframe.style = 'width:1280px;height:720px;border:0';
      document.body.replaceChildren(iframe);
    }, origin + '/');
    await page.waitForFunction(() => document.querySelector('iframe')?.contentDocument?.readyState === 'complete', { timeout: 30000 });
    const paseoFrame = page.frames().reverse().find(frame => frame.url().startsWith(origin));
    assert(paseoFrame, 'Paseo iframe did not load');
    await paseoFrame.waitForSelector('#root', { state: 'attached', timeout: 30000 });
    await paseoFrame.waitForTimeout(10000);
    const skipSetup = paseoFrame.getByText('跳过设置', { exact: true });
    if (await skipSetup.count()) {
      await skipSetup.first().click();
      await page.waitForTimeout(1000);
    }
    const state = await paseoFrame.evaluate(() => ({
      title: document.title,
      lang: document.documentElement.lang,
      settings: localStorage.getItem('@paseo:app-settings'),
      daemonRegistry: localStorage.getItem('@paseo:daemon-registry'),
      initialConnection: window.__PASEO_INITIAL_DAEMON_CONNECTION__,
      text: document.body.innerText,
      rootChildren: document.querySelector('#root')?.children.length || 0,
      passwordInputs: document.querySelectorAll('input[type="password"]').length,
      connectWords: [...document.querySelectorAll('button,[role="button"],h1,h2,h3')].map(node => node.innerText || node.getAttribute('aria-label') || '').join(' '),
      visibleGeekControls: [...document.querySelectorAll('[data-acu-geek-hidden="true"]')].filter(node => getComputedStyle(node).display !== 'none').length,
    }));
    assert.equal(state.title, 'ACU 对话');
    assert.equal(state.lang, 'zh-CN');
    assert.equal(JSON.parse(state.settings).language, 'zh-CN');
    console.log(`Paseo initial connection=${JSON.stringify(state.initialConnection)} registry=${state.daemonRegistry || '<empty>'}`);
    assert(state.rootChildren > 0, 'Paseo native root did not render');
    assert.equal(state.passwordInputs, 0, 'Paseo displayed a password login form');
    assert(!/connect|password|连接密码|输入密码|直接连接/i.test(state.connectWords), `Paseo displayed a connection prompt: ${state.connectWords}`);
    assert.equal(state.visibleGeekControls, 0, 'Paseo displayed a hidden geek control');
    assert(!/Paseo/i.test(state.text), 'Paseo brand remained visible in the UI');
    assert(socketEvents.some(url => /ws/i.test(url)), `Paseo did not open a WebSocket: ${socketEvents.join(', ')}`);
    await page.screenshot({ path: screenshot, fullPage: true });
    console.log(`native Paseo Playwright verified: ${origin}; screenshot=${screenshot}; websockets=${socketEvents.length}`);
  } finally {
    await browser.close();
  }
})().catch(error => {
  console.error(error);
  process.exitCode = 1;
});

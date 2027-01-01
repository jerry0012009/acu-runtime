const assert = require('node:assert/strict');
const http = require('node:http');
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright');

const origin = process.env.PASEO_NATIVE_URL;
const token = process.env.PASEO_NATIVE_FRAME_TOKEN;
assert(origin && token, 'native bridge fixture required');

(async () => {
  const browser = await chromium.launch();
  // As in Runtime, the embedding document and Paseo use separate loopback ports.
  const shell = http.createServer((_, res) => {
    res.setHeader('Content-Type', 'text/html');
    res.end('<!doctype html><body></body>');
  });
  try {
    await new Promise(resolve => shell.listen(0, '127.0.0.1', resolve));
    const page = await browser.newPage({ locale: 'zh-CN', viewport: {width: 1280, height: 900} });
    await page.goto('http://127.0.0.1:' + shell.address().port);
    await page.evaluate(({origin, token}) => {
      const iframe = document.createElement('iframe');
      iframe.name = 'acu-chat';
      iframe.src = origin + '/#acu=' + token;
      iframe.style = 'width:1250px;height:870px;border:0';
      iframe.onload = () => iframe.contentWindow.postMessage({type:'acu:chat-visibility', visible:true}, origin);
      document.body.append(iframe);
    }, {origin, token});
    const frame = page.frameLocator('iframe');
    const item = id => frame.getByTestId(id);
    await item('sidebar-settings').waitFor();
    assert.equal(await frame.locator('html').getAttribute('lang'), 'zh-CN');
    assert.equal(await frame.locator('title').textContent(), 'ACU 对话');
    assert.equal(await frame.locator('input[type="password"]').count(), 0);
    assert(await frame.locator('body').evaluate(() => !location.hash && !JSON.stringify(localStorage).includes(sessionStorage.getItem('acu-frame'))));
    await item('sidebar-settings').click();
    for (const id of ['tools', 'projects', 'workspaces', 'devices']) {
      await item('settings-host-section-' + id).waitFor();
    }
    assert.equal(await item('settings-host-section-mcp-server').isVisible(), false);
    await item('settings-host-section-devices').click();
    const relay = item('devices-relay-row');
    await relay.getByText(/已关闭/).waitFor();
    assert.match(await relay.innerText(), /Paseo 中继/);
    const toggle = relay.getByRole('switch');
    assert.equal(await toggle.getAttribute('aria-checked'), 'false');
    assert(await toggle.isEnabled());
    if (process.env.PASEO_NATIVE_SCREENSHOT) {
      await page.screenshot({path:process.env.PASEO_NATIVE_SCREENSHOT, mask:[item('settings-host-picker')]});
    }
    await item('devices-connect-another-device').click();
    await item('pair-or-invite-enable-relay').waitFor();
    assert.equal(await item('pair-or-invite-link-input').count(), 0);
    console.log('PASS: native ACU chat, settings menus and opt-in Paseo relay');
  } finally {
    shell.close();
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });

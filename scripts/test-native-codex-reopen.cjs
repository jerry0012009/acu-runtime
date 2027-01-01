const assert = require('node:assert/strict');
const http = require('node:http');
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright');

const origin = process.env.PASEO_NATIVE_URL;
const token = process.env.PASEO_NATIVE_FRAME_TOKEN;
const workspacePath = process.env.PASEO_NATIVE_WORKSPACE_PATH;
const firstMarker = process.env.PASEO_NATIVE_FIRST_MARKER;
const secondMarker = process.env.PASEO_NATIVE_SECOND_MARKER;
assert(origin && token && workspacePath && firstMarker && secondMarker);

(async () => {
  const browser = await chromium.launch();
  const shell = http.createServer((_, res) => {
    res.setHeader('Content-Type', 'text/html');
    res.end('<!doctype html><body></body>');
  });
  try {
    await new Promise(resolve => shell.listen(0, '127.0.0.1', resolve));
    const page = await browser.newPage({locale: 'zh-CN', viewport: {width: 1440, height: 980}});
    await page.goto('http://127.0.0.1:' + shell.address().port);
    await page.evaluate(({origin, token, workspacePath}) => {
      const iframe = document.createElement('iframe');
      iframe.name = 'acu-chat';
      iframe.src = origin + '/#acu=' + token;
      iframe.style = 'width:1400px;height:950px;border:0';
      iframe.onload = () => iframe.contentWindow.postMessage({type: 'acu:chat-visibility', visible: true}, origin);
      document.body.append(iframe);
    }, {origin, token, workspacePath});
    const frame = page.frameLocator('iframe');
    await page.waitForTimeout(5000);
    console.log('REOPEN_BODY', (await frame.locator('body').innerText()).slice(0, 4000));
    await frame.getByText(firstMarker, {exact: false}).first().click();
    await frame.getByTestId('user-message').filter({hasText: firstMarker}).waitFor({timeout: 60000});
    await frame.getByTestId('user-message').filter({hasText: secondMarker}).last().waitFor({timeout: 60000});
    await frame.getByTestId('assistant-message').filter({hasText: secondMarker}).last().waitFor({timeout: 60000});
    console.log('PASS: restarted Paseo reopened imported Codex timeline and response');
  } catch (error) {
    console.error('NATIVE_CODEX_REOPEN_ERROR', error.stack || error.message || String(error));
    process.exitCode = 1;
  } finally {
    shell.close();
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });

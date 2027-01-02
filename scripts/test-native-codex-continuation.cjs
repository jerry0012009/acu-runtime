const assert = require('node:assert/strict');
const http = require('node:http');
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright');

const origin = process.env.PASEO_NATIVE_URL;
const token = process.env.PASEO_NATIVE_FRAME_TOKEN;
const sessionID = process.env.PASEO_NATIVE_CODEX_SESSION;
const firstMarker = process.env.PASEO_NATIVE_FIRST_MARKER;
const secondMarker = process.env.PASEO_NATIVE_SECOND_MARKER;
const screenshot = process.env.PASEO_NATIVE_SCREENSHOT;
assert(origin && token && sessionID && firstMarker && secondMarker);

(async () => {
  const browser = await chromium.launch();
  const shell = http.createServer((_, res) => {
    res.setHeader('Content-Type', 'text/html');
    res.end('<!doctype html><body></body>');
  });
  const errors = [];
  let page;
  try {
    await new Promise(resolve => shell.listen(0, '127.0.0.1', resolve));
    page = await browser.newPage({locale: 'zh-CN', viewport: {width: 1440, height: 980}});
    page.on('pageerror', error => errors.push(`pageerror: ${error.message}`));
    page.on('console', message => {
      if (message.type() === 'error') errors.push(`console: ${message.text()}`);
    });
    page.on('websocket', socket => {
      socket.on('framereceived', payload => {
        const text = typeof payload === 'string' ? payload : String(payload);
        if (/import|error|failed|codex/i.test(text)) console.log('WS_RECEIVED', text.slice(0, 4000));
      });
      socket.on('framesent', payload => {
        const text = typeof payload === 'string' ? payload : String(payload);
        if (/import|error|failed|codex/i.test(text)) console.log('WS_SENT', text.slice(0, 4000));
      });
    });
    await page.goto('http://127.0.0.1:' + shell.address().port);
    await page.evaluate(({origin, token}) => {
      const iframe = document.createElement('iframe');
      iframe.name = 'acu-chat';
      iframe.src = origin + '/#acu=' + token;
      iframe.style = 'width:1400px;height:950px;border:0';
      iframe.onload = () => iframe.contentWindow.postMessage({type: 'acu:chat-visibility', visible: true}, origin);
      document.body.append(iframe);
    }, {origin, token});
    const frame = page.frameLocator('iframe');
    await frame.getByTestId('new-workspace-import-session').waitFor({timeout: 30000});
    await frame.getByTestId('new-workspace-import-session').click();
    const session = frame.getByTestId('import-session-session-codex-' + sessionID);
    await session.waitFor({timeout: 30000});
    assert((await session.innerText()).includes(firstMarker), 'first marker missing from import row');
    await session.click();
    const input = frame.getByTestId('message-input-root');
    await input.waitFor({timeout: 60000});
    await page.waitForTimeout(5000);
    const importedMessages = await frame.getByTestId('user-message').allInnerTexts();
    console.log('IMPORTED_USER_MESSAGES', JSON.stringify(importedMessages));
    assert(importedMessages.some(text => text.includes(firstMarker)), 'imported first turn missing from timeline');
    await input.click();
    await page.keyboard.type(secondMarker);
    await page.keyboard.press('Enter');
    await frame.getByTestId('user-message').filter({hasText: secondMarker}).last().waitFor({timeout: 30000});
    await frame.getByTestId('assistant-message').filter({hasText: secondMarker}).last().waitFor({timeout: 60000});
    if (screenshot) await page.screenshot({path: screenshot, mask: [frame.getByTestId('settings-host-picker')]});
    if (errors.length) console.log('PAGE_ERRORS', JSON.stringify(errors));
    console.log('FRAME_URL', page.frames()[1]?.url() || '');
    console.log('PASS: Paseo imported Codex session, sent second turn, and rendered its response');
  } catch (error) {
    if (screenshot) await page.screenshot({path: screenshot}).catch(() => {});
    console.error('NATIVE_CODEX_CONTINUATION_ERROR', error.stack || error.message || String(error));
    if (errors.length) console.error('PAGE_ERRORS', JSON.stringify(errors));
    process.exitCode = 1;
  } finally {
    shell.close();
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });

const assert = require('node:assert/strict');
const http = require('node:http');
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright');

const origin = process.env.PASEO_NATIVE_URL;
const token = process.env.PASEO_NATIVE_FRAME_TOKEN;
const sessionID = process.env.PASEO_NATIVE_CLAUDE_SESSION;
const firstMarker = process.env.PASEO_NATIVE_FIRST_MARKER;
const secondMarker = process.env.PASEO_NATIVE_SECOND_MARKER;
const responseText = process.env.PASEO_NATIVE_RESPONSE_TEXT || 'ACU_LOCAL_TEST_OK ' + secondMarker;
const screenshot = process.env.PASEO_NATIVE_SCREENSHOT;
const reopen = process.env.PASEO_NATIVE_REOPEN === '1';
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
        const text = typeof payload === 'string' ? payload : JSON.stringify(payload);
        console.log('WS_RECEIVED', text.slice(0, 8000));
      });
      socket.on('framesent', payload => {
        const text = typeof payload === 'string' ? payload : JSON.stringify(payload);
        console.log('WS_SENT', text.slice(0, 8000));
      });
    });
    page.on('response', async response => {
      if (response.status() >= 400 && /session|import/i.test(response.url())) {
        console.error('IMPORT_RESPONSE=' + response.status() + ' ' + response.url() + ' ' + (await response.text().catch(() => '')));
      }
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
    if (!reopen) {
      await frame.getByTestId('new-workspace-import-session').waitFor({timeout: 30000});
      await frame.getByTestId('new-workspace-import-session').click();
      const session = frame.getByTestId('import-session-session-claude-' + sessionID).first();
      await session.waitFor({timeout: 30000});
      assert((await session.innerText()).includes(firstMarker), 'first marker missing from Claude import row');
      await session.click();
      const input = frame.locator('[data-prompt-editor][contenteditable="true"]');
      await input.waitFor({timeout: 60000});
      await page.waitForTimeout(5000);
      const importedMessages = await frame.getByTestId('user-message').allInnerTexts();
      console.log('IMPORTED_USER_MESSAGES', JSON.stringify(importedMessages));
      assert(importedMessages.some(text => text.includes(firstMarker)), 'imported first Claude turn missing from timeline');
      await input.fill(secondMarker);
      console.log('EDITOR_TEXT_AFTER_FILL', JSON.stringify(await input.innerText()));
      await input.press('Enter');
      await frame.getByTestId('user-message').filter({hasText: secondMarker}).last().waitFor({timeout: 30000});
      await frame.getByTestId('assistant-message').filter({hasText: responseText}).last().waitFor({timeout: 30000});
      console.log('FRAME_URL', page.frames()[1]?.url() || '');
      if (screenshot) await page.screenshot({path: screenshot});
      console.log('PASS: Paseo imported Claude session, sent a second Runtime turn, and rendered its response');
    } else {
      await page.waitForTimeout(5000);
      const body = await frame.locator('body').innerText();
      console.log('REOPEN_BODY', body.slice(0, 5000));
      assert(body.includes(firstMarker), 'restarted Paseo lost imported first Claude turn');
      await frame.getByText(firstMarker, {exact: false}).first().click();
      await frame.getByTestId('user-message').filter({hasText: firstMarker}).waitFor({timeout: 60000});
      await frame.getByTestId('user-message').filter({hasText: secondMarker}).last().waitFor({timeout: 60000});
      await frame.getByTestId('assistant-message').filter({hasText: responseText}).last().waitFor({timeout: 60000});
      if (screenshot) await page.screenshot({path: screenshot});
      console.log('PASS: restarted Paseo reopened Claude timeline and response');
    }
    if (errors.length) console.log('PAGE_ERRORS', JSON.stringify(errors));
  } catch (error) {
    if (page) {
      try {
        const failedFrame = page.frames()[1];
        if (failedFrame) console.error('BODY_AFTER_FAILURE=' + (await failedFrame.locator('body').innerText()).slice(-8000));
      } catch (_) {}
    }
    if (screenshot) await page.screenshot({path: screenshot}).catch(() => {});
    console.error('NATIVE_CLAUDE_CONTINUATION_ERROR', error.stack || error.message || String(error));
    if (errors.length) console.error('PAGE_ERRORS', JSON.stringify(errors));
    process.exitCode = 1;
  } finally {
    shell.close();
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });

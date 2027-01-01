const assert = require('node:assert/strict');
const http = require('node:http');
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright');

const origin = process.env.PASEO_NATIVE_URL;
const token = process.env.PASEO_NATIVE_FRAME_TOKEN;
const marker = process.env.PASEO_NATIVE_WORKSPACE_MARKER;
const mode = process.env.PASEO_NATIVE_WORKSPACE_MODE || 'create';
const workspaceID = process.env.PASEO_NATIVE_WORKSPACE_ID;
const screenshot = process.env.PASEO_NATIVE_WORKSPACE_SCREENSHOT;
assert(origin && token && marker);

(async () => {
  const browser = await chromium.launch();
  const shell = http.createServer((_, res) => {
    res.setHeader('Content-Type', 'text/html');
    res.end('<!doctype html><body></body>');
  });
  let page;
  try {
    await new Promise(resolve => shell.listen(0, '127.0.0.1', resolve));
    page = await browser.newPage({locale: 'zh-CN', viewport: {width: 1440, height: 980}});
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
    await frame.getByTestId('sidebar-settings').waitFor({timeout: 30000});
    if (mode === 'create') {
      const create = frame.getByTestId('workspace-create-submit');
      await create.click();
      await frame.getByText('智能体', {exact: true}).click();
      const input = frame.getByTestId('message-input-root');
      await input.waitFor({timeout: 30000});
      const modelSelector = frame.getByTestId('combined-model-selector');
      await modelSelector.click();
      await frame.getByText(/^Sonnet 5\./).last().click();
      const editor = frame.locator('[data-prompt-editor][contenteditable="true"]');
      await editor.waitFor({timeout: 30000});
      await editor.fill(marker);
      await editor.press('Enter');
      await frame.getByTestId('user-message').filter({hasText: marker}).last().waitFor({timeout: 60000});
      await frame.getByTestId('assistant-message').filter({hasText: 'ACU_LOCAL_TEST_OK'}).last().waitFor({timeout: 60000});
      const frameURL = page.frames()[1]?.url() || '';
      assert.match(frameURL, /\/workspace\/wks_[0-9a-f]{16}$/i, 'created workspace URL has no stable session id');
      console.log('WORKSPACE_FRAME_URL=' + frameURL);
      console.log('PASS: created native local workspace and rendered marker response');
    } else {
      assert(workspaceID, 'restart requires the saved workspace ID');
      const currentURL = page.frames()[1]?.url() || '';
      const serverPrefix = currentURL.match(/^(https?:\/\/[^/]+\/h\/[^/]+)/)?.[1];
      const current = new URL(currentURL);
      const serverID = current.searchParams.get('serverId');
      const targetPrefix = serverPrefix || (serverID ? current.origin + '/h/' + serverID : '');
      if (targetPrefix) {
        await page.frames()[1].goto(targetPrefix + '/workspace/' + workspaceID + '#acu=' + token);
      }
      await frame.getByTestId('sidebar-settings').waitFor({timeout: 30000});
      await frame.getByText(marker, {exact: false}).first().click();
      await frame.getByTestId('user-message').filter({hasText: marker}).last().waitFor({timeout: 60000});
      await frame.getByTestId('assistant-message').filter({hasText: 'ACU_LOCAL_TEST_OK'}).last().waitFor({timeout: 60000});
      const frameURL = page.frames()[1]?.url() || '';
      assert.match(frameURL, /\/workspace\/wks_[0-9a-f]{16}$/i, 'reopened workspace URL has no stable session id');
      console.log('WORKSPACE_FRAME_URL=' + frameURL);
      console.log('PASS: restarted native local workspace reopened marker and response');
    }
    if (screenshot) await page.screenshot({path: screenshot});
  } catch (error) {
    if (page) {
      try {
        const failedFrame = page.frames()[1];
        if (failedFrame) console.error('BODY_AFTER_FAILURE=' + (await failedFrame.locator('body').innerText()).slice(-8000));
      } catch (_) {}
    }
    if (screenshot) await page.screenshot({path: screenshot}).catch(() => {});
    console.error('NATIVE_LOCAL_WORKSPACE_ERROR', error.stack || error.message || String(error));
    process.exitCode = 1;
  } finally {
    shell.close();
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });

const assert = require('node:assert/strict');
const http = require('node:http');
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright');

const origin = process.env.PASEO_NATIVE_URL;
const token = process.env.PASEO_NATIVE_FRAME_TOKEN;
const picked = process.env.PASEO_NATIVE_PICKED_PATH;
const screenshot = process.env.PASEO_NATIVE_SCREENSHOT;
const existingScreenshot = process.env.PASEO_NATIVE_EXISTING_SCREENSHOT;
assert(origin && token && picked);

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
    await page.evaluate(({origin, token, picked}) => {
      const requests = [];
      window.__acuFolderRequests = requests;
      window.addEventListener('message', event => {
        if (event.source === window && event.data?.type !== 'acu:office-folder-picker') return;
        if (event.data?.type !== 'acu:office-folder-picker') return;
        requests.push({initial: event.data.initial || '', requestId: event.data.requestId});
        const path = requests.length === 1 ? picked : '';
        event.source.postMessage({type: 'acu:office-folder-picked', requestId: event.data.requestId, path}, origin);
      });
      const iframe = document.createElement('iframe');
      iframe.name = 'acu-chat';
      iframe.src = origin + '/#acu=' + token;
      iframe.style = 'width:1400px;height:950px;border:0';
      iframe.onload = () => iframe.contentWindow.postMessage({type: 'acu:chat-visibility', visible: true}, origin);
      document.body.append(iframe);
    }, {origin, token, picked});
    const frame = page.frameLocator('iframe');
    await frame.getByTestId('sidebar-add-project').first().waitFor({timeout: 30000});
    await frame.getByTestId('sidebar-add-project').first().click();
    await frame.getByTestId('add-project-flow').waitFor({timeout: 30000});
    await frame.getByTestId('add-project-flow-browse').click();
    const existingInput = frame.getByTestId('add-project-flow-input');
    await existingInput.waitFor({timeout: 10000});
    assert.equal(await existingInput.inputValue(), picked, 'native Browse path did not reach Paseo Existing input');
    await frame.getByTestId('add-project-flow-browse').click();
    await page.waitForTimeout(300);
    assert.equal(await existingInput.inputValue(), picked, 'native picker cancel discarded the existing path');
    const requestCount = await page.evaluate(() => window.__acuFolderRequests.length);
    assert.equal(requestCount, 2, 'expected Browse and cancel callbacks');
    if (existingScreenshot) await page.screenshot({path: existingScreenshot});
    await frame.getByTestId('add-project-flow-tab-new-folder').click();
    const inputs = frame.getByTestId('add-project-flow-input');
    await inputs.first().fill('新建 文件夹');
    await frame.getByTestId('add-project-flow-location').click();
    const search = frame.getByPlaceholder('Search folders or enter a path');
    await search.fill(picked);
    const pathChoice = frame.getByText(picked, {exact: false}).last();
    await pathChoice.waitFor({timeout: 10000});
    await pathChoice.click();
    assert.equal(await frame.getByTestId('add-project-flow-location').getAttribute('aria-label'), 'Project location');
    const locationText = await frame.getByTestId('add-project-flow-location').innerText();
    assert(locationText.includes('中文') || locationText.includes('multi'), 'New folder parent path was not selected');
    if (screenshot) await page.screenshot({path: screenshot});
    console.log('PASS: native folder Browse, cancel, Chinese-space path, and New folder parent selection');
  } catch (error) {
    if (page) {
      try {
        const failedFrame = page.frames()[1];
        if (failedFrame) console.error('BODY_AFTER_FAILURE=' + (await failedFrame.locator('body').innerText()).slice(-8000));
      } catch (_) {}
    }
    if (screenshot) await page.screenshot({path: screenshot}).catch(() => {});
    console.error('NATIVE_FOLDER_PICKER_ERROR', error.stack || error.message || String(error));
    process.exitCode = 1;
  } finally {
    shell.close();
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });

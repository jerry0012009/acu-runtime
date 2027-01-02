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
        // Existing Browse succeeds, the next click exercises cancel, and the
        // third request is the New folder parent chooser.
        const path = requests.length === 1 || requests.length === 3 ? picked : '';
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
    const newBrowse = frame.locator('[data-acu-folder-browse-location]');
    assert.equal(await newBrowse.count(), 1, 'New folder Browse button is missing beside Location');
    assert.equal(await newBrowse.getAttribute('aria-label'), '浏览父目录');
    const browseRect = await newBrowse.boundingBox();
    const locationRect = await frame.getByTestId('add-project-flow-location').boundingBox();
    assert(browseRect && locationRect && Math.abs(browseRect.y - locationRect.y) < 4, 'New folder Browse is not beside Location');
    const nameInput = frame.getByTestId('add-project-flow-input');
    const name = await nameInput.inputValue();
    await newBrowse.click();
    await expectLocation(frame, picked);
    assert.equal(await nameInput.inputValue(), name, 'New folder Browse changed the project name');
    const requestsAfterNew = await page.evaluate(() => window.__acuFolderRequests.length);
    assert.equal(requestsAfterNew, 3, 'expected Existing Browse, cancel, and New folder Browse callbacks');
    const locationAfterBrowse = await frame.getByTestId('add-project-flow-location').innerText();
    assert.equal((locationAfterBrowse.match(/多盘 中文 folder with spaces/g) || []).length, 1, 'parent path was duplicated');
    const newFormText = await frame.getByTestId('add-project-flow').innerText();
    assert(newFormText.includes(name), 'New folder name disappeared after parent selection');
    await page.keyboard.press('Escape');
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

async function expectLocation(frame, expected) {
  await frame.getByTestId('add-project-flow-location').waitFor({timeout: 10000});
  await frame.getByTestId('add-project-flow-location').getByText(expected, {exact: false}).waitFor({timeout: 10000}).catch(async () => {
    const text = await frame.getByTestId('add-project-flow-location').innerText();
    assert(text.includes(expected), `selected parent path missing: ${text}`);
  });
}

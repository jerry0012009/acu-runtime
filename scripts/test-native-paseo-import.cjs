const assert = require('node:assert/strict');
const http = require('node:http');
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright');

const origin = process.env.PASEO_NATIVE_URL;
const token = process.env.PASEO_NATIVE_FRAME_TOKEN;
const expected = process.env.PASEO_NATIVE_EXPECTED_SESSION;
const expectedTestID = process.env.PASEO_NATIVE_EXPECTED_TEST_ID;
assert(origin && token && expected && expectedTestID, 'native import fixture requires URL, token, expected session and test id');

(async () => {
  const browser = await chromium.launch();
  const shell = http.createServer((_, res) => {
    res.setHeader('Content-Type', 'text/html');
    res.end('<!doctype html><body></body>');
  });
  try {
    await new Promise(resolve => shell.listen(0, '127.0.0.1', resolve));
    const page = await browser.newPage({locale: 'zh-CN', viewport: {width: 1280, height: 900}});
    await page.goto('http://127.0.0.1:' + shell.address().port);
    await page.evaluate(({origin, token}) => {
      const iframe = document.createElement('iframe');
      iframe.name = 'acu-chat';
      iframe.src = origin + '/#acu=' + token;
      iframe.style = 'width:1250px;height:870px;border:0';
      iframe.onload = () => iframe.contentWindow.postMessage({type: 'acu:chat-visibility', visible: true}, origin);
      document.body.append(iframe);
    }, {origin, token});
    const frame = page.frameLocator('iframe');
    await frame.getByTestId('new-workspace-import-session').waitFor({timeout: 30000});
    await frame.getByTestId('new-workspace-import-session').click();
    const session = frame.getByTestId(expectedTestID).first();
    await session.waitFor({timeout: 30000});
    assert((await session.innerText()).includes(expected), 'imported session title missing');
    console.log('PASS: Paseo native import sheet discovered isolated Claude session');
  } finally {
    shell.close();
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });

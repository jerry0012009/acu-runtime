const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium, webkit } = require(process.env.PLAYWRIGHT_MODULE);

(async () => {
  const engine = process.platform === 'darwin' || process.env.WEBKIT_BIN ? webkit : chromium;
  const browser = await engine.launch({executablePath: process.env.WEBKIT_BIN || undefined});
  try {
    const page = await browser.newPage({ viewport: { width: 1440, height: 950 }, colorScheme: 'dark', locale: 'zh-CN' });
    page.setDefaultTimeout(12000);
    await page.goto(process.argv[2]);
    const advanced = page.locator('[data-action="agent"][data-agent-id="codex"]');
    const frame = page.frameLocator('iframe.native-frame');
    const details = frame.locator('#agents .row.agent[data-id="codex"] .ag-link').first();
    const toggle = page.locator('.sidebar-toggle');
    const screenshot = async name => {
      if (process.env.ACU_SCREENSHOTS) await page.screenshot({path: path.join(process.env.ACU_SCREENSHOTS, `${name}.png`)});
    };
    await advanced.click();
    await details.waitFor();
    const close = frame.locator('.whatsnew .bar button.primary');
    await close.waitFor({timeout: 3000}).catch(error => { if (error.name !== 'TimeoutError') throw error; });
    if (await close.isVisible()) await close.click();
    if (await details.getAttribute('aria-expanded') === 'false') await details.click();
    const view = frame.locator('#view-agents');
    await page.waitForFunction(() => {
      const scroller = document.querySelector('.native-frame').contentDocument.querySelector('#view-agents');
      return scroller.scrollHeight > scroller.clientHeight + 160;
    });
    await view.evaluate(element => element.scrollTo({top: 0, behavior: 'instant'}));
    const original = await frame.locator('body').elementHandle();
    const initial = await page.locator('iframe.native-frame').boundingBox();
    const checkFrame = async () => {
      assert(await original.evaluate(body => body.isConnected && body.clientWidth > 0 && body.clientHeight > 0), 'Magpie document was replaced or hidden');
      assert(await details.isVisible(), '高级配置 + 折叠侧栏 + 页面仍可见');
    };
    await screenshot('expanded');
    await toggle.click();
    await page.waitForFunction(() => document.querySelector('.main-shell')?.offsetLeft === 68);
    await checkFrame();
    assert((await page.locator('iframe.native-frame').boundingBox()).width > initial.width);
    await screenshot('collapsed');
    await details.click();
    await frame.locator('[data-id="codex"] .ag-link[aria-expanded="false"]').first().waitFor();
    await details.click();
    await frame.locator('[data-id="codex"] .ag-link[aria-expanded="true"]').first().waitFor();
    await view.hover();
    await page.mouse.wheel(0, 240);
    await page.waitForFunction(() => document.querySelector('.native-frame').contentDocument.querySelector('#view-agents').scrollTop > 0);
    await toggle.click();
    const handle = page.locator('[data-sidebar-resizer]');
    await handle.hover();
    await page.mouse.down();
    await page.mouse.move(300, 450, { steps: 6 });
    await page.mouse.up();
    const width = await page.locator('.sidebar').evaluate(element => element.offsetWidth);
    assert(width > 260);
    await toggle.click();
    await page.emulateMedia({ colorScheme: 'light' });
    await frame.locator('html[data-acu-theme="light"]').waitFor();
    await checkFrame();
    for (const target of ['overview', 'conversation', 'settings', 'overview']) {
      await page.locator(`nav [data-page="${target}"]`).click();
      assert.equal(await page.locator('.native-frame').count(), 0);
    }
    await advanced.click();
    await details.waitFor();
    assert.equal(await toggle.getAttribute('aria-expanded'), 'false');
    await toggle.click();
    await page.waitForFunction(expected => document.querySelector('.main-shell').offsetLeft === expected, width);
    assert(await details.isVisible());
    console.log(`${engine.name()}: Magpie 高级配置 + 折叠侧栏 + 页面仍可见，展开、拖宽、滚动、切换主题和导航通过`);
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });

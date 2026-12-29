// Run via TestPiDesktopWindow only, with a temporary HOME and a mock upstream.
const { chromium } = require(process.env.PLAYWRIGHT_MODULE);
const { spawn } = require('node:child_process');
const path = require('node:path');
const PPT = require('pptxgenjs');

(async () => {
  const home = process.cwd();
  const file = path.join(home, 'sample.pptx');
  const ppt = new PPT();
  ppt.addSlide().addText('Sample');
  await ppt.writeFile({ fileName: file });
  const args = ['--disable-gpu', '--remote-debugging-port=0', `--user-data-dir=${home}/userData`];
  if (process.getuid() === 0) args.push('--no-sandbox');
  const pi = spawn(path.join(process.env.ACU_PI_TEST_DESKTOP, 'pi-desktop'), args, {
    env: { HOME: home, PATH: process.env.PATH, DISPLAY: process.env.DISPLAY, XAUTHORITY: process.env.XAUTHORITY, LANG: 'en_US.UTF-8' },
  });
  let browser;
  try {
    const endpoint = await new Promise((resolve, reject) => {
      pi.stderr.on('data', data => {
        const match = String(data).match(/DevTools listening on (ws:\/\/\S+)/);
        if (match) resolve(match[1]);
      });
      pi.once('error', reject);
      pi.once('exit', code => reject(new Error(`PI-Desktop exited: ${code}`)));
      setTimeout(() => reject(new Error('PI-Desktop startup timed out')), 15000).unref();
    });
    browser = await chromium.connectOverCDP(endpoint);
    const context = browser.contexts()[0];
    let page;
    for (let i = 0; i < 50 && !page; i++) {
      await new Promise(resolve => setTimeout(resolve, 300));
      for (const candidate of context.pages()) {
        if (await candidate.locator('.composer-input').count()) page = candidate;
      }
    }
    if (!page) throw new Error('Main PI-Desktop window not found');
    page.setDefaultTimeout(15000);
    await page.getByText('acu-runtime/acu-auto', {exact:true}).first().waitFor();
    // On a fresh profile the client presents its own guide and release notes.
    await page.waitForTimeout(3000);
    const skip = page.locator('.startup-guide-actions button').first();
    if (await skip.isVisible()) await skip.click();
    await page.waitForTimeout(1000);
    const next = page.locator('.update-card-nav-btn').last();
    for (let i = 0; i < 12 && await next.isVisible(); i++) await next.click();
    const input = page.locator('.composer-input').first();
    await input.click();
    const box = await input.boundingBox();
    const cdp = await context.newCDPSession(page);
    for (const type of ['dragEnter', 'dragOver', 'drop']) {
      await cdp.send('Input.dispatchDragEvent', { type, x: box.x + 5, y: box.y + 5,
        data: { items: [], files: [file], dragOperationsMask: 1 } });
    }
    await page.getByText('sample.pptx').first().waitFor();
    await input.click();
    await page.keyboard.type('Read the presentation');
    await page.keyboard.press('Enter');
    await page.getByText('REPLY_OK').first().waitFor();
  } finally {
    pi.kill('SIGKILL');
    await browser?.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });

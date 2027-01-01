const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { spawn, execFileSync } = require('node:child_process');
const { setTimeout: delay } = require('node:timers/promises');
const { chromium, webkit } = require(process.env.PLAYWRIGHT_MODULE);
const windows = process.platform === 'win32';
const origin = 'http://127.0.0.1:48261';
const inspect = 'http://127.0.0.1:48262';
const output = 'dist/office-measurements';
const editor = '[data-prompt-editor][contenteditable="true"]';
const elapsed = start => Math.round(performance.now() - start);

async function until(check, label) {
  const deadline = Date.now() + 90000;
  do {
    const value = await check();
    if (value) return value;
    await delay(80);
  } while (Date.now() < deadline);
  throw new Error(`Timeout: ${label}`);
}

function nodeMemory() {
  if (windows) return Number(execFileSync('powershell.exe', ['-NoProfile', '-Command', '((Get-Process node -ErrorAction SilentlyContinue | Where-Object { $_.Path -like "*\\office\\bin\\node.exe" } | Measure-Object WorkingSet64 -Sum).Sum / 1MB)'], {encoding:'utf8'}));
  return execFileSync('ps', ['-axo','rss=,command='], {encoding:'utf8'}).split('\n').filter(line => line.includes('/office/bin/node ')).reduce((sum,line) => sum + parseInt(line,10)/1024, 0);
}

async function measure(file, mode) {
  const stats = { mode, platform:process.platform, officeCalls:0 };
  const started = performance.now();
  const executable = path.resolve(file);
  const app = spawn(executable, ['--listen','127.0.0.1:48261', ...(windows ? ['--inspect-port','48262'] : ['--background'])], {
    cwd:path.dirname(executable), stdio:'inherit',
    env:{...process.env, HTTPS_PROXY:'http://127.0.0.1:1', HTTP_PROXY:'http://127.0.0.1:1', NO_PROXY:'localhost,127.0.0.1', MAGPIE_NO_STATS:'1', DO_NOT_TRACK:'1', DISABLE_TELEMETRY:'1'},
  });
  const exited = new Promise(resolve => app.once('exit',resolve));
  let page, browser, headers, requestStart, responseEnd;
  try {
    const html = await until(() => fetch(origin).then(response => response.text()).catch(() => null), 'Runtime');
    headers = {'Content-Type':'application/json',Origin:origin,'X-ACU-Token':html.match(/name="acu-token" content="([^"]+)"/)[1]};
    if (mode === 'seed') {
      await until(async () => (await (await fetch(origin+'/runtime/status')).json()).ready, 'Magpie');
      const saved = await fetch(origin+'/api/provider/save', {method:'POST', headers, body:JSON.stringify({id:'acu-runtime',name:'ACU',new:true,key:'sk-acu-offline-test-only',chat:'https://fixture.acu.best/v1',responses:'https://fixture.acu.best/v1',models:['acu-auto','gpt-6.1-sol']})});
      assert(saved.ok && !(await saved.json()).error, 'Magpie refused test provider');
      return;
    }
    if (windows) {
      await until(() => fetch(inspect+'/json/version').then(response => response.ok).catch(() => false), 'WebView2');
      browser = await chromium.connectOverCDP(inspect);
      page = await until(() => browser.contexts()[0].pages().find(candidate => candidate.url().startsWith(origin) && !candidate.url().includes('/panel')), 'workbench');
    } else {
      browser = await webkit.launch();
      page = await browser.newPage({viewport:{width:1240,height:850}});
    }
    page.on('request', request => {
      if (request.url() === origin+'/runtime/office') { requestStart = performance.now(); stats.officeCalls++; }
    });
    page.on('response', response => {
      if (response.url() === origin+'/runtime/office') {
        responseEnd = performance.now();
        if (stats.officeCalls === 1) stats.officeMs = elapsed(requestStart);
        else stats.repeatOfficeMs = elapsed(requestStart);
        stats.serverTiming = response.headers()['server-timing'];
        console.log('Office', response.status(), stats.officeMs, stats.serverTiming);
      }
    });
    if (!windows) await page.goto(origin);
    const chat = page.locator('button[data-page="conversation"]');
    await page.locator('.quick-check.complete').first().waitFor({timeout:60000});
    stats.workbenchMs = elapsed(started);
    const frame = page.frameLocator('iframe[title="ACU 对话"]');
    const input = frame.locator(editor).first();
    if (mode === 'warm') {
      await input.waitFor({state:'attached',timeout:85000});
      stats.preparedMs = elapsed(started);
      stats.webMs = elapsed(responseEnd);
      assert.equal(await page.evaluate(() => document.activeElement.tagName === 'IFRAME'), false);
      assert.equal(await page.locator('.paseo-ui').isVisible(), false);
      stats.preloadNodeMiB = Math.round(nodeMemory());
      await delay(500);
    }
    for (const phase of ['click','repeat']) {
      const begin = performance.now();
      await chat.click();
      await input.waitFor({timeout:85000});
      if (phase === 'click' && mode !== 'warm') stats.webMs = elapsed(responseEnd);
      await input.click();
      await page.keyboard.insertText('ACU');
      await input.filter({hasText:'ACU'}).waitFor();
      stats[phase+'Ms'] = elapsed(begin);
      await page.keyboard.press('ControlOrMeta+a');
      await page.keyboard.press('Backspace');
      if (phase === 'click') {
        stats.nodeMiB = Math.round(nodeMemory());
        await page.screenshot({path:`${output}/${mode}.png`});
        await page.locator('button[data-page="overview"]').click();
        await chat.waitFor();
      }
    }
    stats.version = (await (await fetch(origin+'/runtime/status')).json()).version;
    if (mode !== 'previous') assert.equal(stats.officeCalls, 1);
  } finally {
    console.log(JSON.stringify(stats));
    fs.writeFileSync(`${output}/${mode}.json`, JSON.stringify(stats,null,2));
    await page?.screenshot({path:`${output}/${mode}-end.png`,timeout:5000}).catch(()=>{});
    if (headers) await fetch(origin+'/runtime/desktop/quit', {method:'POST',headers,body:'{}'}).catch(()=>{});
    await browser?.close().catch(()=>{});
    await Promise.race([exited, delay(10000,undefined,{ref:false})]);
    if (app.exitCode === null) app.kill('SIGKILL');
    await delay(1500);
  }
}

(async () => {
  assert(process.env.GITHUB_ACTIONS && process.env.RUNNER_ENVIRONMENT === 'github-hosted');
  fs.mkdirSync(output,{recursive:true});
  const [previous, candidate] = process.argv.slice(2);
  await measure(previous,'seed');
  await measure(previous,'previous');
  await measure(candidate,'cold');
  await measure(candidate,'warm');
  process.env.PATH = process.env.PATH.split(path.delimiter).filter(entry => !entry.includes('.build')).join(path.delimiter);
  process.env.ACU_CODEX_PATH = path.resolve('.build/no-codex');
  await measure(candidate,'no-codex');
})().catch(error => { console.error(error); process.exitCode = 1; });

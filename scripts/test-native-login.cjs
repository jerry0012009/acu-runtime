const assert = require('node:assert/strict');
const path = require('node:path');
const { createRequire } = require('node:module');
const { spawn } = require('node:child_process');

const root = process.env.ACU_TEST_WORKSPACE || path.resolve(__dirname, '../..');
const { chromium } = process.env.PLAYWRIGHT_MODULE ? require(process.env.PLAYWRIGHT_MODULE) : createRequire(path.join(root, '.build/package.json'))('playwright');
const fs = require('node:fs');
const os = require('node:os');
const ownedProfile = !process.env.ACU_NATIVE_PROFILE;
const profile = process.env.ACU_NATIVE_PROFILE || fs.mkdtempSync(path.join(os.tmpdir(), 'acu-native-login-'));
const port = Number(process.env.ACU_NATIVE_INSPECT_PORT || 9231);
const native = spawn(process.env.ACU_NATIVE_TEST_EXE || path.join(root, '.build/acu-runtime-native-login-smoke.exe'), ['-test.run', '^TestNativeLoginSmoke$', '-test.v'], {
  env: { ...process.env, ACU_NATIVE_LOGIN_SMOKE: '1', ACU_NATIVE_PROFILE: profile, ACU_NATIVE_INSPECT_PORT: String(port) },
  windowsHide: true,
});
let output = '';
native.stdout.on('data', chunk => { output += chunk; });
native.stderr.on('data', chunk => { output += chunk; });
const exited = new Promise((resolve, reject) => { native.once('exit', resolve); native.once('error', reject); });
const pause = milliseconds => new Promise(resolve => setTimeout(resolve, milliseconds));

async function until(check, timeout = 60000) {
  const deadline = Date.now() + timeout;
  while (Date.now() < deadline) {
    const result = await check();
    if (result) return result;
    await pause(200);
  }
  throw new Error('native login / renewal smoke test timed out');
}

async function run() {
  let browser;
  let page;
  let refreshes = 0;
  let fixtureUser = 1, browserLogouts = 0;
  const accountControls = process.env.ACU_NATIVE_ACCOUNT_CONTROLS === '1';
  try {
    await until(async () => {
      try { return (await fetch(`http://127.0.0.1:${port}/json/version`)).ok; } catch { return false; }
    });
    browser = await chromium.connectOverCDP(`http://127.0.0.1:${port}`);
    const context = browser.contexts()[0];
    await context.route('http://127.0.0.1:*/runtime/update/check', route => route.fulfill({contentType:'application/json',body:JSON.stringify({phase:'current',current:'0.1.55'})}));
    if (process.env.ACU_NATIVE_PROFILE) await context.addCookies([{ name: 'acu-isolated-persistence-check', value: 'fixture-only', url: 'https://acu.best', httpOnly: true, secure: true, sameSite: 'Lax', expires: Math.floor(Date.now()/1000)+3600 }]);
    await context.route(/^https:\/\/(acu\.best|console\.acucompute\.com)\//, async route => {
      const request = route.request();
      const path = new URL(request.url()).pathname;
      if (path === '/api/user/auth/logout') {
        assert(accountControls);
        browserLogouts++;
        // The old cookie-only request received success even without a session
        // cookie. This response does not revoke the fixture's active session.
        return route.fulfill({json:{success:true,message:''}});
      }
      if (path === '/api/user/auth/refresh') {
        if (accountControls && fixtureUser === 0) return route.fulfill({status:401,json:{success:false,code:'AUTH_SESSION_REVOKED'}});
        if (accountControls && fixtureUser > 1) {
          const label = fixtureUser === 2 ? 'switched' : 'relogin';
          return route.fulfill({json:{success:true,data:{access_token:`fixture-${label}-access`,access_expires_at:Math.floor(Date.now()/1000)+900,session:{sid:`fixture-${label}-session`}}}});
        }
        refreshes++;
        if (refreshes === 2) return route.fulfill({ status: 503, contentType: 'application/json', body: JSON.stringify({ success: false, code: 'AUTH_INTERNAL_ERROR' }) });
        const renewed = refreshes > 2;
        return route.fulfill({ contentType: 'application/json', body: JSON.stringify({ success: true, data: {
          access_token: renewed ? 'fixture-renewed-access' : 'fixture-first-access',
          access_expires_at: Math.floor(Date.now() / 1000) + (renewed ? 900 : 5),
          session: { sid: 'fixture-server-session' },
        } }) });
      }
      await route.fulfill({ contentType: 'text/html', body: '<!doctype html><meta charset="utf-8"><title>隔离登录测试</title><button id="fixture-login" onclick="history.pushState({},\'\',\'/dashboard\');this.remove()">登录隔离测试账号</button>' });
    });
    page = await until(() => context.pages().find(candidate => candidate.url().startsWith('http://127.0.0.1:') && !candidate.url().includes('/panel')));
    await page.waitForSelector('meta[name="acu-token"]', { state: 'attached' });
    const call = (endpoint, input) => page.evaluate(async ({ endpoint, input }) => {
      const token = document.querySelector('meta[name="acu-token"]').content;
      const response = await fetch(endpoint, { method: input === undefined ? 'GET' : 'POST', headers: { 'X-ACU-Token': token, 'Content-Type': 'application/json' }, body: input === undefined ? undefined : JSON.stringify(input) });
      if (!response.ok) throw new Error(`Runtime test request failed: ${response.status}`);
      return response.json();
    }, { endpoint, input });
    const loginOpened = context.waitForEvent('page');
    await call('/runtime/account/login', { site: 'acu.best' });
    const login = await loginOpened;
    await login.locator('#fixture-login').click();
    await until(async () => (await call('/runtime/status')).account?.selected === 7);
    await page.selectOption('#quick-key', 'account:9');
    await until(async () => (await call('/runtime/status')).account?.selected === 9).catch(async error => {
      console.error('Native Key switch state:', (await page.locator('body').innerText()).slice(-2000));
      throw error;
    });
    await until(async () => {
      const status = await call('/runtime/status');
      return refreshes >= 3 && status.account?.loggedIn && !status.account.refreshing && !status.account.error;
    });
    assert.equal(login.isClosed(), false, 'login WebView must remain available for silent renewal');
    assert.equal((await call('/runtime/status')).account.selected, 9, 'renewal must preserve the user-selected Key');
    await page.locator('[data-page="preferences"]').click().catch(async error => {console.error('Native modal:', await page.locator('#overlay').innerText());throw error;});
    await page.locator('.preference-secondary > summary').filter({hasText:'近期变化'}).click({timeout: 60000});
    await page.getByText('摘要更新', { exact: true }).waitFor().catch(async error => { console.error('Native preference view:', (await page.locator('body').innerText()).slice(-4000)); throw error; });
    await page.locator('.preference-change summary').focus();
    await page.keyboard.press('Enter');
    assert.equal(await page.locator('.preference-change details').getAttribute('open'), '');
    const details = await page.locator('.preference-change details').elementHandle();
    for (const label of ['折叠侧边栏', '展开侧边栏']) {
      await page.getByRole('button', { name: label }).click();
      assert(await details.evaluate(element => element.isConnected && element.open), 'WebView2 sidebar toggle replaced the active page');
    }
    const fs = require('node:fs');
    const screenshotDirectory = path.join(root, 'output/runtime-preferences');
    fs.mkdirSync(screenshotDirectory, { recursive: true });
    await page.screenshot({ path: path.join(screenshotDirectory, 'preferences-native-windows.png'), fullPage: true });
    await page.locator('.starfish-svg').waitFor();
    assert.equal(await page.locator('.starfish-ray-list button').count(),process.env.ACU_NATIVE_STARFISH_MODE==='bipolar'?192:3);
    const graphOutput=path.join(root,'output/runtime-starfish');fs.mkdirSync(graphOutput,{recursive:true});
    for(const colorScheme of ['light','dark'])for(const width of [920,1240]){
      await page.emulateMedia({colorScheme});await page.setViewportSize({width,height:850});
      await page.waitForFunction(theme=>document.documentElement.dataset.acuTheme===theme,colorScheme);
      await page.evaluate(()=>scrollTo(0,0));
      await page.screenshot({path:path.join(graphOutput,`native-${process.env.ACU_NATIVE_STARFISH_MODE||'ordinary'}-${colorScheme}-${width}.png`),fullPage:false});
    }
    assert.equal((await call('/runtime/status')).account.selected, 9, 'viewing preferences must preserve the selected Key');
    if (accountControls) {
      const accountOutput = path.join(root, 'output/runtime-account-controls');
      fs.mkdirSync(accountOutput, {recursive:true});
      await page.getByRole('navigation', { name: '主导航', exact: true })
        .getByRole('button', { name: '工作台', exact: true }).click();
      const openSwitch = async () => {
        await page.locator('#home-connection .account-name').click({timeout: 60000});
        const opened = context.waitForEvent('page');
        await page.getByRole('button',{name:'切换登录',exact:true}).click();
        return opened;
      };
      await page.locator('#home-connection .account-name').click({timeout: 60000});
      await page.locator('#connection-manager').screenshot({path:path.join(accountOutput,'0.1.188-windows-manage-connection.png')});
      await page.locator('#connection-manager [data-action="manage-connection"]').click();
      const failedSwitch = await openSwitch();
      assert(!(await context.cookies('https://acu.best')).some(cookie => cookie.name === 'new_api_refresh'));
      await failedSwitch.getByRole('button',{name:'退出当前账号并切换',exact:true}).click();
      await failedSwitch.getByText(/^退出未完成：/).waitFor();
      assert.equal((await call('/runtime/status')).account.username,'Native fixture');
      await page.locator('#home-connection [data-action="account-cancel"]').click();
      await until(() => failedSwitch.isClosed());
      assert.equal((await call('/runtime/status')).account.username,'Native fixture');

      const switching = await openSwitch();
      await switching.getByRole('button',{name:'退出当前账号并切换',exact:true}).click();
      await switching.getByText('当前账号已退出，请登录要切换的账号。',{exact:true}).waitFor();
      await until(async () => { const account = (await call('/runtime/status')).account; return account.pending && !account.loggedIn; });
      await until(() => login.isClosed());
      assert.equal(browserLogouts,0,'switch must rely on authenticated native revocation rather than the cookie-only response');
      fixtureUser = 2;
      await switching.locator('#fixture-login').click();
      await until(async () => (await call('/runtime/status')).account.username === 'Second fixture');

      await page.locator('#home-connection .account-name').click();
      const logout = page.locator('#connection-manager').getByRole('button',{name:'退出登录',exact:true});
      const dialog = page.getByRole('dialog');
      await logout.click();
      await dialog.getByRole('button',{name:'取消',exact:true}).click();
      assert.equal((await call('/runtime/status')).account.username,'Second fixture');
      await logout.click();
      await dialog.getByRole('button',{name:'退出登录',exact:true}).click();
      await page.getByText(/HTTP 503/).waitFor();
      assert.equal((await call('/runtime/status')).account.username,'Second fixture');
      await logout.click();
      await dialog.getByRole('button',{name:'退出登录',exact:true}).click();
      await until(() => switching.isClosed());
      assert.equal((await call('/runtime/status')).account.loggedIn,false);
      assert.equal(await page.locator('#quick-key option[value="account:9"]').count(),0);
      assert(await page.locator('#quick-key option[value="local:acu-runtime"]').count());
      const unauthorized = await page.evaluate(async () => (await fetch('/runtime/preferences/profile',{headers:{'X-ACU-Token':document.querySelector('meta[name="acu-token"]').content}})).status);
      assert.equal(unauthorized,401);
      const opened = context.waitForEvent('page');
      await page.locator('#home-connection [data-action="account-login"]').click();
      const loginAgain = await opened;
      fixtureUser = 3;
      await loginAgain.locator('#fixture-login').click();
      await until(async () => (await call('/runtime/status')).account.selected === 7);
      await page.selectOption('#quick-key','account:9');
      await until(async () => (await call('/runtime/status')).account.selected === 9);

      await page.route('**/runtime/tapnow', route => route.fulfill({json:{editions:[{
        edition:'companion',connection:'waiting',reloadRequired:true,prepared:'0.1.41',path:'C:\\Fixture\\TapNow\\companion',
      }]}}));
      await page.locator('[data-agent-section="other"] > summary').click();
      const step1 = page.locator('#tapnow-companion-chrome'), step2 = page.locator('#tapnow-companion-load');
      await page.locator('#tapnow-companion-connect').click();
      await page.getByRole('heading',{name:'连接 TapNow 插件',exact:true}).waitFor();
      await step1.focus();
      await page.keyboard.press('Enter');
      await page.getByRole('heading',{name:'打开 Chrome 扩展页',exact:true}).waitFor();
      await page.keyboard.press('Tab');
      assert(await step2.evaluate(button => button === document.activeElement));
      await page.keyboard.press('Space');
      await page.getByRole('heading',{name:'在扩展页加载插件',exact:true}).waitFor();
      await page.locator('.tapnow-install-guide').screenshot({path:path.join(accountOutput,'0.1.188-windows-tapnow-tutorial.png')});
      console.log('PASS: Windows WebView2 switch failure, cancel, switch, logout failure, revoked local access, relogin and keyboard tutorial navigation.');
    }
    await call('/runtime/desktop/quit', {});
    await browser.close(); browser = null;
    const exitCode = await exited;
    process.stdout.write(output);
    assert.equal(exitCode, 0, 'native Go assertions failed');
    process.stdout.write('PASS: native login, Key switching, transient refresh failure, access expiry, silent recovery and preference comparison.\n');
  } finally {
    if (native.exitCode === null) {
      try {
        if (page && !page.isClosed()) await page.evaluate(() => fetch('/runtime/desktop/quit', { method: 'POST', headers: { 'X-ACU-Token': document.querySelector('meta[name="acu-token"]').content } }));
      } catch {}
    }
    if (browser) await browser.close().catch(() => {});
    await Promise.race([exited, pause(15000)]);
    if (ownedProfile && native.exitCode !== null && path.dirname(profile) === os.tmpdir() && path.basename(profile).startsWith('acu-native-login-')) {
      await fs.promises.rm(profile, {recursive:true,force:true,maxRetries:50,retryDelay:200});
    }
  }
}

run().catch(error => { process.stderr.write(`${error.stack}\n${output}`); process.exitCode = 1; });

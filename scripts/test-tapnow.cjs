const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const os = require('node:os');
const { chromium } = require(process.env.ACU_PLAYWRIGHT || process.env.PLAYWRIGHT_MODULE || 'playwright');

const origin = process.env.ACU_TEST_ORIGIN || 'http://127.0.0.1:18761';
const output = path.resolve('.build/tapnow-browser');
fs.mkdirSync(output, { recursive: true });
const status = { ready: true, desktop: true, agents: [
  { id:'codex', name:'Codex', detected:true, connected:false, modelOptions:[{value:'acu/acu-auto',ref:'acu/acu-auto',label:'acu-auto'}] },
  { id:'workbuddy', name:'WorkBuddy', detected:false },
], connection:{ known:true, configured:true, provider:'acu', choices:[{id:'acu',name:'ACU',masked:'sk-***fixture',models:['acu-auto','gpt-6.1-sol']}] }, account:{loggedIn:true,identity:'first-session',username:'demo-user',keys:[{id:7,available:true}],selected:7} };
let installCount = 0, phase = 'unknown', prepared = '', latest = '0.1.32', reloadRequired = false, confirmed = false, checks = 0, legacyModel = 'gpt-6.1-sol';
let logoutFails = true;
const calls=[];
const tapnowState = () => ({editions:['companion','backup'].map(edition => ({edition,installAvailable:true,connection:edition==='companion'?(confirmed?'configured':phase):'unknown',reloadRequired,prepared:edition==='companion'?prepared:undefined,latest,update:edition==='companion'&&!!prepared&&prepared!==latest,path:'/isolated/ACURuntime/用户 插件目录/'+edition,version:confirmed?prepared:undefined,provider:edition==='companion'?'acu':undefined,model:edition==='companion'?legacyModel:undefined,confirmedAt:confirmed?'2026-11-14T18:00:00Z':undefined}))});

async function main() {
  const browser = await chromium.launch({ headless:true, args:['--no-sandbox'] });
  const errors=[];
  try {
    const page = await browser.newPage();
    page.on('pageerror',e=>errors.push(e.message));
    const screenshotStep = async step => {
      for(const width of [320,390,768,1440]) for(const theme of ['light','dark']) {
        await page.setViewportSize({width,height:1000});await page.emulateMedia({colorScheme:theme});
        assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,`${step} ${width} ${theme} overflow`);
        const controls=await page.locator('.tapnow-agent button,.tapnow-agent select').evaluateAll(elements=>elements.map(e=>({sw:e.scrollWidth,cw:e.clientWidth})));
        assert(controls.every(e=>e.sw<=e.cw+2),`${step} ${width} clipped control`);
        await page.screenshot({path:path.join(output,`${step}-${width}-${theme}.png`),fullPage:true});
      }
    };
    await page.route('**/runtime/**', async route=> {
      const url=new URL(route.request().url());
      calls.push(url.pathname);
      let result={};
      if(url.pathname==='/runtime/status') result=status;
      else if(url.pathname==='/runtime/account/logout') {
        assert.equal(route.request().headers()['x-acu-account-identity'], 'first-session');
        if (logoutFails) return route.fulfill({status:409,json:{error:'当前会话退出失败，请重试'}});
        status.account = {};
      }
      else if(url.pathname==='/runtime/account/login' && !route.request().postDataJSON().switchAccount) {
        status.account = {loggedIn:true,identity:'second-session',username:'new-demo-user',keys:[]};
      }
      else if(url.pathname==='/runtime/tapnow/configure') {assert.equal(route.request().postDataJSON().model,'gpt-6.1-sol');installCount++;reloadRequired=prepared!==latest;prepared=latest;phase=confirmed && reloadRequired?'reload':'waiting';confirmed=false;result=tapnowState();}
      else if(url.pathname==='/runtime/tapnow/connect') {
        const body=route.request().postDataJSON();
        assert.equal(body.provider,'acu');
        legacyModel=body.model;
        phase='waiting';confirmed=false;result=tapnowState();
      }
      else if(url.pathname==='/runtime/tapnow/cancel') {phase='unknown';result=tapnowState();}
      else if(url.pathname==='/runtime/tapnow/check') {checks++;result=tapnowState();}
      else if(url.pathname==='/runtime/tapnow/browser') result={state:tapnowState(),address:'chrome://extensions/',manualNavigationRequired:true};
      else if(url.pathname==='/runtime/tapnow/open') result=tapnowState();
      else if(url.pathname==='/runtime/tapnow/canvas') result=tapnowState();
      else if(url.pathname.startsWith('/runtime/tapnow/copy-'))return route.fulfill({status:400,json:{error:'clipboard unavailable'}});
      else if(url.pathname==='/runtime/tapnow') result=tapnowState();
      await route.fulfill({json:result});
    });
    for (let attempt=0; attempt<100; attempt++) {
      try { if ((await fetch(origin)).ok) break; } catch {}
      if (attempt===99) throw Error('Runtime UI fixture did not start');
      await new Promise(resolve=>setTimeout(resolve,100));
    }
    await page.goto(origin);
    await page.locator('[data-agent="codex"]').waitFor();
    const username = page.getByRole('button',{name:'demo-user',exact:true});
    await username.click();
    assert.equal(await username.getAttribute('aria-expanded'),'true');
    assert(!calls.includes('/runtime/account/login'));
    const manager = page.locator('#connection-manager');
    const switchButton = manager.getByRole('button',{name:'切换登录',exact:true});
    const logout = manager.getByRole('button',{name:'退出登录',exact:true});
    assert((await switchButton.boundingBox()).width < (await manager.boundingBox()).width/2);
    for (const theme of ['light','dark']) {
      await page.emulateMedia({colorScheme:theme});
      await manager.screenshot({path:path.join(output,`account-controls-${theme}.png`)});
    }
    await logout.click();
    await page.getByRole('dialog').getByRole('button',{name:'取消',exact:true}).click();
    assert(!calls.includes('/runtime/account/logout'));
    await logout.click();
    await page.getByRole('dialog').getByRole('button',{name:'退出登录',exact:true}).click();
    await page.getByText('当前会话退出失败，请重试',{exact:true}).waitFor();
    await logout.waitFor();
    assert(await username.isVisible());
    const [login] = await Promise.all([
      page.waitForRequest(req=>req.url().endsWith('/runtime/account/login')),
      switchButton.click(),
    ]);
    assert.equal(login.method(),'POST');
    assert.equal(login.postDataJSON().register,false);
    assert.equal(login.postDataJSON().switchAccount,true);
    await page.locator('#connection-manager[hidden]').waitFor({state:'attached'});
    assert.deepEqual(calls.filter(url=>url.startsWith('/runtime/account/')||url==='/runtime/connection'),['/runtime/account/logout','/runtime/account/login']);
    const other=page.locator('[data-agent-section="other"]');
    assert.equal(await other.getAttribute('open'),null);
    assert.equal(installCount,0);
    await other.locator(':scope > summary').click();
    await page.locator('.tapnow-companion').waitFor();
    assert((await page.locator('.tapnow-agent').innerText()).includes('资产备份'));
    assert.equal(await page.locator('.tapnow-backup').getAttribute('open'),null);
    assert.equal(await page.locator('.tapnow-companion #tapnow-model').count(),0);
    assert.equal(await page.locator('.tapnow-install-guide').count(),0);
    assert.match(await page.locator('.tapnow-companion').innerText(),/可能产生费用/);
    assert.equal(await page.locator('[data-tapnow-consent]').count(),0,'the enable command is the consent action');
    await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async text=>{window.fixtureCopied=text;}}}));
    await page.locator('[data-tapnow="configure"][data-edition="companion"]').click();
    await page.getByRole('heading',{name:'打开 Chrome 扩展页',exact:true}).waitFor();
    assert.equal(await page.evaluate(()=>window.fixtureCopied),'chrome://extensions/','configure automatically copies the first-step address');
    await screenshotStep('step1-chrome');
    assert.equal(await page.locator('[data-tapnow-address]').inputValue(),'chrome://extensions/');
    assert.equal(await page.getByRole('button',{name:'打开 Chrome 扩展页',exact:true}).count(),0);
    const beforeViewing = calls.length;
    const step1 = page.locator('#tapnow-companion-chrome');
    const step2 = page.locator('#tapnow-companion-load');
    const step3 = page.locator('#tapnow-companion-connect');
    await step3.click();
    await page.getByRole('heading',{name:'连接 TapNow 插件',exact:true}).waitFor();
    assert.equal(await step3.getAttribute('aria-current'),'step');
    await page.keyboard.press('Shift+Tab');
    await page.keyboard.press('Shift+Tab');
    assert.equal(await step1.evaluate(el=>el === document.activeElement),true);
    await page.keyboard.press('Enter');
    await page.getByRole('heading',{name:'打开 Chrome 扩展页',exact:true}).waitFor();
    await page.keyboard.press('Tab');
    assert.equal(await step2.evaluate(el=>el === document.activeElement),true);
    await page.keyboard.press('Space');
    await page.getByRole('heading',{name:'在扩展页加载插件',exact:true}).waitFor();
    assert.equal(await step2.getAttribute('aria-current'),'step');
    await step1.click();
    assert.deepEqual(calls.slice(beforeViewing).filter(url=>url.startsWith('/runtime/tapnow/')),[]);
    assert.equal(await page.evaluate(()=>window.fixtureCopied),'chrome://extensions/');
    await Promise.all([
      page.waitForResponse(response=>response.url().endsWith('/runtime/tapnow/browser')),
      page.locator('[data-tapnow="browser"][data-edition="companion"]').click(),
    ]);
    assert(calls.includes('/runtime/tapnow/browser'));
    assert.equal(await page.evaluate(()=>window.fixtureCopied),'chrome://extensions/');
    await page.evaluate(()=>{
      Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async()=>{throw Error('denied');}}});
      document.execCommand=()=>false;
    });
    await page.locator('[data-tapnow="copy-address"]').click();
    await page.waitForFunction(()=>document.querySelector('#toast').textContent==='请选中上方内容复制');
    assert.equal(await page.locator('[data-tapnow-address]').inputValue(),'chrome://extensions/');
    await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async text=>{window.fixtureCopied=text;}}}));
    await page.locator('[data-tapnow="step-load"][data-edition="companion"]').click();
    await page.getByRole('heading',{name:'在扩展页加载插件',exact:true}).waitFor();
    assert.equal(await page.evaluate(()=>window.fixtureCopied),'/isolated/ACURuntime/用户 插件目录/companion','next step copies directory without a separate copy command');
    await screenshotStep('step2-load');
    await page.locator('[data-tapnow="open"][data-edition="companion"]').click();
    assert(calls.includes('/runtime/tapnow/open'));
    await page.getByText('文件已准备 · 0.1.32', { exact:true }).waitFor();
    latest = '0.1.34';
    await page.locator('[data-tapnow="check"]').click();
    await page.getByText('文件已准备 · 0.1.32；可更新至 0.1.34', { exact:true }).waitFor();
    assert.equal(await page.locator('.tapnow-install-guide').count(),0,'a stale setup must not advance to Chrome loading');
    await screenshotStep('update-available');
    await page.getByRole('button',{name:'更新并配置',exact:true}).click();
    await page.getByRole('heading',{name:'打开 Chrome 扩展页',exact:true}).waitFor();
    await page.getByText('文件已准备 · 0.1.34', { exact:true }).waitFor();
    assert.equal(installCount,2,'an unfinished setup may be replaced with the new package');
    await page.locator('[data-tapnow="cancel"][data-edition="companion"]').click();
    await page.locator('.tapnow-state').filter({hasText:'待连接'}).waitFor();
    await page.locator('.tapnow-companion').getByRole('button',{name:'一键配置',exact:true}).click();
    await page.getByRole('heading',{name:'连接 TapNow 插件',exact:true}).waitFor();
    await page.getByRole('button',{name:'重新加载插件',exact:true}).click();
    await page.locator('[data-tapnow="step-connect"][data-edition="companion"]').click();
    await page.getByRole('heading',{name:'连接 TapNow 插件',exact:true}).waitFor();
    const guideText=await page.locator('.tapnow-agent').innerText();
    for(const removed of ['ERR_BLOCKED_BY_CLIENT','组织策略','不要在地址栏访问插件','已加载后:'])assert(!guideText.includes(removed),removed);
    assert.equal(installCount,3);
    assert.equal(await other.evaluate(e=>e.open),true,'rerender preserves expansion');
    for(const width of [320,390,768,1440]) for(const theme of ['light','dark']) {
      await page.setViewportSize({width,height:1000});
      await page.emulateMedia({colorScheme:theme});
      assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,`${width} ${theme} overflow`);
      const controls=await page.locator('.tapnow-agent button,.tapnow-agent select').evaluateAll(elements=>elements.map(e=>({w:e.getBoundingClientRect().width,sw:e.scrollWidth,cw:e.clientWidth})));
      assert(controls.every(e=>e.sw<=e.cw+2),`${width} clipped control`);
      await page.screenshot({path:path.join(output,`runtime-${width}-${theme}.png`),fullPage:true});
    }
    confirmed=true;
    await page.locator('.tapnow-state').filter({hasText:'已连接'}).waitFor();
    assert.equal(await page.locator('.tapnow-install-guide').count(),0);
    await Promise.all([page.waitForResponse(r=>r.url().endsWith('/runtime/tapnow/canvas')),page.locator('[data-tapnow="canvas"]').click()]);
    await page.locator('[data-tapnow="check"]').click();
    await page.waitForFunction(()=>!document.querySelector('[data-tapnow="check"]').disabled);
    assert.equal(checks,2);
    assert.equal(await page.locator('.tapnow-companion [data-tapnow="configure"]').count(),0);
    assert.equal(installCount,3,'configured plugin must not require another setup');
    assert.doesNotMatch(await page.locator('.tapnow-companion').innerText(),/副驾驶模型|gpt-6|应用设置/);
    assert.equal(legacyModel,'gpt-6.1-sol');
    latest='0.1.35';
    await page.locator('[data-tapnow="check"]').click();
    await page.getByRole('button',{name:'更新插件',exact:true}).click();
    await page.getByRole('heading',{name:'2. 重新加载插件',exact:true}).waitFor();
    assert.equal(installCount,4,'a newer package still supports updating');
    await screenshotStep('reload');
    const start = calls.length;
    await page.evaluate(()=>window.fixtureCopied='');
    const clickAndWait = (name,action) => Promise.all([
      page.waitForResponse(response=>response.url().endsWith(`/runtime/tapnow/${action}`)),
      page.getByRole('button',{name,exact:true}).click(),
    ]);
    await clickAndWait('复制地址并打开 Chrome','browser');
    assert.equal(await page.evaluate(()=>window.fixtureCopied),'chrome://extensions/');
    await clickAndWait('已重新加载，打开 TapNow','canvas');
    assert.deepEqual(calls.slice(start).filter(url=>url.startsWith('/runtime/tapnow/')),['/runtime/tapnow/browser','/runtime/tapnow/canvas']);
    assert.equal(await page.locator('.tapnow-companion [data-tapnow="configure"]').count(),0);
    confirmed=true;
    await page.getByText('设置完成',{exact:true}).waitFor();
    assert.equal(await page.locator('.tapnow-install-guide').count(),0);
    await username.click();
    logoutFails = false;
    await logout.click();
    await page.getByRole('dialog').getByRole('button',{name:'退出登录',exact:true}).click();
    const signIn = page.locator('#home-connection').getByRole('button',{name:'登录 ACU',exact:true});
    await signIn.waitFor();
    assert.equal(await username.count(),0);
    assert(await page.locator('#quick-key option[value="local:acu"]').count());
    assert.equal(await page.locator('#quick-key option[value="account:7"]').count(),0);
    const [relogin] = await Promise.all([page.waitForRequest(req=>req.url().endsWith('/runtime/account/login')), signIn.click()]);
    assert.equal(relogin.postDataJSON().switchAccount,false);
    await page.getByRole('button',{name:'new-demo-user',exact:true}).waitFor();
    assert.deepEqual(errors,[]);
    console.log('PASS: collapsed opt-in, single-click authorization without extra checkbox, receipt state; 8 viewport/theme screenshots');
  } finally {await browser.close();}

  const extension=process.env.TAPNOW_TEST_EXTENSION;
  if(!extension) return;
  const profile=fs.mkdtempSync(path.join(os.tmpdir(),'acu-tapnow-browser-'));
  const context=await chromium.launchPersistentContext(profile,{channel:'chromium',headless:true,args:[`--disable-extensions-except=${extension}`,`--load-extension=${extension}`,'--no-sandbox']});
  try {
    const worker=context.serviceWorkers()[0]||await context.waitForEvent('serviceworker');
    const id=new URL(worker.url()).host;
    await worker.evaluate(async()=>chrome.storage.sync.set({requiredTerms:['preserve-team-rule'],llmModel:'original-model'}));
    const page=await context.newPage();
    let network=0;
    page.on('request',r=>{if(/^https?:/.test(r.url()))network++;});
    await page.goto(`chrome-extension://${id}/popup.html`);
    await page.locator('#runtime-config').waitFor({state:'attached'});
    await page.locator('details summary').click();
    const config={kind:'acu-tapnow-companion',schema:1,apiKey:'sk-browser-isolated-key',settings:{llmBaseUrl:'https://api.acucompute.com/v1',llmProtocol:'responses',llmModel:'acu-auto'}};
    await page.locator('#runtime-config').setInputFiles({name:'config.json',mimeType:'application/json',buffer:Buffer.from(JSON.stringify(config))});
    await page.locator('#runtime-import:not([disabled])').waitFor();
    let stored=await worker.evaluate(async()=>({local:await chrome.storage.local.get(null),sync:await chrome.storage.sync.get(null)}));
    assert.notEqual(stored.local.apiKey,config.apiKey,'preview must not write');
    await page.locator('#runtime-import').click();
    await page.getByText('已导入配置；尚未发送检测请求。请删除配置文件。').waitFor();
    stored=await worker.evaluate(async()=>({local:await chrome.storage.local.get(null),sync:await chrome.storage.sync.get(null)}));
    assert.equal(stored.local.apiKey,config.apiKey);
    assert.equal(stored.sync.apiKey,undefined);
    assert.deepEqual(stored.sync.requiredTerms,['preserve-team-rule']);
    assert.equal(stored.sync.llmModel,'acu-auto');
    await page.locator('#runtime-config').setInputFiles({name:'bad.json',mimeType:'application/json',buffer:Buffer.from(JSON.stringify({...config,settings:{...config.settings,llmBaseUrl:'https://evil.invalid/v1'}}))});
    await page.getByText('接入配置版本、ACU 地址、Key 或模型无效').waitFor();
    assert(await page.locator('#runtime-import').isDisabled());
    assert.equal(network,0);
    await page.screenshot({path:path.join(output,'companion-import.png'),fullPage:true});
    console.log('PASS: actual unpacked MV3 popup, preview before write, local-only key, rules preserved, hostile URL rejected, zero HTTP requests');
  } finally {await context.close();fs.rmSync(profile,{recursive:true,force:true});}
}
main().catch(error=>{console.error(error);process.exitCode=1;});

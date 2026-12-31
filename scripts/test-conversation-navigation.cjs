const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.PLAYWRIGHT_MODULE);
const web = path.resolve(__dirname, '../web');
(async () => {
  const browser = await chromium.launch({ headless: true, executablePath: process.env.CHROME_BIN || undefined });
  try {
    for (const width of [390, 1440]) {
      const page = await browser.newPage({ viewport: { width, height: 900 } });
      const actions = [], calls = [], errors = [];
      page.on('pageerror', error => errors.push(error.message));
      let connected = false, threads = [];
      await page.route('http://conversation.test/**', async route => {
        const request = route.request(), url = new URL(request.url());
        if (url.pathname === '/runtime/status') return route.fulfill({ json: { desktop: true, ready: true, agents: [], account: { keyRequired: !connected }, connection: { known: true, configured: true, provider: 'acu-runtime', choices: [{ id:'acu-runtime', models:['gpt-6.2-sol','acu-auto'] }] } } });
        if (url.pathname.startsWith('/runtime/pi/')) throw Error('Unexpected separate PI client');
        if (url.pathname === '/runtime/office') {
          assert.equal(request.headers()['x-acu-token'], 'fixture');
          const {action,text,engine,files,model} = request.postDataJSON();
          if(action==='list')return route.fulfill({json:{threads}});
          if(action==='send'){
            assert.equal(files[0].data,'QUNV');
            assert.equal(engine,'codex');
            threads=[{title:text,engine,model,id:'fixture'}];
            calls.push(action);
            return route.fulfill({json:{thread:threads[0]}});
          }
          return route.fulfill({json:{status:'idle',messages:[{role:'user',text:threads[0].title},{role:'assistant',text:'ACU_LOCAL_TEST_OK'}]}});
        }
        if (url.pathname === '/runtime/desktop/action') { actions.push(request.postDataJSON()); return route.fulfill({ json: { ok: true } }); }
        if (url.pathname.startsWith('/runtime/')) return route.fulfill({ json: {} });
        const file = path.join(web, url.pathname === '/' ? 'index.html' : url.pathname.replace('/ui/', ''));
        if (!fs.existsSync(file)) return route.fulfill({ status: 404 });
        return route.fulfill({ contentType: file.endsWith('.js') ? 'text/javascript' : file.endsWith('.css') ? 'text/css' : 'text/html', body: fs.readFileSync(file, 'utf8').replace('__ACU_TOKEN__', 'fixture') });
      });
      await page.goto('http://conversation.test/');
      const nav = page.getByRole('navigation', { name: '主导航' });
      const parent = nav.getByRole('button', { name: 'ACU对话', exact: true });
      const button = name => page.getByRole('button', { name, exact:true });
      assert.deepEqual(await nav.locator('[data-page]').evaluateAll(items=>items.slice(0,2).map(item=>item.textContent)),['工作台','ACU对话']);
      await parent.click();
      await button('前往工作台连接 ACU').click();
      connected = true;
      await parent.click();
      await page.getByText('今天想处理什么？').waitFor({timeout:10000});
      await page.screenshot({path:`/tmp/acu-office-${width}.png`});
      await page.getByLabel('助手',{exact:true}).selectOption('codex');
      await page.locator('input[type=file]').setInputFiles({name:'会议纪要.txt',mimeType:'text/plain',buffer:Buffer.from('ACU')});
      await page.locator('textarea').fill('整理这份会议纪要，列出待办事项');
      await page.screenshot({path:`/tmp/acu-draft-${width}.png`});
      await page.locator('textarea').press('Enter');
      await page.getByText('ACU_LOCAL_TEST_OK').waitFor();
      assert.deepEqual(calls,['send']);
      await page.locator('.oc-new').click();
      await page.locator('.oc-history').selectOption('fixture');
      await page.getByText('ACU_LOCAL_TEST_OK').waitFor();
      assert.equal(page.context().pages().length,1);
      assert.equal(await nav.getByRole('button', { name: '图片生成', exact: true }).count(), 0);
      const children = page.getByRole('navigation', { name: 'ACU对话子栏目' });
      for (const name of ['图片生成','视频生成']) {
        await Promise.all([page.waitForResponse(response => response.url().endsWith('/runtime/desktop/action')), children.getByRole('button', {name}).click()]);
      }
      assert.deepEqual(actions.map(action => action.page), ['image-playground','video-playground']);
      assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
      await page.screenshot({path:`/tmp/acu-conversation-navigation-${width}.png`,fullPage:true});
      assert.deepEqual(errors,[]);
      await page.close();
    }
    console.log('PASS: embedded office chat, login, attachment, engine selection, history and media shortcuts');
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });

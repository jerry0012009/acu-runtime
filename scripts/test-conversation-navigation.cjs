const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.PLAYWRIGHT_MODULE);
const web = path.resolve(__dirname, '../web');
(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const width of [390, 1440]) {
      const page = await browser.newPage({ viewport: { width, height: 1000 } });
      const actions = [], prompts = [], errors = [];
      page.on('pageerror', error => errors.push(error.message));
      let prepared = false;
      await page.route('http://conversation.test/**', async route => {
        const request = route.request(), url = new URL(request.url());
        if (url.pathname === '/runtime/status') return route.fulfill({ json: { desktop: true, ready: true, agents: [], account: {}, connection: { known: true, configured: true, provider: 'acu-runtime', choices: [{ id:'acu-runtime', models:['gpt-6.2-sol','acu-auto'] }] } } });
        if (url.pathname.startsWith('/runtime/pi/')) {
          assert.equal(request.method(), 'POST');
          assert.equal(request.headers()['x-acu-token'], 'fixture');
          if (url.pathname === '/runtime/pi/prepare' && !prepared) {
            prepared = true;
            return route.fulfill({json:{phase:'downloading',downloaded:4,total:10}});
          }
          if (url.pathname === '/runtime/pi/prompt') {
            const input = request.postDataJSON();
            prompts.push(input);
            const frames = [
              {method:'agent.event',params:{event:{type:'message_end',message:{id:'u',role:'user',content:input.content}}}},
              {method:'agent.event',params:{event:{type:'message_update',stream:'delta',deltaText:'你好 <img src=x>',message:{id:'a',role:'assistant'}}}},
              {method:'turn.end',params:{reason:'completed'}},
            ];
            return route.fulfill({contentType:'application/x-ndjson',body:frames.map(f=>JSON.stringify(f)+'\n').join('')});
          }
          return route.fulfill({json:{phase:'ready',folder:'/local/workspace'}});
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
      assert.deepEqual(await nav.locator('[data-page]').evaluateAll(items=>items.slice(0,2).map(item=>item.textContent)),['工作台','ACU对话']);
      await parent.click();
      const message = page.getByRole('textbox',{name:'消息'});
      await message.fill('你好 Pi');
      await page.getByText('正在下载本地对话组件 40%').waitFor();
      assert.equal(await page.getByRole('combobox',{name:'对话模型'}).inputValue(),'acu-auto');
      await page.getByRole('button',{name:'发送',exact:true}).click();
      await page.getByText('你好 <img src=x>',{exact:true}).waitFor();
      assert.equal(await page.locator('.pi-log img').count(),0);
      assert.equal(prompts[0].model,'acu-auto');
      assert.equal(prompts[0].provider,'acu-runtime');
      assert.equal(prompts[0].content,'你好 Pi');
      await message.fill('未发送的草稿');
      await nav.getByRole('button',{name:'工作台',exact:true}).click();
      await parent.click();
      assert.equal(await message.inputValue(),'未发送的草稿');
      assert.equal(page.context().pages().length,1);
      assert.deepEqual(actions,[]);
      assert.equal(await nav.getByRole('button', { name: '图片生成', exact: true }).count(), 0);
      assert.equal(await nav.getByRole('button', { name: '操练场', exact: true }).count(), 0);
      assert.equal(await nav.locator('.conversation-nav-toggle').count(),0);
      const children = page.getByRole('navigation', { name: 'ACU对话子栏目' });
      await Promise.all([page.waitForResponse(response => response.url().endsWith('/runtime/desktop/action')), children.getByRole('button', { name: '图片生成', exact: true }).click()]);
      await Promise.all([page.waitForResponse(response => response.url().endsWith('/runtime/desktop/action')), children.getByRole('button', { name: '视频生成', exact: true }).click()]);
      assert.deepEqual(actions.map(action => action.page), ['image-playground', 'video-playground']);
      assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
      await page.screenshot({ path: `/tmp/acu-conversation-navigation-${width}.png`, fullPage: true });
      await page.getByRole('button',{name:'新对话',exact:true}).click();
      assert.equal(await page.locator('.pi-message').count(),0);
      assert.equal(await message.inputValue(),'');
      await page.screenshot({ path: `/tmp/acu-conversation-empty-${width}.png`, fullPage: true });
      // Playwright route.fulfill buffers bodies. Keep this turn open in the
      // renderer until the user responds to the real permission controls.
      await page.evaluate(() => {
        const fetch = window.fetch;
        window.fetch = (url, options) => {
          if (url !== '/runtime/pi/prompt') return fetch(url, options);
          const stream = new ReadableStream({start(controller) {
            const emit = frame => controller.enqueue(new TextEncoder().encode(JSON.stringify(frame)+'\n'));
            emit({method:'agent.event',params:{event:{type:'tool_permission_request',request:{requestId:'write-1',toolName:'Write',argsPreview:{path:'report.txt'},reason:'确认写入'}}}});
            window.finishTurn = () => { emit({method:'turn.end',params:{reason:'aborted'}}); controller.close(); };
          }});
          return Promise.resolve(new Response(stream));
        };
      });
      await message.fill('创建报告');
      await message.press('Enter');
      await page.getByText('report.txt',{exact:false}).waitFor();
      const approval = page.waitForRequest(r => r.url().endsWith('/runtime/pi/permission'));
      await page.getByRole('button',{name:'仅允许这一次'}).click();
      const decision = (await approval).postDataJSON();
      assert.equal(decision.requestId,'write-1');
      assert.equal(decision.decision,'allow-once');
      const abort = page.waitForRequest(r => r.url().endsWith('/runtime/pi/abort'));
      await page.getByRole('button',{name:'停止回复'}).click();
      await abort;
      await page.evaluate(() => window.finishTurn());
      await page.getByRole('button',{name:'发送',exact:true}).waitFor();
      assert.deepEqual(errors,[]);
      assert.equal(await nav.getByRole('button', { name: '图片生成', exact: true }).count(), 0);
      await page.close();
    }
    console.log('PASS: in-window Pi chat, download progress, model, streaming, draft, new chat and explicit media shortcuts');
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });

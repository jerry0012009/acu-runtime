const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');

function fixture(models, state = {}, account) {
  const listeners = {};
  let choice = { id:'acu', models };
  const ctx = vm.createContext({ setTimeout, clearTimeout, setInterval, clearInterval });
  vm.runInContext(fs.readFileSync(path.join(__dirname,'../web/tapnow.js'),'utf8'),ctx);
  const calls=[];
  const component = ctx.createACUTapnow({app:{addEventListener:(name,fn)=>listeners[name]=fn},ui:{status:{desktop:true,account}},request:async(url,opts)=>{if(opts) calls.push(JSON.parse(opts.body));return state;},render(){},activeChoice:()=>choice,escapeHTML:String,icon:()=>'',toast(){}});
  const connect=()=>listeners.click({target:{closest:()=>({dataset:{tapnow:'connect',edition:'companion'}})}});
  return {component,connect,calls,setChoice:value=>choice=value};
}

test('bound model, available update and Chrome reload are distinct from setup', async () => {
  const e = {edition:'companion', provider:'acu', model:'gpt-6.1-sol', connection:'configured', prepared:'0.1.38', version:'0.1.38'};
  const f = fixture(['gpt-6.3-astra','gpt-6.1-sol'], {editions:[e]});
  await f.component.load();
  const ready = f.component.html();
  assert.doesNotMatch(ready, /tapnow-model|gpt-6.1-sol|副驾驶模型/);
  assert.match(ready, /设置完成/);
  assert.doesNotMatch(ready, /data-tapnow="configure"|重新连接|更新并配置/);
  e.latest = '0.1.39'; e.update = true;
  assert.match(f.component.html(), /更新插件/);
  e.prepared = e.latest; e.update = false; e.connection = 'reload';
  const reload = f.component.html();
  assert.match(reload, /请在 Chrome 重新加载/);
  assert.match(reload, /打开 Chrome 扩展页/);
  assert.match(reload, /data-tapnow="browser" data-edition="companion">复制地址并打开 Chrome/);
  assert.match(reload, /TapNow Companion.*重新加载.*圆形箭头.*开发者模式/);
  assert.match(reload, /data-tapnow="canvas" data-edition="companion">已重新加载，打开 TapNow/);
  assert.doesNotMatch(reload, /设置完成|重新连接|data-tapnow="configure"|更新插件/);
  e.update = true; e.latest = '0.1.40';
  assert.match(f.component.html(), /更新插件/);
  e.update = false;
  e.connection = 'configured';
  f.component.html();
  await f.connect();
  assert.equal(f.calls.at(-1).model,'gpt-6.1-sol');
});

test('connection selects Astra then available fallback without a picker',async()=>{
  for (const models of [['acu-auto','gpt-6.1-sol','gpt-6.3-astra'],['acu-auto','gpt-6.1-sol'],['acu-auto'],['other']]) {
    const f=fixture(models);
    assert.doesNotMatch(f.component.html(),/tapnow-model|gpt-6|副驾驶模型/);
    await f.connect();
    assert.equal(f.calls[0].model,models.at(-1));
  }
  assert.match(fixture([]).component.html(),/暂无可用模型/);
});

test('a switched account without a key cannot show waiting or configuration',()=>{
  const f=fixture(['acu-auto'],{},{loggedIn:true,selected:0,keys:[]});
  assert.match(f.component.html(),/返回账号设置/);
  assert.doesNotMatch(f.component.html(),/等待插件确认|一键配置/);
});

test('a source without an eligible endpoint leaves Companion setup unavailable',()=>{
  const f=fixture(['gemini-4-neon', 'gpt-6.3-astra']);
  f.setChoice({id:'messages-only', models:['gemini-4-neon', 'gpt-6.3-astra'], tapnowUnavailable:true});
  const html = f.component.html();
  assert(!html.includes('id="tapnow-model"'));
  assert.match(html, /data-tapnow="configure" data-edition="companion" disabled/);
  assert.match(html, /data-tapnow="configure" data-edition="backup" >/);
});

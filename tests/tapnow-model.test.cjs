const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');

function fixture(models, state = {}) {
  const listeners = {};
  let choice = { id:'acu', models };
  const ctx = vm.createContext({ setTimeout, clearTimeout });
  vm.runInContext(fs.readFileSync(path.join(__dirname,'../web/tapnow.js'),'utf8'),ctx);
  const source = fs.readFileSync(path.join(__dirname,'../web/app.js'),'utf8');
  const recommendations = vm.runInContext(source.slice(source.indexOf('const defaultACURecommendations'), source.indexOf('function defaultSetupModel')) + '\ntapnowRecommendedModels', ctx);
  const component = ctx.createACUTapnow({app:{addEventListener:(name,fn)=>listeners[name]=fn},ui:{status:{desktop:true}},request:async()=>state,render(){},activeChoice:()=>choice,recommendedModels:recommendations,escapeHTML:String,icon:()=>'',toast(){}});
  return {component,listeners,setChoice:value=>choice=value};
}

test('bound model, available update and Chrome reload are distinct from setup', async () => {
  const e = {edition:'companion', provider:'acu', model:'gpt-6.1-sol', connection:'configured', prepared:'0.1.38', version:'0.1.38'};
  const f = fixture(['gpt-6.3-astra','gpt-6.1-sol'], {editions:[e]});
  await f.component.load();
  const ready = f.component.html();
  assert.match(ready, /value="gpt-6.1-sol" selected/);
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
  f.listeners.change({target:{id:'tapnow-model',value:'gpt-6.3-astra'}});
  assert.match(f.component.html(), /应用设置/);
});

test('TapNow recommends GPT-6.1 Sol independently of the generic acu-auto recommendation',()=>{
  const f=fixture(['acu-auto','gpt-6.1-sol']);
  assert(f.component.html().includes('value="gpt-6.1-sol" selected'));
  assert(!f.component.html().includes('value="acu-auto" selected'));
  f.listeners.change({target:{id:'tapnow-model',value:'acu-auto'}});
  assert(f.component.html().includes('value="acu-auto" selected'),'explicit model remains on rerender');
  f.setChoice({id:'other-key',models:['acu-auto','gpt-6.1-sol']});
  assert(f.component.html().includes('value="gpt-6.1-sol" selected'));
});

test('Astra takes priority, with an enabled fallback and a stable explicit choice',()=>{
  const f=fixture(['acu-auto','gemini-4-neon','gpt-6.1-sol','gpt-6.3-astra']);
  assert(f.component.html().includes('value="gpt-6.3-astra" selected'));
  const recommended = f.component.html().match(/<optgroup label="推荐模型">(.*?)<\/optgroup>/)[1];
  assert.match(recommended, /value="gemini-4-neon"/);
  assert.match(recommended, /value="gpt-6.3-astra"/);
  assert(!f.component.html().includes('value="acu-auto" selected'));
  f.listeners.change({target:{id:'tapnow-model',value:'acu-auto'}});
  assert(f.component.html().includes('value="acu-auto" selected'));
  f.setChoice({id:'other',models:['gemini-4-neon','acu-auto']});
  assert(f.component.html().includes('value="acu-auto" selected'));
  f.setChoice({id:'other',models:['gemini-4-neon']});
  assert(f.component.html().includes('value="gemini-4-neon" selected'));
  f.setChoice({id:'other',models:[]});
  assert(f.component.html().includes('value="" selected disabled'));
});

test('a source without an eligible endpoint leaves Companion setup unavailable',()=>{
  const f=fixture(['gemini-4-neon', 'gpt-6.3-astra']);
  f.setChoice({id:'messages-only', models:['gemini-4-neon', 'gpt-6.3-astra'], tapnowUnavailable:true});
  const html = f.component.html();
  assert(!html.includes('id="tapnow-model"'));
  assert.match(html, /data-tapnow="configure" data-edition="companion" disabled/);
  assert.match(html, /data-tapnow="configure" data-edition="backup" >/);
});

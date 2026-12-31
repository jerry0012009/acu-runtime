// Keep the host factory name so the conversation tab can roll back independently.
globalThis.createPiChat = ({app,ui,request,navigation,icon,activeChoice,connectKernel}) => {
  let identity, timer, current = '', threads = [], draft = '', attachments = [], generation = 0;
  const key = () => JSON.stringify([ui.status?.ready,ui.status?.account?.identity,activeChoice()?.id,activeChoice()?.masked,activeChoice()?.models]);
  const visible = () => app.querySelector('.pi-chat');
  function syncAccount() {
    if (visible() && key() !== identity) render();
  }
  function render() {
    if (visible() && key() === identity) return;
    clearTimeout(timer);
    if (identity !== key()) {
      current = ''; threads = []; attachments = []; draft = ''; identity = key();
    }
    const choice = activeChoice();
    const connected = ui.status?.ready && choice?.models?.length;
    app.innerHTML = navigation() + '<main class="main-shell pi-chat">' +
      '<header class="topbar"><h1>ACU 对话</h1><nav aria-label="ACU对话子栏目">' +
      '<button data-action="workbench" data-workbench="image-playground">图片生成</button>' +
      '<button data-action="workbench" data-workbench="video-playground">视频生成</button></nav></header>' +
      (connected ?
       '<div class="oc-tools"><button class="oc-new">＋ 新对话</button><select class="oc-history" aria-label="历史对话"></select><button class="oc-output" hidden>查看文件 ↗</button></div>' +
       '<section class="oc-home"><div class="oc-welcome"><div class="oc-mark">✦</div><h2>今天想处理什么？</h2><p>把文件拖到这里，或直接告诉我你的想法。</p></div>' +
       '<div class="oc-feed" role="log" hidden></div><div class="oc-panel"><div class="oc-note" role="status"></div><div class="oc-approval"></div>' +
       '<div class="oc-box"><div class="oc-files"></div><textarea rows="2" maxlength="30000" aria-label="消息" placeholder="给 ACU 发送消息…"></textarea>' +
       '<div class="oc-row"><input type="file" multiple hidden><button class="oc-add" aria-label="添加附件" title="最多 6 个文件，共 12 MB">＋</button>' +
       '<select class="oc-engine" aria-label="助手"><option value="claude">Claude Code</option><option value="codex">Codex</option></select>' +
       '<select class="oc-model" aria-label="模型"></select><button class="oc-send" aria-label="发送">↑</button></div></div>' +
       '<div class="oc-examples"><button>整理会议纪要</button><button>分析表格</button><button>起草邮件</button></div>' +
       '<div class="oc-hint">文件保存在本机，处理内容会发送给所选模型。</div></div></section>' :
       '<section class="oc-welcome"><h2>开始对话</h2><p>连接 ACU 后，即可使用 Claude Code 和 Codex。</p>' +
       (ui.status?.ready ? '<button class="button primary" data-page="overview">前往工作台连接 ACU</button>' :
        '<button class="button primary oc-connect">连接 ACU 内核</button>')+'</section>')+'</main>';
    const root = visible(), $ = selector => root.querySelector(selector);
    if (!connected) {
      if ($('.oc-connect')) $('.oc-connect').onclick = () => connectKernel();
      return;
    }
    const box = $('textarea'), history = $('.oc-history'), feed = $('.oc-feed'), engine = $('.oc-engine'),
      model = $('.oc-model'), send = $('.oc-send'), note = $('.oc-note'), approval = $('.oc-approval');
    let busy = false, running = false, serial = ++generation, last = '';
    const valid = seq => root.isConnected && seq === generation && key() === identity;
    const api = (action,args={}) => request('/runtime/office',{method:'POST',timeout:55000,
      headers:{'Content-Type':'application/json'},body:JSON.stringify({action,id:current,provider:choice.id,...args})});
    function defaults() {
      const all = choice.models;
      model.replaceChildren(...all.map(id => new Option(id === 'acu-auto' ? '自动选择' : id,choice.id+'/'+id)));
      const match = engine.value === 'claude' ? /claude.*sonnet|claude/i : /gpt|codex/i;
      model.value = choice.id+'/'+(all.find(id=>id==='acu-auto') || all.find(id=>match.test(id)) || all[0]);
    }
    engine.onchange = defaults;
    function buttons() {
      const stop = running && !!current;
      send.disabled = busy || (!stop && !box.value.trim() && !attachments.length);
      send.textContent = stop ? '■' : '↑';
      send.setAttribute('aria-label',stop?'停止':'发送');
      engine.disabled = model.disabled = !!current || busy;
      history.disabled = $('.oc-new').disabled = box.disabled = $('.oc-add').disabled = busy;
      $('.oc-output').hidden = !current;
      $('.oc-welcome').hidden = $('.oc-examples').hidden = !!current;
      feed.hidden = !current;
      root.classList.toggle('oc-start',!current);
    }
    function menu() {
      history.replaceChildren(new Option('历史对话',''),...threads.map(t=>new Option(t.title,t.id)));
      history.value = current;
    }
    function chips() {
      $('.oc-files').replaceChildren(...attachments.map((file,i)=>{
        const b=document.createElement('button'); b.textContent=file.name+'  ×';
        b.onclick=()=>{if(!busy){attachments.splice(i,1);chips();}}; return b;
      }));
      buttons();
    }
    function add(files) {
      if (busy) return;
      const items = attachments.concat(Array.from(files));
      if (items.length>6 || items.reduce((s,f)=>s+f.size,0)>12*1024*1024) {
        note.textContent='最多 6 个附件，共 12 MB';return;
      }
      attachments=items; chips(); box.focus();
    }
    const input=$('input[type=file]');
    $('.oc-add').onclick=()=>input.click();
    input.onchange=()=>{add(input.files);input.value='';};
    root.ondragover=e=>{e.preventDefault();root.classList.add('oc-drag');};
    root.ondragleave=e=>{if(!root.contains(e.relatedTarget))root.classList.remove('oc-drag');};
    root.ondrop=e=>{e.preventDefault();root.classList.remove('oc-drag');add(e.dataTransfer.files);};
    box.onpaste=e=>{if(e.clipboardData?.files.length){e.preventDefault();add(e.clipboardData.files);}};
    box.oninput=()=>{draft=box.value;box.style.height='auto';box.style.height=Math.min(175,box.scrollHeight)+'px';buttons();};
    box.onkeydown=e=>{if(e.key==='Enter'&&!e.shiftKey&&!e.isComposing&&e.keyCode!==229){e.preventDefault();if(!running)send.click();}};
    $('.oc-examples').querySelectorAll('button').forEach((b,i)=>b.onclick=()=>{
      box.value=['请把以下会议内容整理成结论、负责人和截止日期。','分析这份表格，找出主要趋势和异常数据，并给出建议。','帮我写一封简洁、礼貌的邮件，主要内容是'][i];
      box.oninput();box.focus();
    });
    const read=file=>new Promise((resolve,reject)=>{
      const reader=new FileReader();
      reader.onload=()=>resolve({name:file.name,data:reader.result.split(',')[1]});
      reader.onerror=()=>reject(Error('附件读取失败'));reader.readAsDataURL(file);
    });
    function fail(err) {running=busy=false;note.textContent=err.message || '操作失败，请重试';buttons();}
    async function refresh(action='get',args={}) {
      const seq=serial;
      clearTimeout(timer);
      if(!valid(seq)||!current)return;
      try{
        const state=await api(action,args);
        if(!valid(seq))return;
        const signature=JSON.stringify(state.messages);
        if(signature!==last){
          last=signature;
          const bottom=feed.scrollHeight-feed.clientHeight-feed.scrollTop<100;
          feed.replaceChildren();
          if(state.older)feed.append('仅显示最近的消息');
          for(const m of state.messages){
            const row=document.createElement('article');row.className='oc-'+m.role;
            row.textContent=m.text;feed.append(row);
          }
          if(bottom)feed.scrollTop=feed.scrollHeight;
        }
        running=!!state.pending?.length || !['idle','completed','failed','error','cancelled','closed','interrupted','archived'].includes(state.status);
        note.textContent=state.warning || (state.pending?.length?'请确认操作':running?'正在处理…':'');
        approval.replaceChildren();
        for(const p of state.pending||[]){
          const detail=document.createElement('pre');detail.textContent=p.title+'\n'+p.detail;approval.append(detail);
          for(const decision of ['deny','allow']){
            const btn=document.createElement('button');btn.textContent=decision==='deny'?'拒绝':'允许这次操作';
            btn.onclick=()=>{approval.replaceChildren();refresh('permission',{decision,requestId:p.requestId});};
            approval.append(btn);
          }
        }
        busy=false;buttons();
        if(running&&!state.pending?.length)timer=setTimeout(()=>refresh(),900);
      }catch(err){if(valid(seq))fail(err);}
    }
    send.onclick=async()=>{
      if(busy)return;
      if(running){busy=true;buttons();return refresh('cancel');}
      const seq=serial;
      busy=true;buttons();note.textContent='正在发送…';
      try{
        const files=await Promise.all(attachments.map(read));
        if(!valid(seq))return;
        const {thread}=await api('send',{files,engine:engine.value,model:model.value,text:box.value});
        if(!valid(seq))return;
        current=thread.id;threads=[thread,...threads.filter(t=>t.id!==current)];
        menu();attachments=[];box.value=draft='';running=true;busy=false;box.oninput();chips();box.focus();
        await refresh();
      }catch(err){if(valid(seq))fail(err);}
    };
    function select(id){
      serial=++generation; clearTimeout(timer);
      const thread=threads.find(t=>t.id===id);
      current=thread?.id||'';menu();running=busy=false;last='';note.textContent='';
      approval.replaceChildren();feed.replaceChildren();
      if(thread)engine.value=thread.engine;
      defaults();if(thread)model.value=thread.model;
      box.value=draft;chips();if(current)refresh();else box.focus();
    }
    history.onchange=()=>{if(history.value){attachments=[];draft='';select(history.value);}else menu();};
    $('.oc-new').onclick=()=>{attachments=[];draft='';select('');};
    $('.oc-output').onclick=()=>api('folder').catch(e=>{note.textContent=e.message;});
    defaults();menu();box.value=draft;chips();
    const initial=serial;
    api('list').then(r=>{if(valid(initial)&&!busy){threads=r.threads;select(current);}}).catch(e=>{if(valid(initial))fail(e);});
  }
  return {render,syncAccount};
};

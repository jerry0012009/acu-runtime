globalThis.createPiChat = ({ app, ui, request, token, navigation, icon, activeChoice, setupModels, defaultSetupModel }) => {
  const post = (name, body = {}) => request('/runtime/pi/' + name, {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body),
  });
  let pane, identity, conversation, ready = false, preparing = false, busy = false;
  const $ = selector => pane.querySelector(selector);
  const rows = new Map();
  const pending = new Map();

  function reset() {
    conversation = crypto.getRandomValues(new Uint32Array(4)).join('-');
    rows.clear(); pending.clear();
    $('.pi-log').replaceChildren();
    $('.pi-welcome').hidden = false;
    $('.pi-requests').replaceChildren();
    $('.pi-error').textContent = '';
    $('textarea').value = '';
    $('textarea').focus();
  }

  function controls() {
    const connected = !!activeChoice() && ui.status.ready && $('select').value;
    $('.pi-connect').hidden = !!connected;
    $('.pi-new').disabled = $('.pi-folder').disabled = !ready || busy;
    $('select').disabled = busy || !connected;
    const send = $('.pi-send');
    send.disabled = !busy && (!ready || !connected || !$('textarea').value.trim());
    const label = busy ? '停止回复' : '发送';
    if (send.title !== label) {
      send.setAttribute('aria-label', label);
      send.title = label;
      send.innerHTML = icon(busy ? 'stop' : 'arrow');
    }
  }

  function syncAccount() {
    if (!pane) return;
    const choice = activeChoice();
    const next = JSON.stringify([choice?.id, choice?.masked, ui.status.account?.identity, ui.status.account?.selected]);
    const models = setupModels(choice);
    const select = $('select');
    if (next !== identity) {
      if (busy) post('abort').catch(() => {});
      identity = next;
      reset();
      select.replaceChildren();
    }
    if (JSON.stringify([...select.options].map(o => o.value)) !== JSON.stringify(models)) {
      const current = select.value;
      select.replaceChildren(...models.map(model => new Option(model, model)));
      select.value = models.includes(current) ? current : defaultSetupModel(models);
    }
    controls();
  }

  function showFolder(path) {
    $('.pi-folder').title = path;
    $('.pi-folder span').textContent = path.split(/[\\/]/).pop() || path;
  }

  async function prepare() {
    if (preparing) return;
    preparing = true;
    const state = $('.pi-state');
    $('.pi-retry').hidden = true;
    try {
      if (!ui.status.desktop) throw new Error('请在 ACU Runtime 桌面应用中使用本地对话');
      let info = await post('prepare');
      while (info.phase !== 'ready') {
        if (info.phase === 'error') throw new Error(info.message);
        const pct = info.total > 0 ? ` ${Math.round(100 * info.downloaded / info.total)}%` : '';
        state.textContent = info.phase === 'downloading' ? `正在下载本地对话组件${pct}` : '正在准备本地对话…';
        await new Promise(resolve => setTimeout(resolve, 500));
        info = await post('status');
      }
      showFolder(info.folder);
      ready = true;
      state.textContent = '';
    } catch (error) {
      ready = false;
      state.textContent = error.message;
      $('.pi-retry').hidden = !ui.status.desktop;
    } finally { preparing = false; controls(); }
  }

  function display(event) {
    const log = $('.pi-log');
    if (event.type === 'error') { $('.pi-error').textContent = '本次回复未完成，请检查连接和模型后重试。'; return; }
    if (event.type === 'tool_permission_request' || event.type === 'asktool_request') {
      pending.set(event.request.requestId, event.request);
      showRequest();
      return;
    }
    const m = event.message;
    if (!m || !['assistant', 'user'].includes(m.role) || m.parentToolCallId) return;
    const follow = log.scrollHeight - log.clientHeight - log.scrollTop < 64 || m.role === 'user';
    let row = rows.get(m.id);
    if (!row) {
      row = document.createElement('div');
      row.className = 'pi-message pi-' + m.role;
      rows.set(m.id, row);
      log.append(row);
      $('.pi-welcome').hidden = true;
    }
    if (event.stream === 'delta') {
      if (event.resetText) row.textContent = '';
      if (event.deltaText) row.append(event.deltaText);
    } else row.textContent = m.content;
    if (follow) log.scrollTop = log.scrollHeight;
  }

  function showRequest() {
    const box = $('.pi-requests');
    if (box.childElementCount || !pending.size) return;
    const req = pending.values().next().value;
    const ask = !!req.questions;
    const form = document.createElement('form');
    if (ask) {
      for (const q of req.questions) {
        const label = document.createElement('label');
        label.textContent = q.question;
        const input = document.createElement('input');
        input.placeholder = q.options.map(o => typeof o === 'string' ? o : o.label).join(' / ');
        label.append(input); form.append(label);
      }
    } else {
      const pre = document.createElement('pre');
      pre.textContent = `${req.toolName} · ${req.reason}\n${typeof req.argsPreview === 'string' ? req.argsPreview : JSON.stringify(req.argsPreview, null, 2)}`;
      form.append(pre);
    }
    form.insertAdjacentHTML('beforeend', `<button class="button secondary" value="deny">${ask ? '跳过' : '拒绝'}</button> <button class="button primary" value="allow-once">${ask ? '回答' : '仅允许这一次'}</button>`);
    form.onsubmit = async e => {
      e.preventDefault();
      const decision = e.submitter?.value || 'deny';
      const answers = [...form.querySelectorAll('input')].map(i => decision !== 'deny' && i.value.trim() ? [i.value.trim()] : null);
      try {
        await post(ask ? 'answer' : 'permission', { requestId: req.requestId, decision, answers });
        pending.delete(req.requestId); form.remove(); showRequest();
      } catch (error) { $('.pi-error').textContent = error.message; }
    };
    box.append(form);
  }

  async function send() {
    if (busy) {
      try { await post('abort'); } catch (error) { $('.pi-error').textContent = error.message; }
      return;
    }
    const content = $('textarea').value.trim(), id = conversation;
    if (!content || $('.pi-send').disabled) return;
    busy = true;
    $('textarea').value = '';
    $('.pi-error').textContent = '';
    $('.pi-state').textContent = '正在回复…';
    controls();
    let sent = false, ended = false;
    try {
      const response = await fetch('/runtime/pi/prompt', { method: 'POST',
        headers: { 'X-ACU-Token': token, 'Content-Type': 'application/json' },
        body: JSON.stringify({ provider: activeChoice().id, model: $('select').value, content, conversation: id }),
      });
      if (!response.ok) throw new Error((await response.json()).error);
      const reader = response.body.getReader(), decoder = new TextDecoder();
      let text = '';
      while (true) {
        const chunk = await reader.read();
        if (chunk.done) break;
        text += decoder.decode(chunk.value, { stream: true });
        const lines = text.split('\n');
        text = lines.pop();
        for (const line of lines) {
          if (id !== conversation) continue;
          const frame = JSON.parse(line);
          if (frame.error) throw new Error('本地对话请求未完成，请重试。');
          if (frame.method === 'turn.end') {
            ended = true;
            if (frame.params.reason === 'error') $('.pi-error').textContent = '本次回复未完成，请检查连接和模型后重试。';
          }
          if (frame.method === 'agent.event') { sent = true; display(frame.params.event); }
        }
      }
      if (!ended) throw new Error('对话服务已断开，请重试。');
    } catch (error) {
      if (id === conversation) {
        if (!sent && !$('textarea').value) $('textarea').value = content;
        $('.pi-error').textContent = error.message;
        $('.pi-retry').hidden = false;
      }
    } finally {
      busy = false;
      pending.clear(); $('.pi-requests').replaceChildren();
      $('.pi-state').textContent = '';
      controls();
    }
  }

  function render() {
    if (!pane) {
      pane = document.createElement('main');
      pane.className = 'main-shell pi-chat';
      pane.innerHTML = `<header class="topbar"><h1>ACU对话</h1><nav aria-label="ACU对话子栏目">
        <button data-action="workbench" data-workbench="image-playground">图片生成</button>
        <button data-action="workbench" data-workbench="video-playground">视频生成</button>
        <button class="icon-button pi-new" title="新对话" aria-label="新对话">${icon('newChat')}</button></nav></header>
        <div class="pi-welcome">${icon('chat')}<h2>今天想做点什么？</h2></div>
        <div class="pi-log" role="log" aria-label="对话记录"></div>
        <div class="pi-bottom"><div class="pi-requests"></div>
        <div class="pi-info"><span class="pi-state" role="status">正在准备本地对话…</span>
        <span class="pi-error" role="alert"></span> <button class="text-button pi-retry" hidden>重试</button>
        <button class="text-button pi-connect" data-page="overview" hidden>前往工作台连接 ACU</button></div>
        <div class="pi-composer"><textarea rows="3" maxlength="60000" aria-label="消息" placeholder="给 ACU 发送消息…"></textarea>
        <div class="pi-tools"><button class="pi-folder" aria-label="选择工作目录">${icon('folder')}<span>工作目录</span></button>
        <select aria-label="对话模型"></select><button class="button primary pi-send" disabled></button></div></div></div>`;
      $('.pi-new').onclick = () => { reset(); controls(); };
      $('.pi-folder').onclick = async () => {
        try {
          const { folder } = await post('folder');
          if (folder) { showFolder(folder); reset(); controls(); }
        } catch (error) { $('.pi-error').textContent = error.message; }
      };
      $('.pi-retry').onclick = prepare;
      $('.pi-send').onclick = send;
      $('textarea').oninput = controls;
      $('textarea').onkeydown = event => {
        if (event.key === 'Enter' && !event.shiftKey && !event.isComposing && !busy) { event.preventDefault(); send(); }
      };
    }
    if (!pane.isConnected) {
      app.innerHTML = navigation();
      app.append(pane);
      $('textarea').focus();
      if (!busy) prepare();
    }
    syncAccount();
  }
  return { render, syncAccount };
};

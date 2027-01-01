globalThis.createPiChat = ({app, request, navigation, ui, activeChoice}) => {
  let session, timer;
  const slot = () => app.querySelector('.paseo-frame');
  const position = () => {
    const iframe = session?.iframe;
    if (!iframe) return;
    const bounds = slot()?.getBoundingClientRect();
    iframe.inert = !bounds;
    iframe.contentWindow?.postMessage({type:'acu:chat-visibility', visible:!!bounds}, new URL(iframe.src).origin);
    if (bounds) Object.assign(iframe.style, {
      left: `${bounds.left}px`, top: `${bounds.top}px`, width: `${bounds.width}px`, height: `${bounds.height}px`,
    });
  };
  const observer = new ResizeObserver(position);
  const reset = () => {
    clearTimeout(timer);
    timer = null;
    observer.disconnect();
    session?.controller?.abort();
    if (session?.iframe) {
      request('/runtime/office', {method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify({action:'release', id:new URL(session.iframe.src).origin})}).catch(() => {});
    }
    session?.iframe?.remove();
    session = null;
  };
  const showError = error => {
    const failure = document.createElement('div');
    failure.className = 'paseo-error';
    const detail = document.createElement('p');
    detail.setAttribute('role', 'alert');
    detail.textContent = error.message || 'ACU 对话启动失败';
    const retry = document.createElement('button');
    retry.className = 'button primary';
    retry.type = 'button';
    retry.textContent = '重试';
    retry.addEventListener('click', () => { reset(); render(); });
    failure.append(detail, retry);
    slot()?.replaceChildren(failure);
  };
  const start = async current => {
    current.started = true;
    current.error = null;
    current.controller = new AbortController();
    let timeout;
    try {
      let result;
      while (current === session) {
        timeout = setTimeout(() => current.controller.abort(), 80000);
        result = await request('/runtime/office', {method:'POST', signal:current.controller.signal, headers:{'Content-Type':'application/json'}, body:JSON.stringify({action:'url', provider:current.provider})});
        clearTimeout(timeout);
        if (current !== session) return;
        if (!result.preparing) break;
        const loading = slot()?.querySelector('.paseo-loading');
        const progress = result.total > 0 ? ` ${Math.floor(result.downloaded * 100 / result.total)}%` : '';
        if (loading) loading.textContent = `正在准备 ACU 对话组件…${progress}`;
        await new Promise(resolve => setTimeout(resolve, 1000));
      }
      if (current !== session) return;
      if (!result.url) throw new Error('ACU 对话本地服务未返回地址');
      const iframe = current.iframe = document.createElement('iframe');
      iframe.className = 'paseo-ui';
      iframe.name = 'acu-chat';
      iframe.title = 'ACU 对话';
      iframe.src = result.url + '/' + (result.frameToken ? '#acu=' + result.frameToken : '');
      iframe.setAttribute('allow', 'clipboard-read; clipboard-write; microphone');
      iframe.addEventListener('load', () => {
        if (session !== current) return;
        current.loaded = true;
        position();
        slot()?.replaceChildren();
        iframe.classList.add('loaded');
      });
      position();
      app.after(iframe);
    } catch (error) {
      if (current !== session) return;
      current.error = error;
      if (slot()) showError(error);
    } finally { clearTimeout(timeout); }
  };
  const syncAccount = () => {
    const status = ui.status;
    const account = status?.account || {};
    const choice = activeChoice();
    const ready = status?.ready && status.connection?.known && choice?.models?.length && !account.pending && !account.restoring;
    const key = ready ? JSON.stringify([account.identity, account.selected, choice.id, choice.masked, choice.models, status.officeRevision]) : '';
    if (session?.key !== key) {
      reset();
      session = {key, provider:choice?.id};
    }
    if (ui.page === 'conversation') { render(); return; }
    if (timer || session.started || !ready || !status.desktop || !['windows', 'darwin'].includes(status.platform)) return;
    const current = session;
    const warm = () => {
      timer = null;
      if (current !== session || current.started || document.hidden || ui.accountBusy || ui.applying) return;
      start(current);
    };
    timer = setTimeout(() => {
      if (window.requestIdleCallback) window.requestIdleCallback(warm, {timeout:1500});
      else warm();
    }, 650);
  };
  const render = () => {
    if (!session) { syncAccount(); return; }
    if (slot() && session.attached === slot()) return;
    clearTimeout(timer);
    app.innerHTML = navigation() + '<main class="main-shell pi-chat"><header class="topbar"><h1>ACU 对话</h1><nav aria-label="ACU对话子栏目"><button data-action="workbench" data-workbench="image-playground">图片生成</button><button data-action="workbench" data-workbench="video-playground">视频生成</button></nav></header><section class="paseo-frame" aria-label="ACU 对话"></section></main>';
    session.attached = slot();
    observer.disconnect();
    observer.observe(session.attached);
    position();
    if (!session.key) { showError(new Error('请先在工作台登录 ACU 或配置 API Key')); return; }
    if (session.loaded) return;
    session.attached.innerHTML = '<div class="paseo-loading" role="status">正在启动 ACU 对话…</div>';
    if (!session.started || session.error) start(session);
  };
  return {render, syncAccount, reset};
};

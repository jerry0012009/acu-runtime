// ACU Office hosts Paseo's complete native Web UI in the Runtime window.
globalThis.createPiChat = ({app,request,navigation,ui}) => {
  let loading = false;
  const render = async () => {
    if (loading || app.querySelector('.pi-chat')) return;
    loading = true;
    app.innerHTML = navigation() + '<main class="main-shell pi-chat"><header class="topbar"><h1>ACU 对话</h1><nav aria-label="ACU对话子栏目"><button data-action="workbench" data-workbench="image-playground">图片生成</button><button data-action="workbench" data-workbench="video-playground">视频生成</button></nav></header><section class="paseo-frame" aria-label="ACU 对话"><div class="paseo-loading">正在启动 ACU 对话…</div></section></main>';
    try {
      const result = await request('/runtime/office', {method:'POST', timeout:55000, headers:{'Content-Type':'application/json'}, body:JSON.stringify({action:'url'})});
      const frame = app.querySelector('.paseo-frame');
      if (!frame || !result.url) throw new Error('ACU 对话组件未启动');
      frame.replaceChildren();
      const iframe = document.createElement('iframe');
      iframe.title = 'ACU 对话';
      iframe.src = result.url + '/';
      iframe.setAttribute('allow', 'clipboard-read; clipboard-write; microphone');
      frame.append(iframe);
    } catch (error) {
      const frame = app.querySelector('.paseo-frame');
      if (frame) frame.textContent = error.message || 'ACU 对话组件未启动';
    } finally { loading = false; }
  };
  return {render, syncAccount: () => { if (ui.page === 'conversation') render(); }};
};

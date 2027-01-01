// ACU Office hosts Paseo's complete native Web UI in the Runtime window.
globalThis.createPiChat = ({app,request,navigation,ui}) => {
  const start = async frame => {
    const loading = document.createElement('div');
    loading.className = 'paseo-loading';
    loading.setAttribute('role', 'status');
    loading.textContent = '正在启动 ACU 对话…';
    frame.replaceChildren(loading);
    try {
      const result = await request('/runtime/office', {method:'POST', timeout:80000, headers:{'Content-Type':'application/json'}, body:JSON.stringify({action:'url'})});
      if (!frame.isConnected) return;
      if (!result.url) throw new Error('ACU 对话本地服务未返回地址');
      const iframe = document.createElement('iframe');
      iframe.title = 'ACU 对话';
      iframe.src = result.url + '/';
      iframe.setAttribute('allow', 'clipboard-read; clipboard-write; microphone');
      frame.replaceChildren(iframe);
    } catch (error) {
      if (!frame.isConnected) return;
      const failure = document.createElement('div');
      failure.className = 'paseo-error';
      const detail = document.createElement('p');
      detail.setAttribute('role', 'alert');
      detail.textContent = error.message || 'ACU 对话启动失败';
      const retry = document.createElement('button');
      retry.className = 'button primary';
      retry.type = 'button';
      retry.textContent = '重试';
      retry.addEventListener('click', () => start(frame));
      failure.append(detail, retry);
      frame.replaceChildren(failure);
    }
  };
  const render = () => {
    if (app.querySelector('.pi-chat')) return;
    app.innerHTML = navigation() + '<main class="main-shell pi-chat"><header class="topbar"><h1>ACU 对话</h1><nav aria-label="ACU对话子栏目"><button data-action="workbench" data-workbench="image-playground">图片生成</button><button data-action="workbench" data-workbench="video-playground">视频生成</button></nav></header><section class="paseo-frame" aria-label="ACU 对话"></section></main>';
    start(app.querySelector('.paseo-frame'));
  };
  return {render, syncAccount: () => { if (ui.page === 'conversation') render(); }};
};

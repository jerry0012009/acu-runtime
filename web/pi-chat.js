globalThis.createPiChat = ({ app, ui, request, navigation, icon, activeChoice, connectKernel }) => {
  const phases = { checking: '正在准备对话组件', downloading: '正在准备对话组件', installing: '正在准备对话组件', syncing: '正在同步 ACU 模型', opening: '正在打开对话工作区' };
  let state = {}, pending = false, timer;
  const $ = selector => app.querySelector(`.pi-chat ${selector}`);

  function syncAccount() {
    if (!$('section')) return;
    const connected = ui.status?.ready && activeChoice()?.models?.length;
    const busy = pending || Boolean(phases[state.phase]);
    const { installed, downloaded, total, phase } = state;
    const downloading = phase === 'downloading';
    const progress = $('progress');
    progress.hidden = !downloading;
    if (downloading && total > 0) progress.value = downloaded / total;
    else progress.removeAttribute('value');
    const primary = $('.pi-open');
    primary.hidden = !connected && !busy;
    primary.disabled = busy || !state.phase;
    primary.querySelector('span').textContent = phase === 'error' ? '重试并打开对话工作区' : installed ? '打开对话工作区' : '准备并打开对话工作区';
    $('.pi-sync').hidden = !installed || !connected;
    $('.pi-sync').disabled = $('.pi-check').disabled = busy;
    $('.pi-connect').hidden = connected || busy || !ui.status?.ready;
    $('.pi-start').hidden = ui.status?.ready || busy;
    $('.pi-start').disabled = ui.status?.starting || ui.busy;
    $('.pi-detail').textContent = !ui.status?.ready ? '等待 ACU 内核连接' : !connected ? '请先在工作台登录 ACU 或配置 API Key，并启用模型。' :
      installed ? `已就绪 · ACU 可用模型 ${activeChoice().models.length} 个` : '对话工作区将在首次使用时准备。';
    let message = phases[phase] || state.message || '';
    if (downloading && total > 0) message += ` ${Math.floor(progress.value * 100)}%（${(downloaded / 1048576).toFixed(1)} / ${(total / 1048576).toFixed(1)} MB）`;
    $('.pi-status').textContent = message || (phase === 'error' ? '准备失败，请重试。' : '');
    $('.pi-status').classList.toggle('pi-error', phase === 'error');
  }

  async function run(action) {
    if (pending) return;
    clearTimeout(timer);
    pending = true;
    syncAccount();
    try {
      state = await request(`/runtime/pi/${action}`, { method: 'POST', timeout: 10000,
        headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ provider: activeChoice()?.id }) });
    } catch (error) {
      state = { installed: state.installed, phase: 'error', message: error.message || '未能检测 PI-Desktop，请重试。' };
    } finally {
      pending = false;
      syncAccount();
      if (phases[state.phase] && $('section')) timer = setTimeout(() => run('status'), 600);
    }
  }

  function render() {
    if ($('section')) return syncAccount();
    app.innerHTML = `${navigation()}<main class="main-shell pi-chat">
      <header class="topbar"><h1>ACU对话</h1><nav aria-label="ACU对话子栏目">
        <button data-action="workbench" data-workbench="image-playground">图片生成</button>
        <button data-action="workbench" data-workbench="video-playground">视频生成</button>
      </nav></header>
      <section aria-labelledby="pi-title">
        ${icon('chat','pi-symbol')}<h2 id="pi-title">对话工作区</h2>
        <p>在 ACU Runtime 中继续对话，也可以直接处理本地文件。</p>
        <p class="pi-detail"></p>
        <button class="button primary pi-open" disabled><span></span>${icon('arrow')}</button>
        <button class="button primary pi-connect" data-page="overview" hidden>前往工作台连接 ACU ${icon('arrow')}</button>
        <button class="button primary pi-start" hidden>连接 ACU 内核 ${icon('refresh')}</button>
        <div class="pi-tools"><button class="text-button pi-sync" hidden>重新同步配置</button>
          <button class="text-button pi-check">${icon('refresh')}重新检测安装</button></div>
        <progress aria-label="下载进度" hidden></progress><p role="status" class="pi-status"></p>
      </section></main>`;
    $('.pi-open').onclick = () => run(state.installed ? 'open' : 'install');
    $('.pi-check').onclick = () => run('status');
    $('.pi-sync').onclick = () => run('sync');
    $('.pi-start').onclick = connectKernel;
    run('status');
  }
  return { render, syncAccount };
};

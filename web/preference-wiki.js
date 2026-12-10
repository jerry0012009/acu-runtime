globalThis.createACUPreferenceWiki = ({ request, escapeHTML: esc }) => {
  const categories = {
    semantic: ['偏好与事实', '该项目暂无偏好或事实。'],
    procedural: ['方法与流程', '该项目暂无方法或流程。'],
    episodic: ['案例与过程', '该项目暂无案例。'],
  };
  let kind = 'semantic', project = '', search = '', offset = 0, linked = '', chosen = '';
  let root, controller, data, projects = [], error = false;
  function paint() {
    if (!root?.isConnected) return;
    const entry = data?.items?.find(item => item.id === chosen) || data?.items?.[0];
    const field = (label, value) => value ? `<div><dt>${label}</dt><dd>${esc(value)}</dd></div>` : '';
    const category = categories[kind];
    const article = error ? '<p role="alert">暂时无法读取新版偏好。</p><button type="button" class="button secondary" data-wiki-retry>重试</button>' :
      !data ? '<p role="status">正在读取偏好…</p>' :
      !data.available ? '<p>此账户暂无已接入的项目。</p>' :
      !entry ? `<p>${search ? '没有匹配条目。' : category[1]}</p>` : `<h3 tabindex="-1">${esc(entry.title || `#${entry.id}`)}</h3>
        ${kind === 'episodic' ? '' : `<p class="wiki-text">${esc(entry.text)}</p>`}
        <dl>${field('现象', entry.observation)}${field('处理', entry.action)}${field('状态', entry.state)}${field('结果', entry.reward)}${field('依据', entry.source)}${field('日期', entry.date)}${field('记录时间', entry.time)}${field('会话', entry.session_id)}${field('标签', entry.tags.join(' · '))}${field('状态', entry.active === false ? '已停用' : '')}</dl>
        ${entry.related.length ? `<section><h4>相关条目</h4><div class="wiki-actions">${entry.related.map(ref => `<button type="button" class="button secondary" data-wiki-link="${esc(ref.kind)}" data-wiki-id="${esc(ref.id)}">${esc(categories[ref.kind]?.[0] || '')} #${esc(ref.id)}</button>`).join('')}</div></section>` : ''}`;
    root.innerHTML = `<div class="wiki-actions">
      <label>项目<select data-wiki-project>${projects.length ? projects.map(id => `<option ${id === project ? 'selected' : ''} value="${esc(id)}">${esc(id)}</option>`).join('') : '<option value="">选择项目</option>'}</select></label>
      <form data-wiki-search><label>搜索本栏<input name="q" type="search" maxlength="120" value="${esc(search)}"></label><button class="button secondary" type="submit">搜索</button></form>
    </div><div class="preference-wiki-grid">
      <aside>
        <nav aria-label="偏好栏目">${Object.entries(categories).map(([id, [name]]) => `<button type="button" class="button ${id === kind ? 'primary' : 'secondary'}" aria-pressed="${id === kind}" data-wiki-kind="${id}">${name}${data?.counts ? ` <span>${esc(String(data.counts[id]))}</span>` : ''}</button>`).join('')}</nav>
        ${data?.items?.length ? `<h3>本栏目录</h3><nav aria-label="本栏目录">${data.items.map(item => `<button type="button" class="button secondary" ${item.id === entry?.id ? 'aria-current="page"' : ''} data-wiki-entry="${esc(item.id)}">${esc(item.title || `#${item.id}`)}</button>`).join('')}</nav>` : ''}
        ${linked ? '<button type="button" class="button secondary" data-wiki-back>返回目录</button>' : data?.available && (offset || offset + data.limit < data.total) ? `<div class="wiki-actions"><button type="button" class="button secondary" data-wiki-prev ${offset ? '' : 'disabled'}>上一页</button><button type="button" class="button secondary" data-wiki-next ${offset + data.limit < data.total ? '' : 'disabled'}>下一页</button></div>` : ''}
      </aside><article class="panel preference-wiki-article"><p class="preference-muted">${category[0]}</p>${article}</article>
    </div>`;
  }
  async function load(focusArticle = false) {
    controller?.abort();
    const next = new AbortController(); controller = next;
    data = null; error = false; paint();
    try {
      const params = new URLSearchParams({ project, kind, q: search, offset: String(offset), entry: linked });
      const result = await request(`/runtime/preferences/wiki?${params}`, { signal: next.signal });
      if (controller !== next) return;
      if (result?.version !== 1 || (result.available && (!Array.isArray(result.projects) || !Array.isArray(result.items)))) throw Error('Invalid preference view');
      data = result; projects = result.projects || []; project = result.project || '';
    } catch {
      if (controller !== next) return;
      error = true;
    }
    paint();
    if (focusArticle) root?.querySelector('.preference-wiki-article h3')?.focus();
  }
  function mount(element) {
    root = element;
    root.addEventListener('click', (event) => {
      const button = event.target.closest('button');
      if (!button) return;
      const key = button.dataset;
      if (key.wikiKind) {
        kind = key.wikiKind; search = ''; offset = 0; linked = ''; chosen = ''; void load();
      } else if (key.wikiEntry) {
        chosen = key.wikiEntry; paint(); root.querySelector('.preference-wiki-article h3')?.focus();
      } else if (key.wikiLink && categories[key.wikiLink]) {
        kind = key.wikiLink; linked = key.wikiId; search = ''; offset = 0; chosen = ''; void load(true);
      } else if ('wikiBack' in key) {
        linked = ''; chosen = ''; void load();
      } else if ('wikiRetry' in key) {
        void load();
      } else if (data && ('wikiPrev' in key || 'wikiNext' in key)) {
        offset = Math.max(0, offset + ('wikiNext' in key ? data.limit : -data.limit));
        chosen = ''; void load();
      }
    });
    root.addEventListener('change', (event) => {
      if (!event.target.matches('[data-wiki-project]')) return;
      project = event.target.value; search = ''; offset = 0; linked = ''; chosen = ''; void load();
    });
    root.addEventListener('submit', (event) => {
      if (!event.target.matches('[data-wiki-search]')) return;
      event.preventDefault(); search = event.target.elements.q.value.trim(); offset = 0; linked = ''; chosen = ''; void load();
    });
    if (data || error || controller) paint();
    else void load();
  }
  function reset() {
    controller?.abort(); controller = undefined;
    data = undefined; projects = []; error = false; root = null;
    kind = 'semantic'; project = ''; search = ''; offset = 0; linked = ''; chosen = '';
  }
  return { mount, reset };
};

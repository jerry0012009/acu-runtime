globalThis.acuBillingAccount = (() => {
  const numeric = value => value != null && value !== '' && Number.isFinite(Number(value)) ? Number(value) : null;
  const money = value => {
    const amount = numeric(value);
    if (amount == null) return '—';
    if (amount > 0 && amount < .01) return '< ¥0.01';
    return '¥' + amount.toLocaleString('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 2 });
  };
  const identity = account => JSON.stringify([account?.identity || account?.site, account?.username, !!account?.loggedIn]);

  function retainFields(result, previous) {
    if (!result.loggedIn || !previous?.loggedIn || previous.days !== result.days || previous.page !== result.page) return result;
    for (const [warning, fields] of [
      ['balance', ['balanceQuota']], ['currency', ['cnyPerQuota']], ['overview', ['overview']],
      ['summary', ['summary']], ['logs', ['logs', 'total']]
    ]) {
      if (result.warnings?.[warning]) for (const field of fields) result[field] = previous[field] ?? result[field];
    }
    if (Object.keys(result.warnings || {}).length) result.updatedAt = previous.updatedAt;
    return result;
  }

  function metrics(result, days, balanceTitle = '') {
    const data = result?.loggedIn === false ? null : result;
    const balance = numeric(data?.balanceQuota);
    const currency = numeric(data?.cnyPerQuota);
    const overview = data?.overview;
    const count = numeric(overview?.count);
    const comparison = overview?.comparison;
    const saved = numeric(comparison?.savedCny);
    const percent = numeric(comparison?.savedPercent);
    const reference = numeric(comparison?.referenceCny);
    const actual = numeric(comparison?.chargeCny);
    const compared = numeric(comparison?.count);
    const comparable = saved != null && percent != null && reference > 0 && actual != null && compared > 0 && count >= compared;
    const premium = saved < 0;
    const basis = comparison?.basis === 'official' ? '官方价' : comparison?.basis === 'openrouter' ? 'OpenRouter 参考价' : '平台参考价';
    const comparisonTitle = comparable ? `${compared === count ? '' : '可比用量 · '}较${basis}${premium ? '多付' : '节省'}` : '费用对比';
    return `<div class="billing-account-metrics">
      <section><span>账户余额</span><strong${balanceTitle ? ` title="${balanceTitle}"` : ''}>${money(balance != null && currency > 0 ? balance * currency : null)}</strong><small>当前可用</small></section>
      <section><span>最近 ${days === 1 ? '24 小时' : days + ' 天'}消费</span><strong>${money(overview?.chargeCny ?? data?.summary?.user_charge_cny)}</strong><small>${count != null ? count.toLocaleString('zh-CN') + ' 笔消费' : '—'}</small></section>
      <section class="billing-saving${comparable && !premium ? ' is-saving' : ''}"><span>${comparisonTitle}</span>
        <div class="billing-saving-value"><strong>${comparable ? money(Math.abs(saved)) : '—'}</strong>${comparable ? `<span class="billing-saving-percent">${premium ? '+' : '−'}${Math.abs(percent).toLocaleString('zh-CN', { maximumFractionDigits: 1 })}%</span>` : ''}</div>
        ${comparable ? `<details class="billing-comparison"><summary>查看对照</summary><dl><div><dt>${basis}同用量费用</dt><dd>${money(reference)}</dd></div><div><dt>ACU 实际扣费</dt><dd>${money(actual)}</dd></div><div><dt>可比记录</dt><dd>${compared.toLocaleString('zh-CN')} / ${count.toLocaleString('zh-CN')}</dd></div></dl></details>` : '<small>暂无可比账单</small>'}
      </section></div>`;
  }

  return { money, identity, retainFields, metrics };
})();

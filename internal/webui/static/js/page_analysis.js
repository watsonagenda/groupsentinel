// 分析：运行状态 → 草稿审视 → 采纳（写画像、建停用规则）。

import { api } from './api.js';
import { h, clear, toast, fmtTime } from './dom.js';

let renderToken = 0;

export async function render(main) {
  const my = ++renderToken;
  const [status, stats] = await Promise.all([
    api.get('/api/v1/analysis'),
    api.get('/api/v1/reviews/stats?hours=0'),
  ]);
  if (my !== renderToken) return;
  clear(main);

  main.appendChild(h('section', { class: 'page-head' },
    h('h1', {}, '分析'),
    h('p', { class: 'sub' },
      '模型读你亲手确认过的样本，提炼个人画像和细粒度筛选规则。规则草稿一律停用，启用与否由你逐条决定。')));

  const running = status.job && status.job.status === 'running';
  main.appendChild(h('section', { class: 'panel' },
    h('div', { class: 'panel-head' },
      h('h2', {}, '从你的调整中提炼规则'),
      h('span', { class: 'sub' }, `已有 ${stats.learnable} 条可学习样本 / 至少 ${stats.min_confirmed} 条`)),
    h('p', { class: 'sub' },
      '分析只读你在看板上亲手确认过的样本（一键同意不算）。没有采样会话也可以直接分析。'),
    h('div', { class: 'row' },
      h('button', {
        class: 'btn primary',
        disabled: running || stats.learnable < stats.min_confirmed,
        onclick: async () => {
          try {
            await api.post('/api/v1/analysis', {});
            toast('分析已开始');
            await render(document.getElementById('main'));
          } catch (e) {
            toast(e.message, 'error');
          }
        },
      }, running ? '分析进行中…' : '开始分析'))));

  if (status.job && status.job.status === 'running') {
    const panel = h('section', { class: 'panel' },
      h('h2', {}, '正在分析…'),
      h('p', { class: 'sub' }, `任务 ${status.job.id} 运行中，通常需要 30–90 秒。`));
    main.appendChild(panel);
    setTimeout(() => {
      if (my === renderToken) render(document.getElementById('main'));
    }, 3000);
    return;
  }

  if (status.job && status.job.status === 'failed') {
    main.appendChild(h('div', { class: 'banner error' },
      `上次分析失败：${status.job.error || '未知错误'}。可以回到「采样」页重新发起。`));
  }

  if (!status.latest) {
    main.appendChild(h('div', { class: 'empty' },
      '还没有分析结果。先到「看板」拖动调整卡片，攒够确认样本后再点上面的「开始分析」。'));
    return;
  }

  const a = await api.get(`/api/v1/analysis/${status.latest.id}`);
  if (my !== renderToken) return;
  renderDraft(main, a);
}

function renderDraft(main, a) {
  const accepted = a.accepted;

  // 个性化画像
  main.appendChild(h('section', { class: 'panel' },
    h('div', { class: 'panel-head' },
      h('h2', {}, '个人画像'),
      h('span', { class: 'sub' }, `基于你确认的 ${a.input_count} 条样本`)),
    h('pre', { class: 'profile' }, a.profile || '（这次没有生成画像）')));

  const picks = new Set(a.rules ? a.rules.map((_, i) => i) : []);
  if (accepted) picks.clear();

  const rulesPanel = h('section', { class: 'panel' },
    h('div', { class: 'panel-head' },
      h('h2', {}, `规则草稿（${a.rules ? a.rules.length : 0} 条）`),
      h('span', { class: 'sub' }, accepted ? '已采纳' : '勾选要创建的规则；草稿默认停用，启用是单独的动作')));

  if (!a.rules || !a.rules.length) {
    rulesPanel.appendChild(h('div', { class: 'empty' }, '这次没有提炼出规则。'));
  } else {
    a.rules.forEach((r, i) => {
      const box = h('input', { type: 'checkbox', checked: picks.has(i) });
      box.addEventListener('change', () => {
        if (box.checked) picks.add(i);
        else picks.delete(i);
      });
      const kindMap = { hint: ['提示', 'info'], drop: ['丢弃', 'danger'], keep: ['关注', 'ok'] };
      const [kindCN, kindCls] = kindMap[r.kind] || [r.kind, ''];
      let invalid = false;
      if (r.kind === 'drop' || r.kind === 'keep') {
        try {
          new RegExp(r.pattern);
        } catch {
          invalid = true;
        }
      }
      rulesPanel.appendChild(h('div', { class: 'draft-rule' },
        h('div', { class: 'rule-top' },
          accepted ? null : h('label', { class: 'check' }, box),
          h('span', { class: `chip ${kindCls}` }, kindCN),
          h('span', { class: 'rule-title' }, r.title || r.pattern || '（未命名规则）'),
          invalid ? h('span', { class: 'chip danger' }, '正则无效（采纳时会跳过）') : null),
        h('div', { class: 'rule-body' },
          r.description ? h('p', {}, r.description) : null,
          r.condition ? h('p', {}, `条件：${r.condition}`) : null,
          r.exception ? h('p', {}, `例外：${r.exception}`) : null,
          r.pattern ? h('p', {}, '正则：', h('code', {}, r.pattern)) : null)));
    });
  }
  main.appendChild(rulesPanel);

  if (!accepted) {
    const applyProfile = h('input', { type: 'checkbox', checked: true });
    const enableNow = h('input', { type: 'checkbox' });
    const acceptBtn = h('button', {
      class: 'btn primary',
      onclick: async () => {
        try {
          const res = await api.post(`/api/v1/analysis/${a.id}/accept`, {
            apply_profile: applyProfile.checked,
            rule_idxs: [...picks],
            enable: enableNow.checked,
            session_id: a.session_id || '',
          });
          toast(`已采纳：画像${res.profile_saved ? '已更新' : '未改'}，新建规则 ${res.rules_created.length} 条`);
          await render(document.getElementById('main'));
        } catch (e) {
          toast(e.message, 'error');
        }
      },
    }, '采纳所选规则并保存画像');

    main.appendChild(h('section', { class: 'panel' },
      h('h2', {}, '采纳这次分析'),
      h('label', { class: 'check' }, applyProfile, '把新画像写入 profile.md（下一次判定起生效）'),
      h('label', { class: 'check' }, enableNow, '创建后立即启用所选规则（默认停用，可稍后在「机制」页开启）'),
      h('p', { class: 'sub' }, '采纳不可撤销；若对规则不满意，可以先不采纳，或在「机制」页停用/删除。'),
      h('div', { class: 'row' }, acceptBtn)));
  } else {
    main.appendChild(h('div', { class: 'banner ok' },
      `这次分析已于 ${fmtTime(a.accepted_at)} 采纳。规则可在「机制」页管理。`));
  }
}

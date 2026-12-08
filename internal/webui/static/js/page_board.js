// 看板（默认首页）：消息卡片的自动分类 + 全局拖拽调整 + 效果检查。
// 这是产品的核心界面：AI 先分一遍 → 人拖拽纠正 → 检查分得好不好 → 从调整里学规则。

import { api } from './api.js';
import { h, clear, toast, modal, promptText } from './dom.js';
import { renderBoard, laneName } from './cards.js';

let renderToken = 0;
const state = { hours: 24, filter: 'all' };

const SCOPES = [
  { hours: 24, label: '24 小时', limit: 600 },
  { hours: 72, label: '3 天', limit: 1000 },
  { hours: 168, label: '7 天', limit: 1500 },
  { hours: 0, label: '全部', limit: 2000 },
];

const FILTERS = [
  { key: 'all', label: '全部' },
  { key: 'forward', label: '立刻转发' },
  { key: 'digest', label: '日报' },
  { key: 'defer', label: '待定' },
  { key: 'ignore', label: '忽略' },
  { key: 'reviewed', label: '我检查过的' },
];

const LANE_KEYS = ['forward', 'digest', 'defer', 'ignore'];

function scopeOf() {
  return SCOPES.find((s) => s.hours === state.hours) || SCOPES[0];
}

export async function render(main) {
  const my = ++renderToken;
  const scope = scopeOf();
  const qs = `hours=${scope.hours}&limit=${scope.limit}`;
  const [stats, cardsData, digest] = await Promise.all([
    api.get(`/api/v1/reviews/stats?${qs}`),
    api.get(`/api/v1/messages?${qs}`),
    api.get('/api/v1/digest/preview'),
  ]);
  if (my !== renderToken) return;
  clear(main);

  const cards = cardsData.cards || [];

  main.appendChild(h('section', { class: 'page-head' },
    h('h1', {}, '看板'),
    h('p', { class: 'sub' },
      'AI 先把每条消息按理解放进泳道；你觉得分得不对就把卡片拖走。改完点「效果检查」，看看它分得好不好，再让它把你的判断学成规则。')));

  const scopeRow = h('div', { class: 'chip-row' }, h('span', { class: 'chip-label' }, '范围'));
  for (const s of SCOPES) {
    scopeRow.appendChild(h('button', {
      class: `chip-btn${s.hours === state.hours ? ' active' : ''}`,
      onclick: () => {
        state.hours = s.hours;
        render(main);
      },
    }, s.label));
  }
  main.appendChild(scopeRow);

  main.appendChild(effectStrip(stats));

  const filterRow = h('div', { class: 'chip-row' }, h('span', { class: 'chip-label' }, '过滤'));
  for (const f of FILTERS) {
    let label = f.label;
    if (f.key === 'defer' && stats.uncertain_pending) label += `（${stats.uncertain_pending} 未判）`;
    filterRow.appendChild(h('button', {
      class: `chip-btn${f.key === state.filter ? ' active' : ''}`,
      onclick: () => {
        state.filter = f.key;
        render(main);
      },
    }, label));
  }
  main.appendChild(filterRow);

  let visible = cards;
  if (state.filter === 'reviewed') visible = cards.filter((c) => c.state === 'confirmed');
  else if (LANE_KEYS.includes(state.filter)) visible = cards.filter((c) => c.lane === state.filter);

  const box = h('div', { class: 'board-wrap' });
  main.appendChild(box);

  const refresh = () => render(main);
  const move = async (card, lane) => {
    try {
      await api.post('/api/v1/reviews', { seq: card.seq, lane });
      toast(`#${card.seq} → ${laneName(lane)}`);
      await refresh();
    } catch (e) {
      toast(e.message, 'error');
    }
  };
  renderBoard(box, visible, {
    onMove: move,
    onAgree: (card) => move(card, card.suggested_lane || card.lane),
    onNote: async (card) => {
      const note = await promptText(
        `给 #${card.seq} 写备注`,
        '比如：这类平时没用，但出现「限量/秒杀」时要立刻转发',
        card.note || '',
      );
      if (note === null) return;
      try {
        await api.post('/api/v1/reviews', { seq: card.seq, lane: card.lane, note });
        await refresh();
      } catch (e) {
        toast(e.message, 'error');
      }
    },
  });

  main.appendChild(h('p', { class: 'keyhint' },
    '快捷键：J/K 移动选中 · 1 立刻转发 2 日报 3 待定 4 忽略 · Enter 同意 AI · E 备注'));

  main.appendChild(h('details', { class: 'panel digest-details' },
    h('summary', {}, '日报预览（最近 24 小时）'),
    h('pre', { class: 'digest' }, digest.text)));
}

function effectStrip(stats) {
  const pct = Math.round((stats.agree_rate || 0) * 100);
  const strip = h('section', { class: 'panel effect-strip' },
    h('div', { class: 'effect-line' },
      h('span', {}, `范围内 ${stats.total} 条`),
      h('span', { class: 'sep' }, '·'),
      h('span', {}, `你已检查 ${stats.reviewed}`),
      h('span', { class: 'sep' }, '·'),
      stats.comparable
        ? h('span', { class: 'strong' }, `一致率 ${pct}%（${stats.agree}/${stats.comparable} 条可比）`)
        : h('span', { class: 'muted' }, '拖动卡片后这里会出现一致率')),
    h('div', { class: 'effect-actions' },
      h('button', { class: 'btn small', onclick: () => showEffectCheck(stats) }, '效果检查'),
      h('button', {
        class: 'btn small primary',
        onclick: () => {
          location.hash = '#/analysis';
        },
      }, '去分析')));
  if (stats.missed_count || stats.false_positive_count) {
    strip.appendChild(h('div', { class: 'effect-warn' },
      [
        stats.missed_count ? `漏报 ${stats.missed_count} 条` : '',
        stats.false_positive_count ? `误报 ${stats.false_positive_count} 条` : '',
      ].filter(Boolean).join(' · ') + '（点「效果检查」看样例）'));
  }
  return strip;
}

async function showEffectCheck(stats) {
  const pct = (v) => `${Math.round((v || 0) * 100)}%`;
  const rows = [
    { key: 'forward', name: '立刻转发' },
    { key: 'digest', name: '日报' },
    { key: 'ignore', name: '忽略' },
  ];
  const body = h('div', {});
  body.appendChild(h('p', {},
    `范围：最近 ${scopeOf().label}，共 ${stats.total} 条；你已检查 ${stats.reviewed} 条，还有 ${stats.unreviewed} 条没看过` +
    (stats.uncertain_pending ? `（其中拿不准 ${stats.uncertain_pending} 条）` : '') + '。'));
  body.appendChild(h('p', { class: 'effect-verdict' },
    stats.comparable
      ? `在你检查过的 ${stats.comparable} 条可比样本里，AI 与你的一致率是 ${pct(stats.agree_rate)}：一致 ${stats.agree} 条，需要你改的 ${stats.adjusted} 条。`
      : '还没有可比较的裁决——先拖动几张卡片，这里就会出现 AI 与你的对比。'));

  const table = h('table', { class: 'matrix' },
    h('thead', {}, h('tr', {},
      h('th', {}, '你的归属 ↓ / AI 建议 →'),
      h('th', {}, '立刻'),
      h('th', {}, '日报'),
      h('th', {}, '忽略'))),
    h('tbody', {}, rows.map((r) => h('tr', {},
      h('th', {}, r.name),
      h('td', {}, String((stats.matrix[r.key] || {}).forward || 0)),
      h('td', {}, String((stats.matrix[r.key] || {}).digest || 0)),
      h('td', {}, String((stats.matrix[r.key] || {}).ignore || 0))))));
  body.appendChild(h('div', { class: 'matrix-wrap' }, table));

  const samples = (title, note, items, cls) => {
    if (!items || !items.length) return null;
    const box = h('div', { class: 'effect-samples' }, h('h4', { class: cls }, `${title}：${note}`));
    for (const s of items) {
      box.appendChild(h('div', { class: 'effect-sample' },
        h('span', { class: 'card-seq' }, `#${s.seq}`),
        h('span', { class: 'sample-diff' }, `AI：${laneName(s.suggested)} → 你：${laneName(s.final)}`),
        h('div', { class: 'sample-text' }, s.text || '（无文本）')));
    }
    return box;
  };
  for (const box of [
    samples('漏报', 'AI 说不用管，你改得更重要', stats.missed, 'danger-text'),
    samples('误报', 'AI 建议转发，你改得没那么重要', stats.false_positive, 'warn-text'),
  ]) {
    if (box) body.appendChild(box);
  }

  body.appendChild(h('p', { class: 'sub' },
    `学习：目前有 ${stats.learnable} 条已确认样本可以进入分析（至少需要 ${stats.min_confirmed} 条）。`));

  const action = await modal(`效果检查 · 最近 ${scopeOf().label}`, body, [
    { label: '关闭', value: null, kind: 'ghost' },
    { label: '去分析提炼规则', value: 'analysis', kind: 'primary' },
  ]);
  if (action === 'analysis') {
    location.hash = '#/analysis';
  }
}

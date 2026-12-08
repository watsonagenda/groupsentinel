// 今日：待定队列（拿不准）+ 24 小时概览 + 日报预览。

import { api } from './api.js';
import { h, clear, fmtTime, toast } from './dom.js';

export async function render(main) {
  const [status, pending, digest] = await Promise.all([
    api.get('/api/v1/status'),
    api.get('/api/v1/pending'),
    api.get('/api/v1/digest/preview'),
  ]);
  clear(main);

  const c = status.counts || {};
  main.appendChild(h('section', { class: 'page-head' },
    h('h1', {}, '今日'),
    h('p', { class: 'sub' },
      `最近 24 小时 ${c.total || 0} 条：立刻转发 ${c.immediate || 0} · 日报 ${c.digest || 0} · 忽略 ${c.ignored || 0}` +
      (status.dry_run ? ' · 演练模式（不外发）' : ''))));

  const pendPanel = h('section', { class: 'panel' },
    h('div', { class: 'panel-head' },
      h('h2', {}, `拿不准 ${pending.cards.length ? `（${pending.cards.length}）` : ''}`),
      h('span', { class: 'sub' }, '模型判断不了的消息。你判一条，模型就多学一条。')));
  if (!pending.cards.length) {
    pendPanel.appendChild(h('div', { class: 'empty' }, '没有待定的消息。'));
  } else {
    const list = h('div', { class: 'pending-list' });
    for (const card of pending.cards) list.appendChild(pendingRow(card, () => render(main)));
    pendPanel.appendChild(list);
  }
  main.appendChild(pendPanel);

  main.appendChild(h('section', { class: 'panel' },
    h('div', { class: 'panel-head' },
      h('h2', {}, '日报预览'),
      h('span', { class: 'sub' }, `最近 ${digest.hours} 小时；到点会自动发到目标群`)),
    h('pre', { class: 'digest' }, digest.text)));
}

function pendingRow(card, refresh) {
  const act = (label, lane, primary) => h('button', {
    class: `btn small ${primary ? 'primary' : ''}`,
    onclick: async () => {
      try {
        await api.post('/api/v1/reviews', { seq: card.seq, lane });
        toast(`已记为「${label}」`);
        await refresh();
      } catch (e) {
        toast(e.message, 'error');
      }
    },
  }, label);

  return h('div', { class: 'pending-row' },
    h('div', { class: 'pending-main' },
      h('div', { class: 'card-top' },
        h('span', { class: 'card-seq' }, `#${card.seq}`),
        h('span', { class: 'card-time' }, fmtTime(card.ts)),
        h('span', { class: 'chip warn' }, '拿不准')),
      h('div', { class: 'card-text' }, card.text || '（无文本）'),
      h('div', { class: 'card-meta' },
        [card.group_name || card.group_id, card.sender_name || card.sender_id].filter(Boolean).join(' · '))),
    h('div', { class: 'pending-actions' },
      act('立刻转发', 'forward', true),
      act('进日报', 'digest'),
      act('忽略', 'ignore'),
      act('仍拿不准', 'defer')));
}

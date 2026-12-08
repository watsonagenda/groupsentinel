// 四泳道卡片看板：拖拽 + 键盘。纯 DOM，无依赖。

import { h, clear, fmtTime } from './dom.js';

export const LANES = [
  { key: 'defer', name: '待定', hint: '拿不准 / 还没判定' },
  { key: 'ignore', name: '忽略', hint: '不感兴趣，留底即可' },
  { key: 'digest', name: '日报', hint: '攒进每天日报' },
  { key: 'forward', name: '立刻转发', hint: '马上发到唯一目标群' },
];

export function laneName(key) {
  const lane = LANES.find((l) => l.key === key);
  return lane ? lane.name : key;
}

function suggestionChip(card) {
  if (card.state === 'confirmed') return h('span', { class: 'chip ok' }, '已确认');
  if (card.state === 'pending') return h('span', { class: 'chip muted' }, '模型未判定');
  if (card.uncertain) return h('span', { class: 'chip warn' }, '拿不准');
  switch (card.lane) {
    case 'forward':
      return h('span', { class: 'chip ok' }, '建议立刻');
    case 'digest':
      return h('span', { class: 'chip info' }, '建议日报');
    case 'ignore':
      return h('span', { class: 'chip' }, '建议忽略');
    default:
      return h('span', { class: 'chip' }, '有建议');
  }
}

/**
 * 渲染看板。
 * opts: { onMove(card, lane), onAgree(card), onNote(card), selectable(bool) }
 */
export function renderBoard(container, cards, opts = {}) {
  let selectedSeq = cards.length ? cards[cards.length - 1].seq : null;

  const draw = () => {
    clear(container);
    const board = h('div', { class: 'board', tabindex: '0' });
    for (const lane of LANES) {
      const inLane = cards.filter((c) => c.lane === lane.key).slice().reverse();
      const col = h('section', {
        class: `lane lane-${lane.key}`,
        ondragover: (e) => {
          e.preventDefault();
          e.dataTransfer.dropEffect = 'move';
          col.classList.add('drop-hover');
        },
        ondragleave: (e) => {
          if (!col.contains(e.relatedTarget)) col.classList.remove('drop-hover');
        },
        ondrop: (e) => {
          e.preventDefault();
          col.classList.remove('drop-hover');
          const seq = Number(e.dataTransfer.getData('text/plain'));
          const card = cards.find((c) => c.seq === seq);
          if (card && card.lane !== lane.key && opts.onMove) opts.onMove(card, lane.key);
        },
      });
      col.appendChild(h('header', { class: 'lane-head' },
        h('span', { class: 'lane-name' }, lane.name),
        h('span', { class: 'lane-count' }, String(inLane.length)),
        h('span', { class: 'lane-hint' }, lane.hint)));
      const list = h('div', { class: 'lane-cards' });
      for (const card of inLane) list.appendChild(cardEl(card));
      if (!inLane.length) list.appendChild(h('div', { class: 'lane-empty' }, '—'));
      col.appendChild(list);
      board.appendChild(col);
    }
    container.appendChild(board);
    board.addEventListener('keydown', (e) => onKey(e, board));
  };

  const cardEl = (card) => {
    const el = h('article', {
      class: `card state-${card.state}${card.uncertain ? ' uncertain' : ''}${card.seq === selectedSeq ? ' selected' : ''}`,
      draggable: 'true',
      tabindex: '0',
      dataset: { seq: String(card.seq) },
      ondragstart: (e) => {
        e.dataTransfer.setData('text/plain', String(card.seq));
        e.dataTransfer.effectAllowed = 'move';
        el.classList.add('dragging');
      },
      ondragend: () => el.classList.remove('dragging'),
      onclick: (e) => {
        if (e.target.closest('button')) return;
        select(card.seq);
      },
    },
      h('div', { class: 'card-top' },
        h('span', { class: 'card-seq' }, `#${card.seq}`),
        h('span', { class: 'card-time' }, fmtTime(card.ts)),
        suggestionChip(card)),
      h('div', { class: 'card-text' }, card.text || '（无文本）'),
      h('div', { class: 'card-meta' },
        [card.group_name || card.group_id, card.sender_name || card.sender_id].filter(Boolean).join(' · ')),
      card.note ? h('div', { class: 'card-note' }, `备注：${card.note}`) : null,
      h('div', { class: 'card-actions' },
        card.state === 'suggested' && !card.uncertain && opts.onAgree
          ? h('button', {
            class: 'btn small',
            onclick: (e) => {
              e.stopPropagation();
              opts.onAgree(card);
            },
          }, '同意建议')
          : null,
        opts.onNote
          ? h('button', {
            class: 'btn small ghost',
            onclick: (e) => {
              e.stopPropagation();
              opts.onNote(card);
            },
          }, card.note ? '改备注' : '备注')
          : null));
    return el;
  };

  const select = (seq) => {
    selectedSeq = seq;
    for (const el of container.querySelectorAll('.card')) {
      el.classList.toggle('selected', Number(el.dataset.seq) === seq);
    }
    const target = container.querySelector(`.card[data-seq="${seq}"]`);
    if (target) target.focus({ preventScroll: true });
  };

  const onKey = (e, board) => {
    const tag = e.target.tagName;
    if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return;
    const els = [...board.querySelectorAll('.card')];
    if (!els.length) return;
    let idx = els.findIndex((el) => Number(el.dataset.seq) === selectedSeq);
    if (idx < 0) idx = 0;
    const pick = (i) => {
      const el = els[Math.max(0, Math.min(i, els.length - 1))];
      select(Number(el.dataset.seq));
      el.scrollIntoView({ block: 'nearest' });
    };
    if (e.key === 'j' || e.key === 'ArrowDown') {
      e.preventDefault();
      pick(idx + 1);
      return;
    }
    if (e.key === 'k' || e.key === 'ArrowUp') {
      e.preventDefault();
      pick(idx - 1);
      return;
    }
    const card = cards.find((c) => c.seq === selectedSeq);
    if (!card) return;
    const laneIdx = ['1', '2', '3', '4'].indexOf(e.key);
    if (laneIdx >= 0) {
      e.preventDefault();
      if (opts.onMove && LANES[laneIdx].key !== card.lane) opts.onMove(card, LANES[laneIdx].key);
      return;
    }
    if (e.key === 'Enter') {
      e.preventDefault();
      if (card.state === 'suggested' && !card.uncertain && opts.onAgree) opts.onAgree(card);
      return;
    }
    if (e.key === 'e' || e.key === 'E') {
      e.preventDefault();
      if (opts.onNote) opts.onNote(card);
    }
  };

  draw();
}

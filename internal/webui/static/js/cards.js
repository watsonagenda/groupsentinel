// 四泳道卡片看板：拖拽 + 键盘。纯 DOM，无依赖。
// 泳道顺序 = 重要度从高到低：立刻转发 / 日报 / 待定 / 忽略（键盘 1–4 与此对应）。

import { h, clear, fmtTime } from './dom.js';

export const LANES = [
  { key: 'forward', name: '立刻转发', hint: '很重要，马上发到目标群' },
  { key: 'digest', name: '日报', hint: '值得看，攒进每天日报' },
  { key: 'defer', name: '待定', hint: '模型拿不准，等你判断' },
  { key: 'ignore', name: '忽略', hint: '不感兴趣，留底即可' },
];

export function laneName(key) {
  const lane = LANES.find((l) => l.key === key);
  return lane ? lane.name : key;
}

const AI_LABEL = {
  forward: ['AI：立刻转发', 'ok'],
  digest: ['AI：日报', 'info'],
  ignore: ['AI：忽略', ''],
  defer: ['AI：拿不准', 'warn'],
};

// 活动类型徽标：只展示用户关心的几类（other 不打扰视线）。
const KIND_LABEL = {
  direct_claim: '直接领取',
  keyword_search: '关键词搜索',
  reservation: '预约可得',
  checkin: '日常签到',
  complex_spend: '复杂/花钱',
};

// 核实徽标：suspect 表示核实存疑、已自动降级为日报。
const VERIFY_LABEL = {
  ok: ['已核实', 'ok'],
  suspect: ['核实存疑', 'warn'],
  error: ['未核实', 'muted'],
  quota: ['未核实', 'muted'],
};

function badges(card) {
  if (card.state === 'pending') {
    return h('span', { class: 'card-badges' }, h('span', { class: 'chip muted' }, '模型未判定'));
  }
  const [label, cls] = AI_LABEL[card.suggested_lane] || ['AI 已分类', ''];
  const box = h('span', { class: 'card-badges' }, h('span', { class: `chip ${cls}` }, label));
  if (card.fragment) {
    box.appendChild(h('span', { class: 'chip muted', title: '同一活动的补充消息，不单独转发' }, '同活动补充'));
  }
  const kind = KIND_LABEL[card.activity_kind];
  if (kind) {
    box.appendChild(h('span', { class: 'chip info' }, kind));
  }
  const verify = VERIFY_LABEL[card.verify_status];
  if (verify) {
    box.appendChild(h('span', { class: `chip ${verify[1]}`, title: card.verify_note || '' }, verify[0]));
  }
  if (card.state === 'confirmed') {
    const adjusted = card.suggested_lane && card.suggested_lane !== card.lane;
    box.appendChild(h('span', { class: `chip ${adjusted ? 'warn' : 'ok'}` }, adjusted ? '已调整' : '已检查'));
  }
  return box;
}

/**
 * 渲染看板。
 * opts: { onMove(card, lane), onAgree(card), onNote(card) }
 */
export function renderBoard(container, cards, opts = {}) {
  let selectedSeq = cards.length ? cards[cards.length - 1].seq : null;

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
        badges(card)),
      h('div', { class: 'card-text' }, card.text || '（无文本）'),
      h('div', { class: 'card-meta' },
        [card.group_name || card.group_id, card.sender_name || card.sender_id,
          card.category ? `类别：${card.category}` : ''].filter(Boolean).join(' · ')),
      card.note ? h('div', { class: 'card-note' }, `备注：${card.note}`) : null,
      h('div', { class: 'card-actions' },
        card.state === 'suggested' && !card.uncertain && opts.onAgree
          ? h('button', {
            class: 'btn small',
            onclick: (e) => {
              e.stopPropagation();
              opts.onAgree(card);
            },
          }, '同意 AI')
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
    // 初次渲染就把焦点放到选中卡片上，键盘 1–4 / J/K 无需先点击即可用
    const focused = board.querySelector(`.card[data-seq="${selectedSeq}"]`);
    if (focused) focused.focus({ preventScroll: true });
  };

  const select = (seq) => {
    selectedSeq = seq;
    for (const el of container.querySelectorAll('.card')) {
      el.classList.toggle('selected', Number(el.dataset.seq) === seq);
    }
    const target = container.querySelector(`.card[data-seq="${seq}"]`);
    if (target) target.focus({ preventScroll: true });
  };

  const onKey = (e, boardEl) => {
    const tag = e.target.tagName;
    if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return;
    const els = [...boardEl.querySelectorAll('.card')];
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

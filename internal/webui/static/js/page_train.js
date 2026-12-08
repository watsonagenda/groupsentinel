// 采样：开始采样 → 收集中 → 四泳道确认 → 触发分析。

import { api } from './api.js';
import { h, clear, toast, modal, promptText } from './dom.js';
import { renderBoard } from './cards.js';

let renderToken = 0;

export async function render(main) {
  const my = ++renderToken;
  const [train, cfg] = await Promise.all([api.get('/api/v1/train'), api.get('/api/v1/config')]);
  if (my !== renderToken) return;
  clear(main);

  main.appendChild(h('section', { class: 'page-head' },
    h('h1', {}, '采样训练'),
    h('p', { class: 'sub' }, '让模型先按它的理解分一遍；你把卡片拖进正确的车道。确认够了，再让模型顺着你的判断总结筛选机制。')));

  const s = train.session;
  if (!s || s.status === 'aborted' || s.status === 'done') {
    startView(main, cfg, train);
    return;
  }
  if (s.status === 'collecting') {
    collectingView(main, s, train, my);
    return;
  }
  await reviewView(main, cfg, s, my);
}

function startView(main, cfg, train) {
  const blocked = !cfg.dry_run || cfg.llm.provider === 'off';
  const count = h('input', {
    class: 'input',
    type: 'number',
    min: '10',
    max: String(cfg.train.max_count),
    value: String(cfg.train.target_count),
  });
  const hours = h('input', {
    class: 'input',
    type: 'number',
    min: '1',
    max: '720',
    value: String(cfg.train.target_hours),
  });
  const panel = h('section', { class: 'panel' },
    h('h2', {}, '开始一次新的采样'),
    h('p', { class: 'sub' },
      '采样期间消息只入库、判定一律不转发（代码级硬约束），结束后逐条确认。默认 400 条或 7 天，先到为准。'));
  if (!cfg.dry_run) {
    panel.appendChild(h('div', { class: 'banner warn' },
      '当前不是演练模式。请先到「设置」开启演练模式（dry_run=true）再开始采样。'));
  }
  if (cfg.llm.provider === 'off') {
    panel.appendChild(h('div', { class: 'banner error' },
      'LLM 未启用（provider=off），采样没有意义。请先在 config.yaml 里启用模型。'));
  }
  if (train.session && train.session.status === 'done') {
    panel.appendChild(h('div', { class: 'banner info' },
      `上一次采样 ${train.session.id} 已完成，可在「机制」页查看它产出的规则。`));
  }
  panel.appendChild(h('div', { class: 'grid-2' },
    h('div', { class: 'field' }, h('label', {}, '采样条数'), count),
    h('div', { class: 'field' }, h('label', {}, '最长时长（小时）'), hours)));
  panel.appendChild(h('div', { class: 'row' },
    h('button', {
      class: 'btn primary',
      disabled: blocked,
      onclick: async () => {
        try {
          await api.post('/api/v1/train/start', {
            target_count: Number(count.value) || 0,
            target_hours: Number(hours.value) || 0,
          });
          toast('采样已开始');
          await render(document.getElementById('main'));
        } catch (e) {
          toast(e.message, 'error');
        }
      },
    }, '开始采样')));
  main.appendChild(panel);
}

function collectingView(main, s, train, my) {
  const pct = s.target_count ? Math.round((train.collected / s.target_count) * 100) : 0;
  const panel = h('section', { class: 'panel' },
    h('h2', {}, '正在收集样本'),
    h('progress', { max: String(s.target_count), value: String(Math.min(train.collected, s.target_count)) }),
    h('div', { class: 'progress-meta' },
      h('span', {}, `${train.collected} / ${s.target_count} 条（${pct}%）`),
      h('span', {}, `最晚 ${s.target_hours} 小时后自动结束`)),
    h('p', { class: 'sub' },
      `会话 ${s.id} 开始于 ${new Date(s.started_at * 1000).toLocaleString()}。这期间判定只记录，绝不外发。`),
    h('div', { class: 'row' },
      h('button', {
        class: 'btn',
        onclick: async () => {
          try {
            await api.post('/api/v1/train/stop');
            await render(document.getElementById('main'));
          } catch (e) {
            toast(e.message, 'error');
          }
        },
      }, '提前结束，进入确认'),
      h('button', {
        class: 'btn danger-ghost',
        onclick: async () => {
          const ok = await modal('放弃这次采样？', '已收集的消息仍保留在库里，但不会进入确认流程。', [
            { label: '再想想', value: null, kind: 'ghost' },
            { label: '放弃', value: 'ok', kind: 'danger' },
          ]);
          if (ok !== 'ok') return;
          try {
            await api.post('/api/v1/train/abandon');
            await render(document.getElementById('main'));
          } catch (e) {
            toast(e.message, 'error');
          }
        },
      }, '放弃这次采样')));
  main.appendChild(panel);
  setTimeout(() => {
    if (my === renderToken) render(document.getElementById('main'));
  }, 5000);
}

async function reviewView(main, cfg, s, my) {
  const data = await api.get(`/api/v1/messages?session_id=${encodeURIComponent(s.id)}&limit=1000`);
  if (my !== renderToken) return;
  const cards = data.cards;
  const confirmed = cards.filter(
    (c) => c.state === 'confirmed' && c.label_by !== 'webui-bulk' && c.lane !== 'defer',
  ).length;
  const sugg = cards.filter((c) => c.state === 'suggested' && !c.uncertain);
  const canAnalyze = confirmed >= cfg.train.min_confirmed && s.status === 'reviewing';

  const refresh = () => render(document.getElementById('main'));

  const head = h('section', { class: 'panel' },
    h('div', { class: 'panel-head' },
      h('h2', {}, `确认样本（已确认 ${confirmed} 条 / 至少需要 ${cfg.train.min_confirmed} 条）`),
      h('span', { class: 'sub' }, '拖动卡片，或点选后按 1–4 移动；Enter 同意模型建议；E 写备注。')),
    s.status === 'analyzing'
      ? h('div', { class: 'banner info' }, '分析已开始，结果在「分析」页。')
      : null,
    h('div', { class: 'row' },
      h('button', {
        class: 'btn primary',
        disabled: !canAnalyze,
        onclick: async () => {
          try {
            await api.post('/api/v1/analysis', { session_id: s.id });
            toast('分析已开始，完成后会出现在「分析」页');
            location.hash = '#/analysis';
          } catch (e) {
            toast(e.message, 'error');
          }
        },
      }, s.status === 'analyzing' ? '分析进行中…' : '开始分析'),
      sugg.length
        ? h('button', {
          class: 'btn',
          onclick: async () => {
            const ok = await modal(
              `一键同意模型建议（${sugg.length} 条）？`,
              '这些卡片会按模型的建议落成确认。它们会被标记为「批量确认」，不会作为分析样本（避免模型反复学自己）。',
              [
                { label: '取消', value: null, kind: 'ghost' },
                { label: '同意', value: 'ok', kind: 'primary' },
              ],
            );
            if (ok !== 'ok') return;
            try {
              await api.post('/api/v1/reviews/confirm-auto', { seqs: sugg.map((c) => c.seq) });
              toast('已按模型建议确认');
              await refresh();
            } catch (e) {
              toast(e.message, 'error');
            }
          },
        }, `一键同意模型建议（${sugg.length}）`)
        : null,
      h('button', { class: 'btn ghost', onclick: refresh }, '刷新')));
  main.appendChild(head);

  const box = h('div', { class: 'board-wrap' });
  main.appendChild(box);

  const move = async (card, lane) => {
    try {
      await api.post('/api/v1/reviews', { seq: card.seq, lane });
      await refresh();
    } catch (e) {
      toast(e.message, 'error');
    }
  };
  renderBoard(box, cards, {
    onMove: move,
    onAgree: (card) => move(card, card.suggested_lane || card.lane),
    onNote: async (card) => {
      const note = await promptText(
        `给 #${card.seq} 写备注`,
        '比如：这类消息整体没用，但出现「限量/秒杀」时要立刻转发',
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
    `快捷键：J/K 移动选中 · 1 立刻转发 2 日报 3 待定 4 忽略 · Enter 同意建议 · E 写备注`));
}

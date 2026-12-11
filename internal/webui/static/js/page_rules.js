// 机制：画像 + 规则库（启用/停用/删除/回放）+ 新建规则 + 规则助理。

import { api } from './api.js';
import { h, clear, toast, modal } from './dom.js';

export async function render(main) {
  const [status, rulesData] = await Promise.all([
    api.get('/api/v1/status'),
    api.get('/api/v1/rules'),
  ]);
  clear(main);

  main.appendChild(h('section', { class: 'page-head' },
    h('h1', {}, '机制'),
    h('p', { class: 'sub' },
      '这套筛选机制决定什么消息进入日报、什么消息立刻转发。规则越细越好——「通常不重要，但出现…时例外」比一刀切靠谱。')));

  // 画像
  main.appendChild(profilePanel(status.profile || '', () => render(main)));

  // 规则列表
  const list = h('div', { class: 'rule-list' });
  for (const r of rulesData.rules) list.appendChild(ruleRow(r, () => render(main)));
  if (!rulesData.rules.length) list.appendChild(h('div', { class: 'empty' }, '还没有规则。用下面的表单新建，或让助理把你的判断整理成规则。'));

  main.appendChild(h('section', { class: 'panel' },
    h('div', { class: 'panel-head' },
      h('h2', {}, `规则库（${rulesData.rules.length}）`),
      h('span', { class: 'sub' }, 'drop 命中直接忽略、keep 命中直接送模型；hint 是自然语言提示，由模型解释执行')),
    list));

  // 新建规则
  main.appendChild(newRulePanel(() => render(main)));

  // 助理
  main.appendChild(assistantPanel(() => render(main)));
}

function profilePanel(profile, refresh) {
  const text = h('textarea', {
    class: 'textarea', rows: 8,
    placeholder: '只关心：截止时间、限时优惠、免单或简单活动。不关心：广告、拉票、日常灌水。',
  });
  text.value = profile;

  const save = h('button', {
    class: 'btn primary',
    onclick: async () => {
      try {
        await api.put('/api/v1/profile', { profile: text.value });
        toast('画像已保存');
        await refresh();
      } catch (e) {
        toast(e.message, 'error');
      }
    },
  }, '保存画像');

  const clearBtn = h('button', {
    class: 'btn danger-ghost',
    onclick: async () => {
      const ok = await modal('清空生成画像？', '将删除 profile.md，并回退到 config.yaml 里的基础兴趣描述。不会删除消息和纠正记录。', [
        { label: '取消', value: null, kind: 'ghost' },
        { label: '清空', value: 'ok', kind: 'danger' },
      ]);
      if (ok !== 'ok') return;
      try {
        await api.del('/api/v1/profile');
        toast('生成画像已清空');
        await refresh();
      } catch (e) {
        toast(e.message, 'error');
      }
    },
  }, '清空生成画像');

  return h('section', { class: 'panel' },
    h('div', { class: 'panel-head' },
      h('h2', {}, '个人画像'),
      h('span', { class: 'sub' }, '可编辑 · 保存在本机 profile.md')),
    h('p', { class: 'sub' },
      '画像会随每次判定发送给你配置的模型服务（如果模型在云端，就会离开本机）。清空后回退到 config.yaml 的基础兴趣描述。'),
    text,
    h('div', { class: 'row' }, save, clearBtn));
}

function ruleRow(r, refresh) {
  const kindMap = { hint: ['提示', 'info'], drop: ['丢弃', 'danger'], keep: ['关注', 'ok'] };
  const [kindCN, kindCls] = kindMap[r.kind] || [r.kind, ''];

  const toggle = h('button', {
    class: 'btn small',
    onclick: async () => {
      try {
        await api.put(`/api/v1/rules/${encodeURIComponent(r.id)}`, { disabled: !r.disabled });
        toast(r.disabled ? '规则已启用' : '规则已停用');
        await refresh();
      } catch (e) {
        toast(e.message, 'error');
      }
    },
  }, r.disabled ? '启用' : '停用');

  const del = h('button', {
    class: 'btn small danger-ghost',
    onclick: async () => {
      const ok = await modal('删除这条规则？', `${r.title || r.pattern || ''}\n删除后立即失效。`, [
        { label: '取消', value: null, kind: 'ghost' },
        { label: '删除', value: 'ok', kind: 'danger' },
      ]);
      if (ok !== 'ok') return;
      try {
        await api.del(`/api/v1/rules/${encodeURIComponent(r.id)}`);
        toast('已删除');
        await refresh();
      } catch (e) {
        toast(e.message, 'error');
      }
    },
  }, '删除');

  const actions = h('div', { class: 'rule-actions' }, toggle);
  if (!r.disabled && (r.kind === 'drop' || r.kind === 'keep')) {
    const replayBox = h('div', { class: 'rule-replay' });
    actions.appendChild(h('button', {
      class: 'btn small ghost',
      onclick: async () => {
        try {
          const data = await api.post('/api/v1/rules/replay', { rule_ids: [r.id] });
          const res = data.results && data.results[0];
          clear(replayBox);
          if (!res) return;
          if (!res.replayable) {
            replayBox.appendChild(h('div', {}, (res.warnings || []).join('；')));
          } else {
            replayBox.appendChild(h('div', {},
              `命中 ${res.hits} 条（负 ${res.hit_negative} / 正 ${res.hit_positive}）· ` +
              `精确率 ${pct(res.precision)} · 覆盖率 ${pct(res.coverage)}`));
            for (const w of res.warnings || []) {
              replayBox.appendChild(h('div', { class: 'warn-text' }, w));
            }
          }
        } catch (e) {
          toast(e.message, 'error');
        }
      },
    }, '回放'));
    actions.appendChild(replayBox);
  }
  actions.appendChild(del);

  return h('div', { class: `rule${r.disabled ? ' disabled' : ''}` },
    h('div', { class: 'rule-top' },
      h('span', { class: `chip ${kindCls}` }, kindCN),
      h('span', { class: 'rule-title' }, r.title || r.pattern || '（未命名）'),
      r.disabled ? h('span', { class: 'chip muted' }, '停用中') : null,
      r.source ? h('span', { class: 'chip' }, sourceCN(r.source)) : null,
      r.invalid ? h('span', { class: 'chip danger' }, '正则无效') : null),
    h('div', { class: 'rule-body' },
      r.description ? h('p', {}, r.description) : null,
      r.condition ? h('p', {}, `条件：${r.condition}`) : null,
      r.exception ? h('p', {}, `例外：${r.exception}`) : null,
      r.pattern ? h('p', {}, '正则：', h('code', {}, r.pattern)) : null),
    actions);
}

function sourceCN(src) {
  const map = {
    config: '配置文件', command: '群命令', analysis: '分析生成', webui: '手动创建',
    assistant: '助理整理', legacy: '旧版',
  };
  return map[src] || src;
}

function pct(v) {
  if (typeof v !== 'number' || Number.isNaN(v)) return '—';
  return `${Math.round(v * 100)}%`;
}

function newRulePanel(refresh) {
  const kind = h('select', { class: 'select' },
    h('option', { value: 'hint', selected: true }, '提示（自然语言条件规则，优先用这种）'),
    h('option', { value: 'drop' }, '丢弃（正则命中直接忽略）'),
    h('option', { value: 'keep' }, '关注（正则命中直接送模型）'));
  const title = h('input', { class: 'input', placeholder: '标题，例如「秒杀里的好东西」' });
  const desc = h('input', { class: 'input', placeholder: '规则描述' });
  const condition = h('input', { class: 'input', placeholder: '触发条件，例如：出现「限量」「秒杀」' });
  const exception = h('input', { class: 'input', placeholder: '例外情况，例如：纯广告刷屏除外' });
  const pattern = h('input', { class: 'input', placeholder: 'Go 正则，例如：限量|秒杀' });
  const patternField = h('div', { class: 'field' }, h('label', {}, '正则（drop / keep 必填）'), pattern);
  patternField.hidden = true;
  kind.addEventListener('change', () => {
    patternField.hidden = kind.value === 'hint';
  });

  return h('section', { class: 'panel' },
    h('h2', {}, '新建规则'),
    h('div', { class: 'grid-2' },
      h('div', { class: 'field' }, h('label', {}, '类型'), kind),
      h('div', { class: 'field' }, h('label', {}, '标题'), title)),
    h('div', { class: 'field' }, h('label', {}, '描述'), desc),
    h('div', { class: 'grid-2' },
      h('div', { class: 'field' }, h('label', {}, '触发条件'), condition),
      h('div', { class: 'field' }, h('label', {}, '例外情况'), exception)),
    patternField,
    h('div', { class: 'row' },
      h('button', {
        class: 'btn primary',
        onclick: async () => {
          try {
            await api.post('/api/v1/rules', {
              kind: kind.value,
              title: title.value,
              description: desc.value,
              condition: condition.value,
              exception: exception.value,
              pattern: pattern.value,
            });
            toast('规则已创建并启用');
            await refresh();
          } catch (e) {
            toast(e.message, 'error');
          }
        },
      }, '创建并启用')));
}

function assistantPanel(refresh) {
  const ta = h('textarea', {
    class: 'textarea',
    rows: 4,
    placeholder: '把复杂的情况讲清楚。例如：\n「淘宝客的群我基本不看，但里面出现『内部价』『返利』并带链接时，我会看一眼是不是自己要买的东西；纯口令和盖楼直接忽略。」',
  });
  const result = h('div', {});
  return h('section', { class: 'panel' },
    h('div', { class: 'panel-head' },
      h('h2', {}, '规则助理'),
      h('span', { class: 'sub' }, '把说不清的情况写成自然语言，模型整理成规则提案（只保存为停用草稿，不会自动生效）')),
    ta,
    h('div', { class: 'row' },
      h('button', {
        class: 'btn primary',
        onclick: async () => {
          clear(result);
          try {
            const data = await api.post('/api/v1/assistant/draft', { explanation: ta.value });
            if (data.reply) result.appendChild(h('div', { class: 'assistant-reply' }, data.reply));
            for (const p of data.proposals || []) {
              const kindMap = { hint: ['提示', 'info'], drop: ['丢弃', 'danger'], keep: ['关注', 'ok'] };
              const [kindCN, kindCls] = kindMap[p.kind] || [p.kind, ''];
              result.appendChild(h('div', { class: 'draft-rule' },
                h('div', { class: 'rule-top' },
                  h('span', { class: `chip ${kindCls}` }, kindCN),
                  h('span', { class: 'rule-title' }, p.title || p.pattern || ''),
                  h('span', { class: 'chip muted' }, '停用草稿')),
                h('div', { class: 'rule-body' },
                  p.description ? h('p', {}, p.description) : null,
                  p.condition ? h('p', {}, `条件：${p.condition}`) : null,
                  p.exception ? h('p', {}, `例外：${p.exception}`) : null,
                  p.pattern ? h('p', {}, '正则：', h('code', {}, p.pattern)) : null)));
            }
            if (data.disclaimer) result.appendChild(h('p', { class: 'sub' }, data.disclaimer));
          } catch (e) {
            toast(e.message, 'error');
          }
        },
      }, '整理成规则')),
    result);
}

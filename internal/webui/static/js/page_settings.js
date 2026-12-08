// 设置：监控群/目标群/演练开关/采样参数/令牌重置。

import { api } from './api.js';
import { h, clear, toast, modal } from './dom.js';

export async function render(main) {
  const cfg = await api.get('/api/v1/config');
  clear(main);

  main.appendChild(h('section', { class: 'page-head' },
    h('h1', {}, '设置'),
    h('p', { class: 'sub' }, '这里保存的修改写入 config.overrides.yaml（覆盖 config.yaml），重启 qunshao 后生效。')));

  const allow = h('textarea', { class: 'textarea', rows: 4 });
  allow.value = (cfg.allow_groups || []).join('\n');
  const sink = h('input', { class: 'input', value: cfg.sink_group });
  const dry = h('input', { type: 'checkbox', checked: cfg.dry_run });
  const perHour = h('input', { class: 'input', type: 'number', min: '1', max: '1000', value: String(cfg.max_per_hour) });
  const dailyCap = h('input', { class: 'input', type: 'number', min: '1', max: '5000', value: String(cfg.daily_cap) });

  const groupPicker = h('div', { class: 'groups-picker' });
  const pickerBox = h('div', {});

  const monitorPanel = h('section', { class: 'panel' },
    h('h2', {}, '监控群与转发目标'),
    h('p', { class: 'sub' }, '群哨只监控这些群的群聊消息，且只会转发到唯一一个目标群。'),
    h('div', { class: 'field' }, h('label', {}, '监控群列表（每行一个群号）'), allow),
    pickerBox,
    h('div', { class: 'row' },
      h('button', {
        class: 'btn ghost',
        onclick: async () => {
          clear(groupPicker);
          pickerBox.appendChild(groupPicker);
          try {
            const data = await api.get('/api/v1/groups');
            if (data.available_error) {
              groupPicker.appendChild(h('span', { class: 'sub' }, data.available_error));
              return;
            }
            if (!data.available || !data.available.length) {
              groupPicker.appendChild(h('span', { class: 'sub' }, '（没有可展示的群）'));
              return;
            }
            for (const g of data.available) {
              groupPicker.appendChild(h('label', { class: 'check' },
                h('input', {
                  type: 'checkbox',
                  checked: (cfg.allow_groups || []).includes(g.id),
                  onchange: (e) => {
                    const lines = allow.value.split('\n').map((s) => s.trim()).filter(Boolean);
                    const set = new Set(lines);
                    if (e.target.checked) set.add(g.id);
                    else set.delete(g.id);
                    allow.value = [...set].join('\n');
                  },
                }),
                `${g.name || '（无名）'} · ${g.id}`));
            }
          } catch (e) {
            groupPicker.appendChild(h('span', { class: 'sub' }, e.message));
          }
        },
      }, '从协议端拉取账号所在群')),
    h('div', { class: 'field' }, h('label', {}, '唯一目标群号'), sink),
    h('label', { class: 'check' }, dry, '演练模式（dry_run）：判定只记录，不真正发到目标群'),
    h('div', { class: 'grid-2' },
      h('div', { class: 'field' }, h('label', {}, '每小时转发上限'), perHour),
      h('div', { class: 'field' }, h('label', {}, '每日转发上限'), dailyCap)));

  const tCount = h('input', { class: 'input', type: 'number', min: '10', value: String(cfg.train.target_count) });
  const tHours = h('input', { class: 'input', type: 'number', min: '1', value: String(cfg.train.target_hours) });
  const tMax = h('input', { class: 'input', type: 'number', min: '10', value: String(cfg.train.max_count) });
  const tMin = h('input', { class: 'input', type: 'number', min: '1', value: String(cfg.train.min_confirmed) });

  const trainPanel = h('section', { class: 'panel' },
    h('h2', {}, '采样参数'),
    h('div', { class: 'grid-2' },
      h('div', { class: 'field' }, h('label', {}, '默认采样条数'), tCount),
      h('div', { class: 'field' }, h('label', {}, '默认采样时长（小时）'), tHours),
      h('div', { class: 'field' }, h('label', {}, '条数硬上限'), tMax),
      h('div', { class: 'field' }, h('label', {}, '进入分析所需最少确认数'), tMin)));

  const llmPanel = h('section', { class: 'panel' },
    h('h2', {}, '模型'),
    h('p', { class: 'sub' },
      `provider：${cfg.llm.provider} · 模型：${cfg.llm.model || '（未设置）'} · API Key：${cfg.llm.has_key ? '已配置' : '未配置'}`),
    h('p', { class: 'sub' }, '模型相关配置请编辑 config.yaml（或设置 QUNSHAO_LLM_API_KEY 环境变量）；面板不展示密钥。'));

  const noticeBox = h('div', {});

  const saveBtn = h('button', {
    class: 'btn primary',
    onclick: async () => {
      clear(noticeBox);
      const allowGroups = allow.value.split('\n').map((s) => s.trim()).filter(Boolean);
      const body = {
        allow_groups: allowGroups,
        sink_group: sink.value.trim(),
        dry_run: dry.checked,
        max_per_hour: Number(perHour.value) || undefined,
        daily_cap: Number(dailyCap.value) || undefined,
        train_target_count: Number(tCount.value) || undefined,
        train_target_hours: Number(tHours.value) || undefined,
        train_max_count: Number(tMax.value) || undefined,
        train_min_confirmed: Number(tMin.value) || undefined,
      };
      const send = async (extra) => {
        try {
          const res = await api.post('/api/v1/config', { ...body, ...extra });
          if (res.notice) noticeBox.appendChild(h('div', { class: 'banner warn' }, res.notice));
          noticeBox.appendChild(h('div', { class: 'banner ok' }, '已保存到 config.overrides.yaml，重启 qunshao 后生效。'));
          toast('设置已保存');
        } catch (e) {
          if (e.status === 400 && /二次确认/.test(e.message)) {
            const what = /目标群/.test(e.message) ? '更换唯一目标群' : '关闭演练模式';
            const ok = await modal(`确认${what}？`, e.message, [
              { label: '取消', value: null, kind: 'ghost' },
              { label: '确认', value: 'ok', kind: 'danger' },
            ]);
            if (ok === 'ok') {
              await send(/目标群/.test(e.message) ? { confirm_sink_change: true } : { confirm_disable_dry_run: true });
            }
            return;
          }
          noticeBox.appendChild(h('div', { class: 'banner error' }, e.message));
        }
      };
      await send({});
    },
  }, '保存设置');

  main.appendChild(monitorPanel);
  main.appendChild(trainPanel);
  main.appendChild(llmPanel);
  main.appendChild(h('section', { class: 'panel' }, h('div', { class: 'row' }, saveBtn), noticeBox));

  // 安全区
  const dangerPanel = h('section', { class: 'panel danger-zone' },
    h('h2', {}, '安全'),
    h('p', { class: 'sub' },
      '登录令牌在数据目录的 webui_token 文件里。重置后旧令牌与所有登录会话立即失效。'),
    h('div', { class: 'row' },
      h('button', {
        class: 'btn danger-ghost',
        onclick: async () => {
          const ok = await modal('重置登录令牌？', '旧令牌和所有已登录设备会立即被踢出。新令牌只显示这一次。', [
            { label: '取消', value: null, kind: 'ghost' },
            { label: '重置', value: 'ok', kind: 'danger' },
          ]);
          if (ok !== 'ok') return;
          try {
            const res = await api.post('/api/v1/config/token-reset');
            clear(main);
            main.appendChild(h('div', { class: 'panel' },
              h('h2', {}, '新的登录令牌'),
              h('p', { class: 'sub' }, '请立即保存。之后用它在登录页登录。'),
              h('div', { class: 'token-box' }, res.token),
              h('div', { class: 'row' },
                h('button', {
                  class: 'btn primary',
                  onclick: () => location.reload(),
                }, '已保存，重新登录'))));
          } catch (e) {
            toast(e.message, 'error');
          }
        },
      }, '重置登录令牌'),
      h('button', {
        class: 'btn ghost',
        onclick: async () => {
          try {
            await api.post('/api/v1/auth/logout');
          } finally {
            location.reload();
          }
        },
      }, '退出登录')));
  main.appendChild(dangerPanel);
}

// 外壳：登录、导航、路由、状态条。

import { api, ApiError } from './api.js';
import { h, clear } from './dom.js';
import * as pageBoard from './page_board.js';
import * as pageTrain from './page_train.js';
import * as pageAnalysis from './page_analysis.js';
import * as pageRules from './page_rules.js';
import * as pageSettings from './page_settings.js';

const routes = [
  { key: 'board', name: '看板', mod: pageBoard },
  { key: 'train', name: '采样', mod: pageTrain },
  { key: 'analysis', name: '分析', mod: pageAnalysis },
  { key: 'rules', name: '机制', mod: pageRules },
  { key: 'settings', name: '设置', mod: pageSettings },
];

const main = document.getElementById('main');
const topbar = document.getElementById('topbar');
const nav = document.getElementById('nav');
const statusline = document.getElementById('statusline');

let shellReady = false;
let statusTimer = null;

function renderLogin(message) {
  topbar.hidden = true;
  clear(main);
  const input = h('input', {
    class: 'input',
    type: 'password',
    placeholder: '粘贴登录令牌（数据目录 webui_token 文件）',
    autocomplete: 'current-password',
  });
  const err = h('p', { class: 'form-error' }, message || '');
  const submit = async () => {
    err.textContent = '';
    try {
      await api.post('/api/v1/auth/login', { token: input.value.trim() });
    } catch (e) {
      err.textContent = e.message;
      return;
    }
    await boot();
  };
  input.addEventListener('keydown', (e) => {
    if (e.key === 'Enter') submit();
  });
  main.appendChild(h('div', { class: 'login-wrap' },
    h('div', { class: 'login-card' },
      h('div', { class: 'login-brand' }, '群哨'),
      h('p', { class: 'login-sub' }, '本地面板：管理监控群、采样训练与筛选规则。它没有任何发送消息的入口。'),
      input,
      err,
      h('button', { class: 'btn primary wide', onclick: submit }, '登录'))));
  input.focus();
}

function renderShell() {
  topbar.hidden = false;
  clear(nav);
  for (const r of routes) {
    nav.appendChild(h('a', { href: `#/${r.key}`, dataset: { key: r.key }, class: 'nav-item' }, r.name));
  }
}

async function pollStatus() {
  try {
    const st = await api.get('/api/v1/status');
    clear(statusline);
    statusline.appendChild(h('span', { class: `dot ${st.source_connected ? 'ok' : 'off'}` }));
    statusline.appendChild(h('span', {}, st.source_connected ? '消息引擎在线' : '消息引擎离线'));
    if (st.dry_run) statusline.appendChild(h('span', { class: 'chip warn' }, '演练中'));
    if (st.pending > 0) statusline.appendChild(h('span', { class: 'chip info' }, `待定 ${st.pending}`));
  } catch {
    // 状态条失败不打扰主流程
  }
}

async function route() {
  if (!shellReady) return;
  const m = location.hash.match(/^#\/([a-z]+)/);
  let key = m && routes.some((r) => r.key === m[1]) ? m[1] : 'board';
  if (key === 'today') key = 'board'; // 旧书签兼容
  for (const el of nav.querySelectorAll('.nav-item')) {
    el.classList.toggle('active', el.dataset.key === key);
  }
  clear(main);
  const mod = routes.find((r) => r.key === key).mod;
  try {
    await mod.render(main);
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) {
      renderLogin();
      return;
    }
    clear(main);
    main.appendChild(h('div', { class: 'banner error' }, `页面加载失败：${e.message}`));
  }
}

async function boot() {
  // qunshao webui 会打印带 #token=… 的地址，一打开就自动登录
  const tm = location.hash.match(/^#token=(.+)$/);
  if (tm) {
    history.replaceState(null, '', location.pathname + location.search + '#/board');
    try {
      await api.post('/api/v1/auth/login', { token: decodeURIComponent(tm[1]) });
    } catch {
      // 落到登录页手动输入
    }
  }
  try {
    await api.get('/api/v1/auth/session');
  } catch {
    shellReady = false;
    renderLogin();
    return;
  }
  shellReady = true;
  renderShell();
  pollStatus();
  if (!statusTimer) statusTimer = setInterval(pollStatus, 15000);
  await route();
}

window.addEventListener('qs:unauthorized', () => {
  shellReady = false;
  renderLogin('登录已过期，请重新输入令牌');
});
window.addEventListener('hashchange', route);
boot();

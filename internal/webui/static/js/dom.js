// DOM 工具：一切文本走 textContent / TextNode，绝不拼 innerHTML。

export function h(tag, attrs = {}, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k === 'class') el.className = v;
    else if (k === 'dataset') Object.assign(el.dataset, v);
    else if (k === 'value') el.value = v;
    else if (k === 'checked' || k === 'disabled' || k === 'draggable' || k === 'selected') el[k] = Boolean(v);
    else if (k === 'htmlFor') el.htmlFor = v;
    else if (k.startsWith('on') && typeof v === 'function') el.addEventListener(k.slice(2).toLowerCase(), v);
    else el.setAttribute(k, v);
  }
  appendChildren(el, children);
  return el;
}

function appendChildren(el, children) {
  for (const c of children) {
    if (c === null || c === undefined || c === false) continue;
    if (Array.isArray(c)) appendChildren(el, c);
    else if (c instanceof Node) el.appendChild(c);
    else el.appendChild(document.createTextNode(String(c)));
  }
}

export function clear(el) {
  while (el.firstChild) el.removeChild(el.firstChild);
}

export function fmtTime(ts) {
  if (!ts) return '';
  const d = new Date(ts * 1000);
  const p = (n) => String(n).padStart(2, '0');
  return `${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
}

export function toast(message, kind = 'info') {
  let box = document.getElementById('toasts');
  if (!box) {
    box = h('div', { id: 'toasts', class: 'toasts' });
    document.body.appendChild(box);
  }
  const item = h('div', { class: `toast ${kind}` }, message);
  box.appendChild(item);
  setTimeout(() => item.classList.add('out'), 3200);
  setTimeout(() => item.remove(), 3800);
}

export function modal(title, body, actions) {
  return new Promise((resolve) => {
    const onKey = (e) => {
      if (e.key === 'Escape') close(null);
    };
    const close = (val) => {
      backdrop.remove();
      document.removeEventListener('keydown', onKey);
      resolve(val);
    };
    const footer = h('div', { class: 'modal-actions' });
    for (const a of actions) {
      footer.appendChild(h('button', { class: `btn ${a.kind || ''}`, onclick: () => close(a.value) }, a.label));
    }
    const card = h('div', { class: 'modal-card', role: 'dialog', 'aria-modal': 'true' },
      h('h3', { class: 'modal-title' }, title),
      h('div', { class: 'modal-body' }, body),
      footer);
    const backdrop = h('div', {
      class: 'modal-backdrop',
      onclick: (e) => {
        if (e.target === backdrop) close(null);
      },
    }, card);
    document.addEventListener('keydown', onKey);
    document.body.appendChild(backdrop);
  });
}

export function promptText(title, placeholder, initial = '') {
  const input = h('textarea', { class: 'textarea', rows: 4, placeholder });
  input.value = initial;
  return modal(title, input, [
    { label: '取消', value: null, kind: 'ghost' },
    { label: '保存', value: 'ok', kind: 'primary' },
  ]).then((v) => (v === 'ok' ? input.value.trim() : null));
}

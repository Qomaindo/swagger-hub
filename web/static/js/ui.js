// DOM helpers shared by every page. API data only ever goes in through textContent and
// attributes, never innerHTML.

/**
 * attrs: class, text, dataset, style (object), on<Event> handlers, boolean attributes and plain
 * attributes. children: nodes, strings, arrays or null.
 */
export function el(tag, attrs = {}, children = []) {
  const node = document.createElement(tag);
  for (const [key, value] of Object.entries(attrs || {})) {
    if (value === undefined || value === null || value === false) continue;
    if (key === 'class') node.className = value;
    else if (key === 'text') node.textContent = value;
    else if (key === 'dataset') Object.assign(node.dataset, value);
    else if (key === 'style') Object.assign(node.style, value);
    else if (key.startsWith('on') && typeof value === 'function') node.addEventListener(key.slice(2).toLowerCase(), value);
    else if (value === true) node.setAttribute(key, '');
    else node.setAttribute(key, String(value));
  }
  append(node, children);
  return node;
}

function append(node, children) {
  if (children === undefined || children === null || children === false) return;
  if (Array.isArray(children)) {
    children.forEach((c) => append(node, c));
  } else if (children instanceof Node) {
    node.appendChild(children);
  } else {
    node.appendChild(document.createTextNode(String(children)));
  }
}

export function replaceChildren(node, children = []) {
  node.replaceChildren();
  append(node, children);
  return node;
}

export function icon(name, cls = '') {
  return el('span', { class: ('material-symbols-outlined ' + cls).trim(), 'aria-hidden': 'true', text: name });
}

export const FORMAT_LABELS = { postman: 'Postman', openapi: 'OpenAPI 3', swagger2: 'Swagger 2.0' };

const KNOWN_METHODS = ['get', 'post', 'put', 'patch', 'delete', 'head', 'options'];

export function methodClass(method) {
  const m = String(method || '').toLowerCase();
  return 'm-' + (KNOWN_METHODS.includes(m) ? m : 'other');
}

export function methodBadge(method, extra = '') {
  return el('span', { class: `badge-method ${methodClass(method)} ${extra}`.trim(), text: String(method || '').toUpperCase() });
}

// "GET 3  POST 2 ..." in the canonical method order.
export function methodPills(counts = {}) {
  const order = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE'];
  const keys = [...order.filter((m) => counts[m]), ...Object.keys(counts).filter((m) => !order.includes(m) && counts[m])];
  return keys.map((m) => el('span', { class: `badge-method ${methodClass(m)} min-w-0`, text: `${m} ${counts[m]}` }));
}

const RTF = typeof Intl !== 'undefined' && Intl.RelativeTimeFormat ? new Intl.RelativeTimeFormat('en', { numeric: 'auto' }) : null;

// "5 minutes ago", "yesterday". Anything older than a week shows the date.
export function timeAgo(ts) {
  const date = ts instanceof Date ? ts : new Date(ts);
  if (Number.isNaN(date.getTime())) return '';
  const seconds = Math.round((date.getTime() - Date.now()) / 1000);
  const abs = Math.abs(seconds);
  if (abs < 45) return 'just now';
  const units = [
    ['minute', 60],
    ['hour', 3600],
    ['day', 86400],
  ];
  if (abs < 7 * 86400 && RTF) {
    let unit = 'minute';
    let size = 60;
    for (const [u, s] of units) if (abs >= s) [unit, size] = [u, s];
    return RTF.format(Math.round(seconds / size), unit);
  }
  return formatDate(date);
}

export function formatDate(ts) {
  const date = ts instanceof Date ? ts : new Date(ts);
  if (Number.isNaN(date.getTime())) return '';
  return date.toLocaleDateString(undefined, { year: 'numeric', month: 'short', day: 'numeric' });
}

export function formatBytes(n) {
  if (!Number.isFinite(n)) return '';
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

export function initials(name = '') {
  const letters = String(name)
    .split(/\s+/)
    .filter(Boolean)
    .map((w) => w[0])
    .filter((c) => /\p{L}/u.test(c));
  return (letters.slice(0, 2).join('') || '?').toUpperCase();
}

// The user's picture, or their initials on the Aurora gradient.
export function avatar(user, size = 'h-8 w-8') {
  if (user && user.avatar_url) {
    return el('img', { src: user.avatar_url, alt: '', class: `${size} shrink-0 rounded-full object-cover` });
  }
  return el('span', {
    class: `${size} grid shrink-0 place-items-center rounded-full bg-aurora-line text-label-md font-semibold text-white`,
    'aria-hidden': 'true',
    text: initials(user && user.name),
  });
}

export function debounce(fn, ms = 250) {
  let timer;
  const wrapped = (...args) => {
    clearTimeout(timer);
    timer = setTimeout(() => fn(...args), ms);
  };
  wrapped.cancel = () => clearTimeout(timer);
  return wrapped;
}

// Toasts

const TOAST_ICONS = { success: ['check_circle', 'text-emerald-600'], error: ['error', 'text-rose-600'], info: ['info', 'text-indigo-600'] };

// type: success, error or info.
export function toast(type, message, { timeout } = {}) {
  let host = document.getElementById('toasts');
  if (!host) {
    host = el('div', { id: 'toasts', class: 'pointer-events-none fixed bottom-4 right-4 z-[60] flex flex-col items-end gap-2', 'aria-live': 'polite' });
    document.body.appendChild(host);
  }
  const [iconName, iconClass] = TOAST_ICONS[type] || TOAST_ICONS.info;
  const close = () => {
    node.classList.add('opacity-0', 'transition-opacity');
    setTimeout(() => node.remove(), 150);
  };
  const node = el('div', { class: `toast toast-${TOAST_ICONS[type] ? type : 'info'}`, role: type === 'error' ? 'alert' : 'status' }, [
    icon(iconName, `${iconClass} mt-px`),
    el('p', { class: 'min-w-0 flex-1 break-words text-ink', text: message }),
    el('button', { type: 'button', class: 'text-slate-400 hover:text-ink', 'aria-label': 'Dismiss', onclick: close }, icon('close', 'text-[16px]')),
  ]);
  host.appendChild(node);
  setTimeout(close, timeout || (type === 'error' ? 7000 : 4000));
  return close;
}

// Queues a toast for the next page load (shell.js shows it), for messages sent before navigating.
export function flash(type, message) {
  try {
    sessionStorage.setItem('sh.flash', JSON.stringify({ type, message }));
  } catch {
    // Storage may be unavailable (private mode); the message is simply not shown.
  }
}

export function showFlash() {
  try {
    const raw = sessionStorage.getItem('sh.flash');
    if (!raw) return;
    sessionStorage.removeItem('sh.flash');
    const { type, message } = JSON.parse(raw);
    if (message) toast(type, message);
  } catch {
    // ignore malformed entries
  }
}

export function toastError(err, fallback = 'Something went wrong.') {
  if (err && err.name === 'AbortError') return;
  toast('error', (err && err.message) || fallback);
}

// Clipboard

export async function copy(text, message = 'Copied to clipboard') {
  try {
    await navigator.clipboard.writeText(text);
  } catch {
    const area = el('textarea', { class: 'fixed -left-[9999px] top-0', readonly: true });
    area.value = text;
    document.body.appendChild(area);
    area.select();
    document.execCommand('copy');
    area.remove();
  }
  if (message) toast('success', message);
}

// Modals

const FOCUSABLE = 'a[href], button:not([disabled]), input:not([disabled]):not([type=hidden]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';
const openStack = [];

// root is a [hidden] overlay. Esc and [data-close] elements close it, Tab stays inside, and focus
// returns to the opener. Returns close(). onClose runs once after closing.
export function openModal(root, { onClose, initialFocus } = {}) {
  const opener = document.activeElement;
  root.hidden = false;
  document.documentElement.classList.add('overflow-hidden');
  let closed = false;

  const close = () => {
    if (closed) return;
    closed = true;
    root.hidden = true;
    root.removeEventListener('keydown', onKey);
    root.removeEventListener('click', onClick);
    const i = openStack.indexOf(close);
    if (i >= 0) openStack.splice(i, 1);
    if (!openStack.length) document.documentElement.classList.remove('overflow-hidden');
    if (opener && typeof opener.focus === 'function') opener.focus();
    if (onClose) onClose();
  };
  const onKey = (e) => {
    if (e.key === 'Escape' && openStack[openStack.length - 1] === close) {
      e.stopPropagation();
      close();
    } else if (e.key === 'Tab') {
      const items = [...root.querySelectorAll(FOCUSABLE)].filter((n) => n.offsetParent !== null);
      if (!items.length) return;
      const first = items[0];
      const last = items[items.length - 1];
      if (e.shiftKey && document.activeElement === first) {
        e.preventDefault();
        last.focus();
      } else if (!e.shiftKey && document.activeElement === last) {
        e.preventDefault();
        first.focus();
      }
    }
  };
  const onClick = (e) => {
    if (e.target.closest('[data-close]')) close();
  };
  root.addEventListener('keydown', onKey);
  root.addEventListener('click', onClick);
  openStack.push(close);

  const target = initialFocus || root.querySelector('[autofocus]') || root.querySelector(FOCUSABLE);
  if (target) setTimeout(() => target.focus(), 0);
  return close;
}

// Resolves true when confirmed.
export function confirmDialog({ title = 'Are you sure?', message = '', confirmText = 'Confirm', danger = false } = {}) {
  return new Promise((resolve) => {
    let result = false;
    const confirmBtn = el('button', {
      type: 'button',
      class: `btn ${danger ? 'btn-danger' : 'btn-primary'}`,
      text: confirmText,
      onclick: () => {
        result = true;
        close();
      },
    });
    const root = el('div', { class: 'fixed inset-0 z-[55]', hidden: true }, [
      el('div', { class: 'modal-backdrop', dataset: { close: '' } }),
      el('div', { class: 'relative flex min-h-full items-center justify-center p-4' }, [
        el('div', { class: 'modal-panel max-w-md p-6', role: 'alertdialog', 'aria-modal': 'true', 'aria-labelledby': 'confirm-title', 'aria-describedby': 'confirm-msg' }, [
          el('div', { class: 'flex items-start gap-3' }, [
            el('span', { class: `grid h-9 w-9 shrink-0 place-items-center rounded-full ${danger ? 'bg-rose-50 text-rose-600' : 'bg-indigo-50 text-indigo-600'}` }, icon(danger ? 'warning' : 'help')),
            el('div', { class: 'min-w-0' }, [
              el('h2', { id: 'confirm-title', class: 'text-headline-sm text-ink', text: title }),
              message ? el('p', { id: 'confirm-msg', class: 'mt-1 text-body-md text-slate-600', text: message }) : null,
            ]),
          ]),
          el('div', { class: 'mt-6 flex justify-end gap-2' }, [el('button', { type: 'button', class: 'btn btn-secondary', dataset: { close: '' }, text: 'Cancel' }), confirmBtn]),
        ]),
      ]),
    ]);
    document.body.appendChild(root);
    const close = openModal(root, {
      initialFocus: confirmBtn,
      onClose: () => {
        root.remove();
        resolve(result);
      },
    });
  });
}

// Forms

// Server field errors go next to [data-error-for] elements, and the inputs are marked.
export function setFieldErrors(container, fields = {}) {
  clearFieldErrors(container);
  let first = null;
  for (const [name, message] of Object.entries(fields)) {
    const slot = container.querySelector(`[data-error-for="${CSS.escape(name)}"]`);
    if (slot) {
      slot.textContent = message;
      slot.hidden = false;
    }
    const input = container.querySelector(`[name="${CSS.escape(name)}"]`);
    if (input) {
      input.classList.add('is-invalid');
      input.setAttribute('aria-invalid', 'true');
      first = first || input;
    }
  }
  if (first) first.focus();
  return Object.keys(fields).length > 0;
}

export function clearFieldErrors(container) {
  container.querySelectorAll('[data-error-for]').forEach((n) => {
    n.textContent = '';
    n.hidden = true;
  });
  container.querySelectorAll('.is-invalid').forEach((n) => {
    n.classList.remove('is-invalid');
    n.removeAttribute('aria-invalid');
  });
}

// Returns a function that restores the button.
export function setBusy(button, label = 'Working…') {
  const labelNode = button.querySelector('[data-label]') || button;
  const iconNode = button.querySelector('[data-icon]');
  const previous = { label: labelNode.textContent, icon: iconNode && iconNode.textContent, disabled: button.disabled };
  button.disabled = true;
  button.setAttribute('aria-busy', 'true');
  labelNode.textContent = label;
  if (iconNode) {
    iconNode.textContent = 'progress_activity';
    iconNode.classList.add('animate-spin');
  }
  return () => {
    button.disabled = previous.disabled;
    button.removeAttribute('aria-busy');
    labelNode.textContent = previous.label;
    if (iconNode) {
      iconNode.textContent = previous.icon;
      iconNode.classList.remove('animate-spin');
    }
  };
}

// Key/value editor

/**
 * Rows of {key, value[, secret][, enabled]}, for environment variables and default headers.
 * opts: keyLabel, valueLabel, keyPlaceholder, valuePlaceholder, secret (show a secret toggle),
 * enabled (show an enable switch), readOnly, mask (the server's secret mask), name (field-error
 * prefix, e.g. "variables"), rowName, emptyText, keyWidth (class), copy (copy-{{key}} button),
 * preview(value) returning a Node or null to show under the value, onChange(rows), and
 * onReveal(), an optional async callback for the reveal button that returns plain rows.
 * Returns { element, getRows(), setRows(rows), setErrors(fields) }.
 */
export function kvEditor(rows = [], opts = {}) {
  const o = { keyLabel: 'Key', valueLabel: 'Value', keyPlaceholder: 'name', valuePlaceholder: 'value', ...opts };
  let state = rows.map((r) => ({ ...r }));
  const body = el('tbody');
  const addBtn = o.readOnly
    ? null
    : el('button', { type: 'button', class: 'btn btn-ghost btn-sm mt-2', onclick: () => addRow() }, [icon('add'), `Add ${o.rowName || 'row'}`]);

  const head = el('tr', {}, [
    o.enabled ? el('th', { class: 'w-12', text: 'On' }) : null,
    el('th', { class: o.keyWidth || 'w-[38%]', text: o.keyLabel }),
    el('th', { text: o.valueLabel }),
    o.secret ? el('th', { class: 'w-20 text-center', text: 'Secret' }) : null,
    o.readOnly ? null : el('th', { class: 'w-12' }, el('span', { class: 'sr-only', text: 'Actions' })),
  ]);
  const table = el('div', { class: 'table-wrap' }, el('table', { class: 'table-base' }, [el('thead', {}, head), body]));
  const element = el('div', {}, [table, addBtn]);

  const changed = () => o.onChange && o.onChange(getRows());

  function render() {
    body.replaceChildren();
    if (!state.length) {
      const cols = 2 + (o.enabled ? 1 : 0) + (o.secret ? 1 : 0) + (o.readOnly ? 0 : 1);
      body.appendChild(el('tr', {}, el('td', { colspan: cols, class: 'py-6 text-center text-body-sm text-slate-500', text: o.emptyText || 'Nothing here yet.' })));
      return;
    }
    state.forEach((row, i) => body.appendChild(renderRow(row, i)));
  }

  function renderRow(row, i) {
    const keyInput = el('input', {
      class: 'input input-mono h-8',
      name: `${o.name || 'rows'}.${i}.key`,
      value: row.key || '',
      placeholder: o.keyPlaceholder,
      'aria-label': `${o.keyLabel} ${i + 1}`,
      readonly: o.readOnly,
      spellcheck: 'false',
      autocomplete: 'off',
      oninput: (e) => {
        row.key = e.target.value;
        changed();
      },
    });
    const isMasked = row.secret && o.mask && row.value === o.mask;
    const valueInput = el('input', {
      class: 'input input-mono h-8',
      name: `${o.name || 'rows'}.${i}.value`,
      type: row.secret && !row.revealed ? 'password' : 'text',
      value: row.value || '',
      placeholder: o.valuePlaceholder,
      'aria-label': `${o.valueLabel} ${i + 1}`,
      readonly: o.readOnly,
      spellcheck: 'false',
      autocomplete: 'off',
      onfocus: (e) => {
        // Editing a masked secret starts from empty; leaving it untouched keeps the stored value.
        if (isMasked && e.target.value === o.mask && !o.readOnly) e.target.select();
      },
      oninput: (e) => {
        row.value = e.target.value;
        renderPreview();
        changed();
      },
    });
    // Optional line under the value, e.g. {{var}} highlighting for header values.
    const previewNode = o.preview ? el('div', { class: 'mt-1 truncate font-mono text-code-sm text-slate-500', hidden: true }) : null;
    function renderPreview() {
      if (!previewNode) return;
      const content = o.preview(row.value || '');
      previewNode.replaceChildren(content || '');
      previewNode.hidden = !content;
    }
    renderPreview();
    const errKey = el('p', { class: 'field-error', hidden: true, dataset: { errorFor: keyInput.name } });
    const errValue = el('p', { class: 'field-error', hidden: true, dataset: { errorFor: valueInput.name } });

    return el('tr', {}, [
      o.enabled
        ? el(
            'td',
            {},
            el('input', {
              type: 'checkbox',
              class: 'switch',
              checked: row.enabled !== false,
              disabled: o.readOnly,
              'aria-label': `Enable ${row.key || 'row ' + (i + 1)}`,
              onchange: (e) => {
                row.enabled = e.target.checked;
                changed();
              },
            }),
          )
        : null,
      el('td', {}, [keyInput, errKey]),
      el('td', {}, [
        el('div', { class: 'flex items-center gap-1' }, [
          valueInput,
          row.secret
            ? el(
                'button',
                {
                  type: 'button',
                  class: 'btn btn-ghost btn-sm btn-icon shrink-0',
                  title: row.revealed ? 'Hide value' : 'Show value',
                  'aria-label': row.revealed ? 'Hide value' : 'Show value',
                  onclick: async () => {
                    if (!row.revealed && isMasked && o.onReveal) {
                      const plain = await o.onReveal();
                      if (!plain) return;
                      const match = plain.find((p) => p.key === row.key);
                      if (match) row.value = match.value;
                    }
                    row.revealed = !row.revealed;
                    render();
                  },
                },
                icon(row.revealed ? 'visibility_off' : 'visibility'),
              )
            : null,
          o.copy
            ? el(
                'button',
                {
                  type: 'button',
                  class: 'btn btn-ghost btn-sm btn-icon shrink-0 text-slate-400',
                  title: row.key ? `Copy {{${row.key}}}` : 'Copy variable',
                  'aria-label': `Copy {{${row.key || ''}}}`,
                  onclick: () => row.key && copy(`{{${row.key.trim()}}}`, `Copied {{${row.key.trim()}}}`),
                },
                icon('content_copy'),
              )
            : null,
        ]),
        previewNode,
        errValue,
      ]),
      o.secret
        ? el(
            'td',
            { class: 'text-center' },
            el('input', {
              type: 'checkbox',
              class: 'h-4 w-4 accent-indigo-600',
              checked: !!row.secret,
              disabled: o.readOnly,
              'aria-label': `Mark ${row.key || 'row ' + (i + 1)} as secret`,
              onchange: (e) => {
                row.secret = e.target.checked;
                row.revealed = !row.secret;
                render();
                changed();
              },
            }),
          )
        : null,
      o.readOnly
        ? null
        : el(
            'td',
            {},
            el(
              'button',
              {
                type: 'button',
                class: 'btn btn-ghost btn-sm btn-icon text-slate-400 hover:text-rose-600',
                'aria-label': `Remove ${row.key || 'row ' + (i + 1)}`,
                onclick: () => {
                  state.splice(i, 1);
                  render();
                  changed();
                },
              },
              icon('delete'),
            ),
          ),
    ]);
  }

  function addRow() {
    state.push({ key: '', value: '', ...(o.secret ? { secret: false, revealed: true } : {}), ...(o.enabled ? { enabled: true } : {}) });
    render();
    changed();
    const inputs = body.querySelectorAll('input.input');
    if (inputs.length) inputs[inputs.length - 2].focus();
  }

  function getRows() {
    return state.map((r) => {
      const out = { key: (r.key || '').trim(), value: r.value || '' };
      if (o.secret) out.secret = !!r.secret;
      if (o.enabled) out.enabled = r.enabled !== false;
      return out;
    });
  }

  function setRows(next) {
    state = (next || []).map((r) => ({ ...r }));
    render();
  }

  // Field errors are keyed like "<name>.<index>.key", with opts.name as the prefix.
  function setErrors(fields = {}) {
    element.querySelectorAll('[data-error-for]').forEach((n) => {
      const msg = fields[n.dataset.errorFor];
      n.textContent = msg || '';
      n.hidden = !msg;
    });
  }

  render();
  return { element, getRows, setRows, setErrors };
}

// Full screen and resizing

// Moves node into a full-window view and puts it back when the view closes with Esc or Exit. The
// node keeps its state, like a textarea's text and cursor. Returns a function that closes the view.
export function openFullscreen(node, { title = '', initialFocus, onClose } = {}) {
  // Moving the node drops focus if the trigger is inside it, so remember the trigger first.
  const opener = document.activeElement;
  const placeholder = document.createComment('fullscreen');
  node.replaceWith(placeholder);
  node.classList.add('is-fullscreen');
  const root = el('div', { class: 'fixed inset-0 z-[60] flex flex-col bg-canvas animate-fade-in', role: 'dialog', 'aria-modal': 'true', 'aria-label': title || 'Full screen' }, [
    el('div', { class: 'flex h-12 shrink-0 items-center justify-between gap-3 border-b border-line bg-white px-4' }, [
      el('span', { class: 'min-w-0 truncate text-headline-sm text-ink', text: title }),
      el('button', { type: 'button', class: 'btn btn-secondary btn-sm', dataset: { close: '' }, title: 'Exit full screen (Esc)' }, [icon('close_fullscreen'), 'Exit full screen']),
    ]),
    el('div', { class: 'fs-body min-h-0 flex-1 p-3 sm:p-5' }, node),
  ]);
  document.body.appendChild(root);
  return openModal(root, {
    initialFocus,
    onClose: () => {
      node.classList.remove('is-fullscreen');
      placeholder.replaceWith(node);
      root.remove();
      if (onClose) onClose();
      if (opener instanceof HTMLElement && opener.isConnected && !opener.hidden) opener.focus();
    },
  });
}

// A bar that resizes target's height by dragging, or with the arrow keys when focused.
// Double-click puts the original height back.
export function heightGrip(target, { min = 96, label = 'Resize' } = {}) {
  const grip = el('div', {
    class: 'resize-grip',
    role: 'separator',
    'aria-orientation': 'horizontal',
    'aria-label': label,
    tabindex: '0',
    title: 'Drag to resize · double-click to reset',
  });
  const set = (h) => {
    target.style.maxHeight = 'none';
    target.style.height = `${Math.max(min, Math.round(h))}px`;
  };
  grip.addEventListener('pointerdown', (e) => {
    if (e.button !== 0) return;
    e.preventDefault();
    grip.setPointerCapture(e.pointerId);
    const startY = e.clientY;
    const startH = target.getBoundingClientRect().height;
    document.documentElement.classList.add('is-row-resizing');
    const move = (ev) => set(startH + ev.clientY - startY);
    const up = () => {
      grip.removeEventListener('pointermove', move);
      grip.removeEventListener('pointerup', up);
      grip.removeEventListener('pointercancel', up);
      document.documentElement.classList.remove('is-row-resizing');
    };
    grip.addEventListener('pointermove', move);
    grip.addEventListener('pointerup', up);
    grip.addEventListener('pointercancel', up);
  });
  grip.addEventListener('dblclick', () => {
    target.style.height = '';
    target.style.maxHeight = '';
  });
  grip.addEventListener('keydown', (e) => {
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
    e.preventDefault();
    set(target.getBoundingClientRect().height + (e.key === 'ArrowDown' ? 32 : -32));
  });
  return grip;
}

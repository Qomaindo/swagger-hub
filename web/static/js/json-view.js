// JSON viewer with line numbers, token colours, Pretty/Raw, wrap, full screen and Copy, plus a
// highlighted JSON body editor.

import { el, icon, copy, openFullscreen, heightGrip } from './ui.js';
import { currentUser } from './api.js';

// Above this size the text is shown without per-token spans, which keeps huge responses fast.
const HIGHLIGHT_LIMIT = 200 * 1024;
const TOKEN_RE = /("(?:\\.|[^"\\])*")(\s*:)?|(-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?)|\b(true|false)\b|\b(null)\b|([{}[\],:])/g;

// value may also be a JSON string.
export function formatJson(value, indent = 2) {
  if (typeof value === 'string') {
    try {
      return JSON.stringify(JSON.parse(value), null, indent);
    } catch {
      return value;
    }
  }
  if (value === undefined) return '';
  return JSON.stringify(value, null, indent);
}

// json_indent is 2 or 4. Setting Profile updates the current user object after a save, so a new
// indent applies without a reload.
export function userIndent() {
  const n = currentUser()?.preferences?.json_indent;
  return n === 4 ? 4 : 2;
}

function highlightLine(line) {
  const frag = document.createDocumentFragment();
  let last = 0;
  TOKEN_RE.lastIndex = 0;
  let m;
  while ((m = TOKEN_RE.exec(line))) {
    if (m.index > last) frag.appendChild(document.createTextNode(line.slice(last, m.index)));
    if (m[1] !== undefined) {
      frag.appendChild(el('span', { class: m[2] ? 'tok-key' : 'tok-str', text: m[1] }));
      if (m[2]) frag.appendChild(el('span', { class: 'tok-punct', text: m[2] }));
    } else if (m[3] !== undefined) {
      frag.appendChild(el('span', { class: 'tok-num', text: m[3] }));
    } else if (m[4] !== undefined) {
      frag.appendChild(el('span', { class: 'tok-bool', text: m[4] }));
    } else if (m[5] !== undefined) {
      frag.appendChild(el('span', { class: 'tok-null', text: m[5] }));
    } else {
      frag.appendChild(el('span', { class: 'tok-punct', text: m[6] }));
    }
    last = TOKEN_RE.lastIndex;
  }
  if (last < line.length) frag.appendChild(document.createTextNode(line.slice(last)));
  return frag;
}

const TOOL_BTN = 'inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-slate-500 transition-colors hover:bg-white hover:text-ink aria-pressed:bg-white aria-pressed:text-ink aria-pressed:shadow-subtle';

function fillCode(code, text, isJSON) {
  code.replaceChildren();
  if (text.length > HIGHLIGHT_LIMIT) {
    code.textContent = text;
    return;
  }
  const lines = text.split('\n');
  lines.forEach((line, i) => {
    code.appendChild(el('span', { class: 'line-no', 'aria-hidden': 'true', text: String(i + 1) }));
    code.appendChild(isJSON ? highlightLine(line) : document.createTextNode(line));
    if (i < lines.length - 1) code.appendChild(document.createTextNode('\n'));
  });
}

/**
 * value is any JSON value or a string. Non-JSON strings are shown as plain text.
 * opts: indent (defaults to the user's preference), title, maxHeight (a Tailwind class), copyText,
 * raw (the text exactly as received, adds a Pretty/Raw switch when it differs).
 */
export function renderJson(value, opts = {}) {
  const indent = opts.indent || userIndent();
  const pretty = formatJson(value, indent);
  const isJSON = typeof value !== 'string' || pretty !== value || isJSONText(value);
  const raw = typeof opts.raw === 'string' && opts.raw !== pretty ? opts.raw : null;

  const code = el('code');
  const pre = el('pre', { class: opts.maxHeight || 'max-h-[480px]', tabindex: '0' }, code);
  let mode = 'pretty';
  const shown = () => (mode === 'raw' ? raw : pretty);

  const toolBtn = (iconName, label, onclick, attrs = {}) =>
    el('button', { type: 'button', class: TOOL_BTN, onclick, ...attrs }, [icon(iconName, 'text-[14px]'), el('span', { class: 'hidden sm:inline', text: label })]);

  const modeGroup = raw
    ? el('div', { class: 'mr-1 flex rounded border border-line bg-canvas p-px', role: 'group', 'aria-label': 'Body format' }, [
        el('button', { type: 'button', class: `${TOOL_BTN} px-2`, 'aria-pressed': 'true', dataset: { mode: 'pretty' }, onclick: () => setMode('pretty'), text: 'Pretty' }),
        el('button', { type: 'button', class: `${TOOL_BTN} px-2`, 'aria-pressed': 'false', dataset: { mode: 'raw' }, onclick: () => setMode('raw'), text: 'Raw' }),
      ])
    : null;
  function setMode(next) {
    mode = next;
    fillCode(code, shown(), isJSON);
    modeGroup?.querySelectorAll('[data-mode]').forEach((b) => b.setAttribute('aria-pressed', String(b.dataset.mode === mode)));
  }

  const wrapBtn = toolBtn('wrap_text', 'Wrap', () => {
    const on = !block.classList.contains('is-wrapped');
    block.classList.toggle('is-wrapped', on);
    wrapBtn.setAttribute('aria-pressed', String(on));
  }, { 'aria-pressed': 'false', title: 'Wrap long lines' });

  const title = opts.title || (isJSON ? 'JSON' : 'Text');
  const fsBtn = toolBtn('open_in_full', 'Full screen', () => {
    // Open first: hiding the focused button before would lose the focus to return to.
    openFullscreen(block, { title, initialFocus: pre, onClose: () => { fsBtn.hidden = false; } });
    fsBtn.hidden = true;
  }, { title: 'Show full screen' });

  const header = el('div', { class: 'code-block-header gap-2' }, [
    el('span', { class: 'min-w-0 truncate font-mono uppercase tracking-wider', text: title }),
    el('div', { class: 'flex shrink-0 items-center gap-0.5' }, [
      modeGroup,
      wrapBtn,
      fsBtn,
      toolBtn('content_copy', 'Copy', () => copy(opts.copyText ?? shown()), { title: 'Copy' }),
    ]),
  ]);
  const block = el('div', { class: 'code-block' }, [header, pre, heightGrip(pre, { label: `Resize ${title}` })]);
  fillCode(code, pretty, isJSON);
  return block;
}

function isJSONText(s) {
  try {
    JSON.parse(s);
    return true;
  } catch {
    return false;
  }
}

// A plain <textarea> with the JSON colours drawn underneath it, so typing, undo, selection and
// paste behave natively. Call refresh() after setting textarea.value from code.
export function codeEditor({ value = '', label = 'Code', onInput } = {}) {
  const code = el('code');
  const layer = el('pre', { class: 'code-editor-layer', 'aria-hidden': 'true' }, code);
  const textarea = el('textarea', {
    class: 'code-editor-input',
    spellcheck: 'false',
    autocomplete: 'off',
    autocapitalize: 'off',
    wrap: 'off',
    'aria-label': label,
  });
  textarea.value = value;
  const box = el('div', { class: 'code-editor' }, [layer, textarea]);

  const sync = () => {
    layer.scrollTop = textarea.scrollTop;
    layer.scrollLeft = textarea.scrollLeft;
  };
  let frame = 0;
  const paint = () => {
    frame = 0;
    const text = textarea.value;
    code.replaceChildren(text.length > HIGHLIGHT_LIMIT ? document.createTextNode(text) : highlightLine(text));
    // A trailing newline in a <pre> collapses; the extra one keeps the last line's height.
    code.appendChild(document.createTextNode('\n'));
    sync();
  };
  textarea.addEventListener('input', () => {
    if (!frame) frame = requestAnimationFrame(paint);
    if (onInput) onInput();
  });
  textarea.addEventListener('scroll', sync);
  paint();

  const element = el('div', {}, [box, heightGrip(box, { min: 80, label: `Resize ${label}` })]);
  return {
    element,
    textarea,
    refresh: paint,
    fullscreen: (title = label) => openFullscreen(box, { title, initialFocus: textarea }),
  };
}

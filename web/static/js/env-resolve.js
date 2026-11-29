// {{variable}} substitution for Try It Out. Values come from the active environment, plus session
// overrides for masked secrets. Unknown variables are left in place so they stay visible.
// Postman's dynamic variables ({{$guid}}, {{$timestamp}}, ...) get a fresh value each time.

import { el } from './ui.js';

const VAR_RE = /\{\{\s*([^{}\s]+)\s*\}\}/g;

// Sent by the API in place of a secret the viewer may not see.
export const SECRET_MASK = '••••••••';

function uuid() {
  if (crypto.randomUUID) return crypto.randomUUID();
  const b = crypto.getRandomValues(new Uint8Array(16));
  b[6] = (b[6] & 0x0f) | 0x40;
  b[8] = (b[8] & 0x3f) | 0x80;
  const h = [...b].map((x) => x.toString(16).padStart(2, '0')).join('');
  return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20)}`;
}

const DYNAMIC = {
  $guid: uuid,
  $randomUUID: uuid,
  $timestamp: () => String(Math.floor(Date.now() / 1000)),
  $isoTimestamp: () => new Date().toISOString(),
  $randomInt: () => String(Math.floor(Math.random() * 1001)),
};

export function isDynamic(name) {
  return Object.prototype.hasOwnProperty.call(DYNAMIC, name);
}

// Session overrides win over the environment's variables. A masked secret without an override
// counts as missing.
export function variablesFor(env, overrides = {}) {
  const vars = new Map();
  for (const v of (env && env.variables) || []) {
    if (!v.key) continue;
    if (v.secret && v.value === SECRET_MASK) continue;
    vars.set(v.key, v.value);
  }
  for (const [k, v] of Object.entries(overrides)) {
    if (v !== '') vars.set(k, v);
  }
  return vars;
}

// Returns {text, missing: [names]}. Unknown keys stay as {{key}}.
export function resolve(str, vars) {
  const missing = new Set();
  const text = String(str ?? '').replace(VAR_RE, (whole, name) => {
    if (isDynamic(name)) return DYNAMIC[name]();
    if (vars.has(name)) return vars.get(name);
    missing.add(name);
    return whole;
  });
  return { text, missing: [...missing] };
}

// Dynamic variables are left out.
export function variableNames(str) {
  const out = new Set();
  for (const m of String(str ?? '').matchAll(VAR_RE)) if (!isDynamic(m[1])) out.add(m[1]);
  return [...out];
}

// Known variables show their value on hover and unknown ones are marked as missing. Dynamic
// variables are shown as they are.
export function highlight(str, vars) {
  const frag = document.createDocumentFragment();
  const s = String(str ?? '');
  let last = 0;
  for (const m of s.matchAll(VAR_RE)) {
    if (m.index > last) frag.appendChild(document.createTextNode(s.slice(last, m.index)));
    const name = m[1];
    if (isDynamic(name) || vars.has(name)) {
      frag.appendChild(el('span', { class: 'tok-var', title: isDynamic(name) ? 'Generated when sent' : vars.get(name), text: m[0] }));
    } else {
      frag.appendChild(el('span', { class: 'tok-var-missing', title: 'Not defined in this environment', text: m[0] }));
    }
    last = m.index + m[0].length;
  }
  if (last < s.length) frag.appendChild(document.createTextNode(s.slice(last)));
  return frag;
}

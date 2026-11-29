// Try It Out panel for one endpoint. Requests go through POST /api/v1/proxy.

import { api } from './api.js';
import { el, icon, methodBadge, kvEditor, setBusy, confirmDialog, formatBytes, toast, copy, timeAgo } from './ui.js';
import { renderJson, userIndent, codeEditor } from './json-view.js';
import { openShareDialog } from './share-dialog.js';
import { resolve, variablesFor, variableNames, highlight, SECRET_MASK } from './env-resolve.js';

const BODY_METHODS = new Set(['POST', 'PUT', 'PATCH', 'DELETE']);
const PATH_PARAM_RE = /\{([^{}/]+)\}/g;

// cURL

// Single quotes for sh, bash and zsh, which covers Git Bash on Windows too.
function shellQuote(s) {
  return `'${String(s).replace(/'/g, `'\\''`)}'`;
}

// req is a proxy request: {method, url, headers, body}.
export function toCurl({ method, url, headers = [], body = '' }) {
  const m = String(method || 'GET').toUpperCase();
  let first = 'curl';
  if (m === 'HEAD') first += ' --head';
  else if (m !== 'GET' || body) first += ` -X ${m}`;
  const parts = [`${first} ${shellQuote(url)}`];
  for (const h of headers) parts.push(`-H ${shellQuote(`${h.key}: ${h.value}`)}`);
  if (body) parts.push(`--data-raw ${shellQuote(body)}`);
  return parts.join(' \\\n  ');
}

// Secret overrides, per project and only for this browser session

const overrideCache = new Map();

function overridesFor(projectId) {
  if (!overrideCache.has(projectId)) {
    let stored = {};
    try {
      stored = JSON.parse(sessionStorage.getItem(`sh.secrets.${projectId}`) || '{}') || {};
    } catch {
      stored = {};
    }
    overrideCache.set(projectId, stored);
  }
  return overrideCache.get(projectId);
}

function saveOverride(projectId, key, value) {
  const o = overridesFor(projectId);
  if (value) o[key] = value;
  else delete o[key];
  try {
    sessionStorage.setItem(`sh.secrets.${projectId}`, JSON.stringify(o));
  } catch {
    // Storage unavailable: the override still lives in memory for this page.
  }
  window.dispatchEvent(new CustomEvent('sh:secret-override', { detail: { projectId } }));
}

// Defaults

function exampleText(ep) {
  const ex = ep.body && ep.body.example;
  if (ex === undefined || ex === null) return '';
  if (typeof ex === 'string') return ex;
  return JSON.stringify(ex, null, userIndent());
}

function defaultQueryRows(ep) {
  return (ep.params || [])
    .filter((p) => p.in === 'query')
    .map((p) => ({ key: p.name, value: p.default || '', enabled: !!(p.required || p.default) }));
}

// Environment default headers first, then the endpoint's own, which win.
function defaultHeaderRows(ep, env) {
  const rows = [];
  const index = new Map();
  const put = (key, value, enabled = true) => {
    const k = key.toLowerCase();
    if (index.has(k)) rows[index.get(k)] = { key, value, enabled };
    else {
      index.set(k, rows.length);
      rows.push({ key, value, enabled });
    }
  };
  for (const h of (env && env.default_headers) || []) if (h.key && h.enabled !== false) put(h.key, h.value || '');
  for (const h of ep.headers || []) put(h.name, h.default || '', h.required || !!h.default);
  if (ep.body && ep.body.content_type && !index.has('content-type')) put('Content-Type', ep.body.content_type);
  return rows;
}

// Login helper

// path is like access_token, data.token or items[0].token.
export function tokenAt(obj, path) {
  let cur = obj;
  for (const m of String(path || '').matchAll(/([^.[\]]+)|\[(\d+)\]/g)) {
    if (cur === null || typeof cur !== 'object') return undefined;
    cur = m[2] !== undefined ? cur[Number(m[2])] : cur[m[1]];
  }
  return cur;
}

function loginSetup(ctx, env) {
  const auth = env && env.auth;
  if (!auth || !auth.endpoint_id) return null;
  return { auth, login: (ctx.endpoints || []).find((e) => e.id === auth.endpoint_id) || null };
}

// Sends the login endpoint with its default path, query and header values and its example body,
// {{variables}} resolved. The token at the helper's token path becomes this tab's value of the
// helper's variable. Like a secret typed by hand, it is never saved to Swagger Hub. Errors say
// what to fix.
export async function fetchToken(ctx, env) {
  const setup = loginSetup(ctx, env);
  if (!setup) throw new Error('No login helper is set up for this environment.');
  const { auth, login } = setup;
  if (!login) throw new Error('The login endpoint no longer exists. Choose another one in Env Setting.');
  if (!env.base_url) throw new Error(`${env.env_name} has no Base URL. Set one in Env Setting.`);

  const v = variablesFor(env, overridesFor(ctx.projectId));
  // The variable being fetched is not sent to the login endpoint (an expired token could fail it).
  const usesOwnVar = (s) => variableNames(s).includes(auth.variable);
  const noDefault = [];
  const path = login.path.replace(PATH_PARAM_RE, (whole, name) => {
    const p = (login.params || []).find((x) => x.in === 'path' && x.name === name);
    const value = resolve((p && p.default) || '', v).text;
    if (!value) noDefault.push(name);
    return encodeURIComponent(value);
  });
  if (noDefault.length) throw new Error(`Give the login endpoint a default for ${noDefault.join(', ')} first.`);
  const qs = new URLSearchParams();
  for (const r of defaultQueryRows(login)) {
    if (r.enabled && r.key && !usesOwnVar(r.value)) qs.append(resolve(r.key, v).text, resolve(r.value, v).text);
  }
  const url = resolve(env.base_url.replace(/\/+$/, ''), v).text + path + (qs.toString() ? (path.includes('?') ? '&' : '?') + qs : '');
  const headers = defaultHeaderRows(login, env)
    .filter((r) => r.enabled && r.key && !usesOwnVar(r.value))
    .map((r) => ({ key: resolve(r.key, v).text, value: resolve(r.value, v).text }));
  const body = BODY_METHODS.has(login.method) ? resolve(exampleText(login), v).text : '';

  const undefinedVars = [...new Set([url, body, ...headers.map((h) => h.value)].flatMap(variableNames))];
  if (undefinedVars.length) {
    throw new Error(`The login request uses ${undefinedVars.map((n) => `{{${n}}}`).join(', ')}, not defined in ${env.env_name}.`);
  }

  const res = await api.post('/proxy', { method: login.method, url, headers, body });
  if (res.status < 200 || res.status >= 300) {
    throw new Error(`The login request returned ${res.status} ${res.status_text || ''}. Check the credentials in ${env.env_name}.`.replace('  ', ' '));
  }
  let data;
  try {
    data = JSON.parse(res.body);
  } catch {
    throw new Error('The login response is not JSON, so no token could be read from it.');
  }
  const token = tokenAt(data, auth.token_path);
  if (typeof token !== 'string' && typeof token !== 'number') {
    throw new Error(`No token at "${auth.token_path}" in the login response. Fix the token path in Env Setting.`);
  }
  saveOverride(ctx.projectId, auth.variable, String(token));
  return { variable: auth.variable };
}

// Panel

export function createTryIt(ep, ctx) {
  const pathNames = [...ep.path.matchAll(PATH_PARAM_RE)].map((m) => m[1]);
  const pathDocs = new Map((ep.params || []).filter((p) => p.in === 'path').map((p) => [p.name, p]));
  const hasBody = !!ep.body || BODY_METHODS.has(ep.method);

  const envPill = el('span', { class: 'badge badge-info' });
  const urlPreview = el('code', { class: 'block min-w-0 break-all font-mono text-code-md text-ink' });
  const notes = el('div', { class: 'space-y-2' });
  const warnings = el('div', { 'aria-live': 'polite' });
  const response = el('div', { class: 'space-y-3', 'aria-live': 'polite' });

  // Path parameters
  const pathInputs = new Map();
  const pathBlock = pathNames.length
    ? el('div', { class: 'space-y-2' }, [
        el('h4', { class: 'section-title', text: 'Path parameters' }),
        ...pathNames.map((name) => {
          const doc = pathDocs.get(name) || {};
          const input = el('input', {
            class: 'input input-mono h-8',
            value: doc.default || '',
            placeholder: doc.type || 'value',
            spellcheck: 'false',
            autocomplete: 'off',
            'aria-label': `Path parameter ${name}`,
          });
          input.addEventListener('input', update);
          pathInputs.set(name, input);
          return el('label', { class: 'grid grid-cols-[minmax(0,120px)_1fr] items-center gap-2' }, [
            el('span', { class: 'truncate font-mono text-code-md text-slate-600', title: doc.description || name }, [name, el('span', { class: 'text-rose-500', text: '*' })]),
            input,
          ]);
        }),
      ])
    : null;

  // Query and headers
  const query = kvEditor(defaultQueryRows(ep), {
    enabled: true,
    name: 'query',
    keyLabel: 'Name',
    keyWidth: 'w-[36%]',
    rowName: 'parameter',
    emptyText: 'No query parameters.',
    onChange: update,
  });
  const headers = kvEditor(defaultHeaderRows(ep, ctx.activeEnv), {
    enabled: true,
    name: 'headers',
    keyLabel: 'Header',
    keyWidth: 'w-[36%]',
    rowName: 'header',
    emptyText: 'No headers.',
    onChange: update,
  });

  // Body
  const bodyEditor = hasBody ? codeEditor({ value: exampleText(ep), label: 'Request body', onInput: update }) : null;
  const bodyInput = bodyEditor ? bodyEditor.textarea : null;
  const formatBtn = bodyEditor
    ? el('div', { class: 'flex items-center gap-0.5' }, [
        el('button', {
          type: 'button',
          class: 'btn btn-ghost btn-sm',
          title: 'Pretty-print the JSON body',
          onclick: () => {
            try {
              bodyInput.value = JSON.stringify(JSON.parse(bodyInput.value), null, userIndent());
              bodyEditor.refresh();
              update();
            } catch {
              toast('error', 'The body is not valid JSON. ({{variables}} must be inside quotes to format.)');
            }
          },
        }, [icon('format_align_left'), 'Format']),
        el('button', {
          type: 'button',
          class: 'btn btn-ghost btn-sm btn-icon',
          title: 'Edit the body full screen',
          'aria-label': 'Edit the body full screen',
          onclick: () => bodyEditor.fullscreen(`Request body · ${ep.method} ${ep.path}`),
        }, icon('open_in_full')),
      ])
    : null;

  const executeBtn = el('button', { type: 'button', class: 'btn btn-accent flex-1', onclick: execute }, [
    el('span', { class: 'material-symbols-outlined', dataset: { icon: '' }, 'aria-hidden': 'true', text: 'play_arrow' }),
    el('span', { dataset: { label: '' }, text: 'Execute' }),
  ]);
  const curlBtn = el('button', { type: 'button', class: 'btn btn-secondary', title: 'Copy this request as a cURL command', onclick: copyCurl }, [icon('terminal'), 'cURL']);
  const resetBtn = el('button', { type: 'button', class: 'btn btn-secondary btn-icon', title: 'Reset to defaults', 'aria-label': 'Reset to defaults', onclick: reset }, icon('restart_alt'));
  const historyBtn = el('button', {
    type: 'button',
    class: 'btn btn-ghost btn-sm',
    title: 'Your last requests to this endpoint',
    'aria-expanded': 'false',
    onclick: toggleHistory,
  }, [icon('history'), 'History']);
  const historyBox = el('div', { class: 'overflow-hidden rounded-lg border border-line bg-white', hidden: true });

  const section = (title, content, extra) =>
    el('div', { class: 'space-y-2' }, [el('div', { class: 'flex items-center justify-between' }, [el('h4', { class: 'section-title', text: title }), extra || null]), content]);

  const root = el('aside', { class: 'min-w-0 self-start rounded-xl border border-line bg-canvas', 'aria-label': `Try ${ep.method} ${ep.path}` }, [
    el('div', { class: 'flex items-center justify-between gap-2 border-b border-line px-4 py-3' }, [
      el('span', { class: 'flex items-center gap-2 text-headline-sm text-ink' }, [el('span', { class: 'dot h-2 w-2 bg-aurora-line', 'aria-hidden': 'true' }), 'Try it out']),
      el('div', { class: 'flex items-center gap-1' }, [historyBtn, envPill]),
    ]),
    el('div', { class: 'space-y-4 p-4' }, [
      historyBox,
      el('div', { class: 'flex items-start gap-2 rounded-lg border border-line bg-white p-2.5' }, [methodBadge(ep.method, 'shrink-0'), urlPreview]),
      notes,
      pathBlock,
      section('Query', query.element),
      section('Headers', headers.element),
      bodyEditor ? section('Body', bodyEditor.element, formatBtn) : null,
      warnings,
      el('div', { class: 'flex gap-2' }, [executeBtn, curlBtn, resetBtn]),
      response,
    ]),
  ]);

  // State

  function env() {
    return ctx.activeEnv;
  }

  function vars() {
    return variablesFor(env(), overridesFor(ctx.projectId));
  }

  // Base URL + path (with path inputs) + query, before {{var}} resolution.
  function urlTemplate() {
    const base = ((env() && env().base_url) || '').replace(/\/+$/, '');
    const path = ep.path.replace(PATH_PARAM_RE, (whole, name) => {
      const v = pathInputs.get(name)?.value ?? '';
      return v === '' ? whole : v;
    });
    const qs = query
      .getRows()
      .filter((r) => r.enabled && r.key)
      .map((r) => `${r.key}=${r.value}`)
      .join('&');
    return base + path + (qs ? (path.includes('?') ? '&' : '?') + qs : '');
  }

  function usedVariables() {
    const parts = [urlTemplate(), ...headers.getRows().filter((r) => r.enabled).flatMap((r) => [r.key, r.value])];
    if (bodyInput && BODY_METHODS.has(ep.method)) parts.push(bodyInput.value);
    return [...new Set(parts.flatMap(variableNames))];
  }

  function update() {
    const e = env();
    const v = vars();
    envPill.textContent = e ? e.env_name : 'No environment';
    urlPreview.replaceChildren(highlight(urlTemplate(), v));
    renderNotes(e, v);
    renderWarnings(v);
  }

  function renderNotes(e) {
    const items = [];
    if (e && !e.base_url) {
      items.push(note('info', `${e.env_name} has no Base URL. Set one in Env Setting to send requests.`));
    }
    const setup = loginSetup(ctx, e);
    if (setup && setup.auth.endpoint_id !== ep.id) items.push(loginNote(setup));
    const masked = new Set(((e && e.variables) || []).filter((x) => x.secret && x.value === SECRET_MASK).map((x) => x.key));
    const needed = usedVariables().filter((n) => masked.has(n));
    if (needed.length) {
      const o = overridesFor(ctx.projectId);
      items.push(
        el('div', { class: 'space-y-2 rounded-lg border border-indigo-200 bg-indigo-50/60 p-3' }, [
          el('p', { class: 'flex items-start gap-2 text-body-sm text-indigo-900' }, [
            icon('key', 'text-[16px] mt-px'),
            'Secret values are hidden for viewers. Enter your own value to use in this browser tab only; it is never saved to Swagger Hub.',
          ]),
          ...needed.map((key) => {
            const input = el('input', {
              type: 'password',
              class: 'input input-mono h-8',
              value: o[key] || '',
              placeholder: `{{${key}}}`,
              autocomplete: 'off',
              'aria-label': `Value for ${key}`,
            });
            input.addEventListener('change', () => saveOverride(ctx.projectId, key, input.value));
            return el('label', { class: 'grid grid-cols-[minmax(0,110px)_1fr] items-center gap-2' }, [el('span', { class: 'truncate font-mono text-code-md text-slate-700', text: key }), input]);
          }),
        ]),
      );
    }
    notes.replaceChildren(...items);
  }

  function loginNote({ auth, login }) {
    const have = !!overridesFor(ctx.projectId)[auth.variable];
    const btn = el('button', { type: 'button', class: 'btn btn-secondary btn-sm shrink-0', onclick: () => getToken(btn) }, [
      el('span', { class: 'material-symbols-outlined', dataset: { icon: '' }, 'aria-hidden': 'true', text: 'key' }),
      el('span', { dataset: { label: '' }, text: have ? 'Refresh token' : 'Get token' }),
    ]);
    return el('div', { class: 'flex flex-wrap items-center gap-2 rounded-lg border border-line bg-white px-3 py-2 text-body-sm text-slate-600' }, [
      icon('login', 'text-[16px] text-indigo-600'),
      el('span', { class: 'min-w-0 flex-1' }, [
        'Login helper fills ',
        el('span', { class: 'font-mono text-ink', text: `{{${auth.variable}}}` }),
        ' from ',
        login ? el('span', { class: 'font-mono text-ink', text: `${login.method} ${login.path}` }) : 'a removed endpoint',
        have ? el('span', { class: 'ml-1.5 badge badge-success', text: 'Set in this tab' }) : null,
      ]),
      btn,
    ]);
  }

  // With retry, the request is sent again once the token is in.
  async function getToken(btn, { retry = false } = {}) {
    const done = btn ? setBusy(btn, 'Logging in…') : null;
    try {
      const { variable } = await fetchToken(ctx, env());
      toast('success', `Got a fresh {{${variable}}} for this browser tab.`);
      if (retry) await execute();
    } catch (err) {
      toast('error', err.message);
    } finally {
      if (done) done();
    }
  }

  function note(kind, text) {
    return el('p', { class: 'flex items-start gap-2 rounded-lg border border-sky-200 bg-sky-50 px-3 py-2 text-body-sm text-sky-900' }, [icon(kind, 'text-[16px] mt-px'), text]);
  }

  function missingVariables(v) {
    return usedVariables().filter((n) => !v.has(n));
  }

  function emptyPathParams() {
    return pathNames.filter((n) => !(pathInputs.get(n)?.value || '').trim());
  }

  function renderWarnings(v) {
    const missing = missingVariables(v);
    const emptyParams = emptyPathParams();
    if (!missing.length && !emptyParams.length) {
      warnings.replaceChildren();
      return;
    }
    const e = env();
    warnings.replaceChildren(
      el('div', { class: 'space-y-1 rounded-lg border border-rose-200 bg-rose-50 px-3 py-2 text-body-sm text-rose-800' }, [
        missing.length
          ? el('p', { class: 'flex items-start gap-2' }, [
              icon('warning', 'text-[16px] mt-px'),
              el('span', {}, [`Not defined in ${e ? e.env_name : 'the environment'}: `, el('span', { class: 'font-mono', text: missing.map((n) => `{{${n}}}`).join(', ') })]),
            ])
          : null,
        emptyParams.length
          ? el('p', { class: 'flex items-start gap-2' }, [icon('edit', 'text-[16px] mt-px'), `Fill in: ${emptyParams.join(', ')}`])
          : null,
      ]),
    );
  }

  function reset() {
    for (const [name, input] of pathInputs) input.value = pathDocs.get(name)?.default || '';
    query.setRows(defaultQueryRows(ep));
    headers.setRows(defaultHeaderRows(ep, env()));
    if (bodyEditor) {
      bodyInput.value = exampleText(ep);
      bodyEditor.refresh();
    }
    response.replaceChildren();
    update();
  }

  // Execute

  // Returns null, after telling the user why, when the request cannot be built. With
  // confirmMissing, undefined variables need a confirmation. Otherwise they are kept as written.
  async function prepare({ confirmMissing = true } = {}) {
    const v = vars();
    const e = env();
    if (!e || !e.base_url) {
      toast('error', 'Set a Base URL for this environment first (Env Setting tab).');
      return null;
    }
    const emptyParams = emptyPathParams();
    if (emptyParams.length) {
      toast('error', `Fill in the path parameter${emptyParams.length > 1 ? 's' : ''}: ${emptyParams.join(', ')}.`);
      pathInputs.get(emptyParams[0])?.focus();
      return null;
    }

    // Path values are encoded after resolution; the rest of the URL is used as written.
    const base = resolve(e.base_url.replace(/\/+$/, ''), v);
    const path = ep.path.replace(PATH_PARAM_RE, (whole, name) => encodeURIComponent(resolve(pathInputs.get(name).value, v).text));
    const qs = new URLSearchParams();
    for (const r of query.getRows()) if (r.enabled && r.key) qs.append(resolve(r.key, v).text, resolve(r.value, v).text);
    const url = base.text + path + (qs.toString() ? (path.includes('?') ? '&' : '?') + qs : '');

    if (/\{\{[^}]+\}\}/.test(url)) {
      toast('error', 'The URL still has undefined {{variables}}. Define them in Env Setting first.');
      return null;
    }
    const missing = confirmMissing ? missingVariables(v) : [];
    if (missing.length) {
      const ok = await confirmDialog({
        title: 'Send with undefined variables?',
        message: `${missing.map((n) => `{{${n}}}`).join(', ')} ${missing.length > 1 ? 'are' : 'is'} not defined in ${e.env_name} and will be sent as written.`,
        confirmText: 'Send anyway',
      });
      if (!ok) return null;
    }

    return {
      method: ep.method,
      url,
      headers: headers
        .getRows()
        .filter((r) => r.enabled && r.key)
        .map((r) => ({ key: resolve(r.key, v).text, value: resolve(r.value, v).text })),
      body: bodyInput && BODY_METHODS.has(ep.method) ? resolve(bodyInput.value, v).text : '',
    };
  }

  async function execute() {
    const payload = await prepare();
    if (!payload) return;
    const restore = setBusy(executeBtn, 'Sending…');
    response.replaceChildren(el('div', { class: 'skeleton h-24 w-full' }));
    try {
      // project_id, endpoint_id, env_name and inputs save the request in the user's history.
      const res = await api.post('/proxy', {
        ...payload,
        project_id: ctx.projectId,
        endpoint_id: ep.id,
        env_name: (env() && env().env_name) || '',
        inputs: currentInputs(),
      });
      renderResponse(res);
      if (res.history_id && historyOpen) loadHistory();
    } catch (err) {
      renderError(err);
    } finally {
      restore();
    }
  }

  // The request as it would be sent now, with variables resolved.
  async function copyCurl() {
    const payload = await prepare({ confirmMissing: false });
    if (!payload) return;
    copy(toCurl(payload), 'cURL command copied. It includes the header values, tokens too.');
  }

  // History

  let historyOpen = false;

  // The request as typed, {{variables}} unresolved, for the history.
  function currentInputs() {
    const rows = (list) => list.map((r) => ({ key: r.key, value: r.value, enabled: r.enabled !== false }));
    return {
      path: Object.fromEntries([...pathInputs].map(([name, input]) => [name, input.value])),
      query: rows(query.getRows()),
      headers: rows(headers.getRows()),
      body: bodyInput ? bodyInput.value : '',
    };
  }

  function toggleHistory() {
    historyOpen = !historyOpen;
    historyBtn.setAttribute('aria-expanded', String(historyOpen));
    historyBtn.classList.toggle('is-active', historyOpen);
    historyBox.hidden = !historyOpen;
    if (historyOpen) loadHistory();
  }

  async function loadHistory() {
    if (!historyBox.childElementCount) historyBox.replaceChildren(el('div', { class: 'skeleton m-2 h-10' }));
    try {
      renderHistory((await api.get(`/projects/${ctx.projectId}/endpoints/${ep.id}/history`)) || []);
    } catch (err) {
      historyBox.replaceChildren(el('p', { class: 'px-3 py-3 text-body-sm text-rose-700', role: 'alert', text: err.message }));
    }
  }

  function renderHistory(items) {
    const head = el('div', { class: 'flex items-center justify-between gap-2 border-b border-line-soft px-3 py-2' }, [
      el('span', { class: 'flex items-center gap-1.5 text-label-md text-slate-600' }, [
        icon('history', 'text-[16px]'),
        items.length ? `Your last ${items.length} request${items.length === 1 ? '' : 's'}` : 'History',
      ]),
      items.length
        ? el('button', { type: 'button', class: 'btn btn-ghost btn-sm text-rose-600 hover:!bg-rose-50 hover:!text-rose-700', onclick: clearHistory }, [icon('delete_sweep'), 'Clear'])
        : null,
    ]);
    const list = items.length
      ? el('ul', { class: 'max-h-64 divide-y divide-line-soft overflow-auto' }, items.map((item) =>
          el('li', {}, el('button', {
            type: 'button',
            class: 'flex w-full items-center gap-2 px-3 py-2 text-left hover:bg-slate-50 focus-visible:bg-slate-50',
            onclick: () => openEntry(item.id),
          }, [
            el('span', { class: `badge shrink-0 font-mono font-semibold ${statusTone(item.status)}`, text: String(item.status) }),
            el('span', { class: 'min-w-0 flex-1 truncate font-mono text-code-sm text-slate-700', title: item.target, text: item.target }),
            el('span', { class: 'shrink-0 text-body-sm text-slate-400', title: new Date(item.created_at).toLocaleString() },
              `${item.env_name ? `${item.env_name} · ` : ''}${timeAgo(item.created_at)}`),
          ]))))
      : el('p', { class: 'px-3 py-4 text-center text-body-sm text-slate-500', text: 'No requests yet. Your last 20 requests here are kept for you only, with secret values hidden.' });
    historyBox.replaceChildren(head, list);
  }

  async function openEntry(id) {
    response.replaceChildren(el('div', { class: 'skeleton h-24 w-full' }));
    try {
      const entry = await api.get(`/history/${id}`);
      renderResponse(entry, { entry });
    } catch (err) {
      renderError(err);
    }
  }

  async function clearHistory() {
    const ok = await confirmDialog({
      title: 'Clear your history?',
      message: `Your saved requests to ${ep.method} ${ep.path} are deleted. Links you already shared keep working.`,
      confirmText: 'Clear history',
      danger: true,
    });
    if (!ok) return;
    try {
      await api.del(`/projects/${ctx.projectId}/endpoints/${ep.id}/history`);
      renderHistory([]);
    } catch (err) {
      toast('error', err.message);
    }
  }

  function restoreInputs(entry) {
    const inp = entry.inputs && typeof entry.inputs === 'object' ? entry.inputs : null;
    if (!inp || !Object.keys(inp).length) {
      toast('error', 'This request has no saved inputs.');
      return;
    }
    for (const [name, input] of pathInputs) if (inp.path && typeof inp.path[name] === 'string') input.value = inp.path[name];
    const rows = (list) => list.map((r) => ({ key: r.key, value: r.value, enabled: r.enabled !== false }));
    if (Array.isArray(inp.query)) query.setRows(rows(inp.query));
    if (Array.isArray(inp.headers)) headers.setRows(rows(inp.headers));
    if (bodyEditor && typeof inp.body === 'string') {
      bodyInput.value = inp.body;
      bodyEditor.refresh();
    }
    update();
    const hidden = [...(inp.query || []), ...(inp.headers || [])].filter((r) => r.hidden).map((r) => r.key);
    if (typeof inp.body === 'string' && inp.body.includes('[hidden]')) hidden.push('the [hidden] parts of the body');
    if (hidden.length) toast('info', `Inputs restored. Sensitive values were not saved, type them again: ${hidden.join(', ')}.`);
    else toast('success', 'Inputs restored.');
  }

  function statusTone(status) {
    if (status >= 200 && status < 300) return 'border-emerald-200 bg-emerald-50 text-emerald-700';
    if (status >= 300 && status < 400) return 'border-sky-200 bg-sky-50 text-sky-700';
    return 'border-rose-200 bg-rose-50 text-rose-700';
  }

  // With entry, shows a saved history entry instead of a fresh result: same fields, already
  // redacted, plus the inputs that produced it.
  function renderResponse(res, { entry = null } = {}) {
    const canShare = entry || res.result_id;
    const setup = loginSetup(ctx, env());
    const offerLogin = !entry && res.status === 401 && setup && setup.login && setup.auth.endpoint_id !== ep.id;
    const retryBtn = offerLogin
      ? el('button', { type: 'button', class: 'btn btn-secondary btn-sm', title: 'Run the login helper, then send this request again' }, [
          el('span', { class: 'material-symbols-outlined', dataset: { icon: '' }, 'aria-hidden': 'true', text: 'key' }),
          el('span', { dataset: { label: '' }, text: 'Get new token & retry' }),
        ])
      : null;
    if (retryBtn) retryBtn.addEventListener('click', () => getToken(retryBtn, { retry: true }));
    const meta = el('div', { class: 'flex flex-wrap items-center gap-2' }, [
      el('span', { class: `badge font-mono font-semibold ${statusTone(res.status)}`, text: `${res.status} ${res.status_text || ''}`.trim() }),
      el('span', { class: 'flex items-center gap-1 text-body-sm text-slate-500' }, [icon('timer', 'text-[14px]'), `${res.latency_ms} ms`]),
      el('span', { class: 'text-body-sm text-slate-500', text: formatBytes(res.size) }),
      res.truncated ? el('span', { class: 'badge badge-info', text: entry ? 'Body cut' : 'Truncated at 5 MB' }) : null,
      el('span', { class: 'ml-auto flex items-center gap-2' }, [
        retryBtn,
        canShare
          ? el('button', {
              type: 'button',
              class: 'btn btn-secondary btn-sm',
              title: 'Create a read-only link to this response',
              onclick: () => openShareDialog(entry
                ? { projectId: ctx.projectId, endpointId: ep.id, historyId: entry.id }
                : { projectId: ctx.projectId, endpointId: ep.id, resultId: res.result_id }),
            }, [icon('share'), 'Share'])
          : null,
      ]),
    ]);
    const fromHistory = entry
      ? el('div', { class: 'flex flex-wrap items-center gap-2 rounded-lg border border-sky-200 bg-sky-50 px-3 py-2 text-body-sm text-sky-900' }, [
          icon('history', 'text-[16px]'),
          el('span', { class: 'min-w-0 flex-1' }, [
            el('span', { class: 'font-medium', text: 'From your history' }),
            ` · ${timeAgo(entry.created_at)}${entry.env_name ? ` · ${entry.env_name}` : ''}. Secret values show as [hidden].`,
          ]),
          el('button', { type: 'button', class: 'btn btn-secondary btn-sm', onclick: () => restoreInputs(entry) }, [icon('settings_backup_restore'), 'Restore inputs']),
        ])
      : null;

    const headerRows = res.headers || [];
    const headersBlock = el('details', { class: 'group rounded-lg border border-line bg-white' }, [
      el('summary', { class: 'flex cursor-pointer list-none items-center justify-between px-3 py-2 text-label-md text-slate-600' }, [
        `Response headers (${headerRows.length})`,
        icon('expand_more', 'text-slate-400 transition-transform group-open:rotate-180'),
      ]),
      el(
        'dl',
        { class: 'max-h-56 overflow-auto border-t border-line-soft px-3 py-2 font-mono text-code-sm' },
        headerRows.map((h) => el('div', { class: 'flex gap-2 py-0.5' }, [el('dt', { class: 'shrink-0 text-indigo-700', text: `${h.key}:` }), el('dd', { class: 'min-w-0 break-all text-slate-700', text: h.value })])),
      ),
    ]);

    let bodyView;
    if (res.binary) {
      bodyView = el('p', { class: 'rounded-lg border border-line bg-white px-3 py-4 text-center text-body-sm text-slate-500', text: `Binary response (${formatBytes(res.size)}), not shown.` });
    } else if (!res.body) {
      bodyView = el('p', { class: 'rounded-lg border border-line bg-white px-3 py-4 text-center text-body-sm text-slate-500', text: 'Empty response body.' });
    } else {
      let parsed;
      try {
        parsed = res.body_is_json ? JSON.parse(res.body) : undefined;
      } catch {
        parsed = undefined;
      }
      bodyView = parsed !== undefined
        ? renderJson(parsed, { title: 'Response body', raw: res.body, maxHeight: 'max-h-[420px]' })
        : renderJson(res.body, { title: 'Response body', maxHeight: 'max-h-[420px]' });
    }
    // Native replaceChildren prints a null child as "null", hence the filter.
    response.replaceChildren(...[el('h4', { class: 'section-title', text: 'Response' }), fromHistory, meta, headersBlock, bodyView].filter(Boolean));
  }

  function renderError(err) {
    const fields = err.fields && Object.keys(err.fields).length ? Object.entries(err.fields).map(([k, m]) => `${k}: ${m}`) : [];
    response.replaceChildren(
      el('h4', { class: 'section-title', text: 'Response' }),
      el('div', { class: 'flex items-start gap-2 rounded-lg border border-rose-200 bg-rose-50 px-3 py-3 text-body-md text-rose-800', role: 'alert' }, [
        icon('error', 'mt-px'),
        el('div', { class: 'min-w-0' }, [
          el('p', { class: 'font-medium', text: err.status === 502 ? 'The request did not complete' : 'The request was not sent' }),
          el('p', { class: 'mt-0.5 break-words text-body-sm', text: err.message }),
          ...fields.map((f) => el('p', { class: 'font-mono text-code-sm', text: f })),
        ]),
      ]),
    );
  }

  // Wiring

  ctx.onEnvChange(() => update());
  window.addEventListener('sh:secret-override', (e) => {
    if (e.detail.projectId === ctx.projectId) update();
  });
  update();
  return root;
}

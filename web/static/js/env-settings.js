// Env Setting tab, loaded on demand by project-detail.js.

import { api } from './api.js';
import { el, icon, kvEditor, openModal, confirmDialog, setBusy, setFieldErrors, clearFieldErrors, toast, toastError } from './ui.js';
import { highlight, variablesFor, SECRET_MASK } from './env-resolve.js';
import { fetchToken } from './try-it.js';

// Endpoints whose path looks like a login are listed first in the login helper.
const LOGIN_PATH_RE = /log-?in|sign-?in|auth|token|session/i;

// ctx.envs carries revealed secrets for developers and admins, masked ones for viewers.
export function renderEnvSettings(panel, ctx) {
  const editable = ctx.editable;
  const base = `/projects/${ctx.projectId}/environments`;
  let selectedId = ctx.activeEnv ? ctx.activeEnv.id : null;
  let original = ''; // snapshot of the saved draft, to detect unsaved changes
  let dirty = false;

  // Layout

  const pills = el('div', { class: 'flex flex-wrap items-center gap-1 rounded-lg bg-slate-100 p-1', role: 'tablist', 'aria-label': 'Environments' });
  const activeTarget = el('span', { class: 'truncate font-mono text-code-md text-ink' });
  const addBtn = editable
    ? el('div', { class: 'flex shrink-0 items-center gap-2' }, [
      el('button', { type: 'button', class: 'btn btn-secondary btn-sm', onclick: () => openImport() }, [icon('upload_file'), 'Import']),
      el('button', { type: 'button', class: 'btn btn-secondary btn-sm', onclick: () => openAddModal() }, [icon('add'), 'Add Environment']),
    ])
    : null;
  const topCard = el('div', { class: 'card flex flex-col justify-between gap-3 p-3 lg:flex-row lg:items-center' }, [
    pills,
    el('div', { class: 'flex min-w-0 items-center gap-3' }, [
      el('span', { class: 'flex min-w-0 items-center gap-2 rounded border border-line bg-canvas px-2.5 py-1 text-body-sm text-slate-500' }, [
        'Active target:',
        activeTarget,
        el('span', { class: 'dot bg-emerald-500', 'aria-hidden': 'true' }),
      ]),
      addBtn,
    ]),
  ]);

  // Name and base URL
  const nameInput = el('input', { id: 'env-name', name: 'env_name', class: 'input', maxlength: '50', readonly: !editable, autocomplete: 'off' });
  const schemeSelect = el('select', { class: 'select w-28 shrink-0 rounded-r-none', 'aria-label': 'Protocol', disabled: !editable }, [
    el('option', { value: 'https', text: 'HTTPS' }),
    el('option', { value: 'http', text: 'HTTP' }),
  ]);
  const hostInput = el('input', {
    id: 'env-base-url',
    name: 'base_url',
    class: 'input input-mono -ml-px rounded-l-none',
    placeholder: 'api.example.com/v1',
    readonly: !editable,
    spellcheck: 'false',
    autocomplete: 'off',
  });
  const resolvedUrl = el('code', { class: 'min-w-0 truncate font-mono text-code-md text-ink' });
  // Shown when the Base URL and a {{baseUrl}}-style variable disagree (see syncBaseURL).
  const baseSyncNote = el('div', { class: 'mt-2 flex flex-wrap items-center gap-2 rounded-lg border border-rose-200 bg-rose-50 px-3 py-2 text-body-sm text-rose-700', role: 'status', hidden: true });
  const envActions = el('div', { class: 'flex flex-wrap items-center gap-2' });

  const serverCard = el('section', { class: 'card p-5', 'aria-labelledby': 'env-server-title' }, [
    el('div', { class: 'flex flex-wrap items-start justify-between gap-3' }, [
      el('div', { class: 'flex items-start gap-3' }, [
        el('span', { class: 'grid h-10 w-10 shrink-0 place-items-center rounded-lg bg-indigo-50 text-indigo-600' }, icon('dns')),
        el('div', {}, [
          el('h2', { id: 'env-server-title', class: 'text-headline-sm text-ink', text: 'Target server' }),
          el('p', { class: 'text-body-sm text-slate-500', text: 'Try It Out sends every request of this project to this base URL.' }),
        ]),
      ]),
      envActions,
    ]),
    el('div', { class: 'mt-5 grid gap-4 md:grid-cols-[minmax(0,240px)_1fr]' }, [
      el('div', {}, [el('label', { class: 'label', for: 'env-name', text: 'Environment name' }), nameInput, el('p', { class: 'field-error', hidden: true, dataset: { errorFor: 'env_name' } })]),
      el('div', {}, [
        el('label', { class: 'label', for: 'env-base-url', text: 'Base URL' }),
        el('div', { class: 'flex' }, [schemeSelect, hostInput]),
        el('p', { class: 'field-error', hidden: true, dataset: { errorFor: 'base_url' } }),
        baseSyncNote,
      ]),
    ]),
    el('div', { class: 'mt-4 flex min-w-0 items-center gap-2 rounded-lg border border-line bg-canvas px-3 py-2 text-body-sm text-slate-500' }, [
      icon('link', 'text-[16px] text-slate-400'),
      el('span', { class: 'shrink-0', text: 'Resolved:' }),
      resolvedUrl,
    ]),
  ]);

  // Variables and headers
  const varCount = el('span', { class: 'badge badge-neutral' });
  const varsHost = el('div');
  const headersHost = el('div');
  const headerCount = el('span', { class: 'badge badge-neutral' });
  let variables;
  let headers;

  const varsCard = el('section', { class: 'card p-5', 'aria-labelledby': 'env-vars-title' }, [
    el('div', { class: 'mb-4 flex flex-wrap items-start justify-between gap-3' }, [
      el('div', {}, [
        el('div', { class: 'flex items-center gap-2' }, [el('h2', { id: 'env-vars-title', class: 'text-headline-sm text-ink', text: 'Variables' }), varCount]),
        el('p', { class: 'mt-0.5 text-body-sm text-slate-500' }, [
          'Use them as ',
          el('code', { class: 'tok-var font-mono text-code-sm', text: '{{name}}' }),
          ' in the base URL, paths, headers and bodies. Secret values are hidden from viewers and never exported.',
        ]),
      ]),
    ]),
    varsHost,
  ]);
  const headersCard = el('section', { class: 'card p-5', 'aria-labelledby': 'env-headers-title' }, [
    el('div', { class: 'mb-4' }, [
      el('div', { class: 'flex items-center gap-2' }, [el('h2', { id: 'env-headers-title', class: 'text-headline-sm text-ink', text: 'Default headers' }), headerCount]),
      el('p', { class: 'mt-0.5 text-body-sm text-slate-500', text: 'Added to every Try It Out request in this environment. An endpoint’s own headers take precedence.' }),
    ]),
    headersHost,
  ]);

  // Login helper: which endpoint returns a token, where the token is in its response, and the
  // variable it fills. Try It Out then offers "Get token". The token only lives in the browser tab.
  const loginEndpoint = el('select', { id: 'env-auth-endpoint', class: 'select', disabled: !editable });
  const tokenPath = el('input', { id: 'env-auth-path', class: 'input input-mono', placeholder: 'access_token', maxlength: '200', readonly: !editable, spellcheck: 'false', autocomplete: 'off' });
  const tokenVar = el('input', { id: 'env-auth-var', class: 'input input-mono', placeholder: 'token', maxlength: '100', readonly: !editable, spellcheck: 'false', autocomplete: 'off', list: 'env-auth-vars' });
  const tokenVarList = el('datalist', { id: 'env-auth-vars' });
  const loginFields = el('div', { class: 'mt-4 grid gap-4 md:grid-cols-2' }, [
    el('div', {}, [
      el('label', { class: 'label', for: 'env-auth-path', text: 'Token path in the response' }),
      tokenPath,
      el('p', { class: 'field-error', hidden: true, dataset: { errorFor: 'auth.token_path' } }),
      el('p', { class: 'mt-1 text-body-sm text-slate-500' }, ['For example ', el('code', { class: 'font-mono text-code-sm', text: 'data.access_token' }), ' or ', el('code', { class: 'font-mono text-code-sm', text: 'items[0].token' }), '.']),
    ]),
    el('div', {}, [
      el('label', { class: 'label', for: 'env-auth-var', text: 'Variable to fill' }),
      tokenVar,
      tokenVarList,
      el('p', { class: 'field-error', hidden: true, dataset: { errorFor: 'auth.variable' } }),
      el('p', { class: 'mt-1 text-body-sm text-slate-500' }, ['Refer to it as ', el('code', { class: 'tok-var font-mono text-code-sm', text: '{{token}}' }), ', e.g. in an Authorization header.']),
    ]),
  ]);
  const loginTestBtn = el('button', { type: 'button', class: 'btn btn-secondary btn-sm', onclick: () => testLogin() }, [
    el('span', { class: 'material-symbols-outlined', dataset: { icon: '' }, 'aria-hidden': 'true', text: 'key' }),
    el('span', { dataset: { label: '' }, text: 'Get token now' }),
  ]);
  const loginCard = el('section', { class: 'card p-5', 'aria-labelledby': 'env-auth-title' }, [
    el('div', { class: 'flex flex-wrap items-start justify-between gap-3' }, [
      el('div', { class: 'flex items-start gap-3' }, [
        el('span', { class: 'grid h-10 w-10 shrink-0 place-items-center rounded-lg bg-indigo-50 text-indigo-600' }, icon('login')),
        el('div', {}, [
          el('h2', { id: 'env-auth-title', class: 'text-headline-sm text-ink', text: 'Login helper' }),
          el('p', { class: 'max-w-2xl text-body-sm text-slate-500', text: 'Try It Out can call your login endpoint (with its example body and these variables) and put the token it returns into a variable. The token stays in that browser tab and is never saved to Swagger Hub.' }),
        ]),
      ]),
      loginTestBtn,
    ]),
    el('div', { class: 'mt-5' }, [
      el('label', { class: 'label', for: 'env-auth-endpoint', text: 'Login endpoint' }),
      loginEndpoint,
      el('p', { class: 'field-error', hidden: true, dataset: { errorFor: 'auth.endpoint_id' } }),
    ]),
    loginFields,
  ]);

  // Save bar
  const saveStatus = el('span', { class: 'flex items-center gap-2 text-body-md text-slate-500' });
  const discardBtn = el('button', { type: 'button', class: 'btn btn-secondary', onclick: () => discard() }, 'Discard');
  const saveBtn = el('button', { type: 'button', class: 'btn btn-primary', onclick: () => save() }, [
    el('span', { class: 'material-symbols-outlined', dataset: { icon: '' }, 'aria-hidden': 'true', text: 'save' }),
    el('span', { dataset: { label: '' }, text: 'Save Environment' }),
  ]);
  const saveBar = editable
    ? el('div', { class: 'sticky bottom-4 z-20 flex flex-col items-stretch justify-between gap-3 rounded-xl border border-line bg-white/95 px-4 py-3 shadow-overlay backdrop-blur sm:flex-row sm:items-center' }, [
        saveStatus,
        el('div', { class: 'flex justify-end gap-2' }, [discardBtn, saveBtn]),
      ])
    : el('p', { class: 'flex items-center gap-2 rounded-lg border border-line bg-white px-4 py-3 text-body-sm text-slate-500' }, [
        icon('visibility', 'text-[16px]'),
        'You have read-only access. Ask a developer or admin to change environments.',
      ]);

  const form = el('div', { class: 'space-y-5' }, [serverCard, varsCard, headersCard, loginCard, saveBar]);
  panel.replaceChildren(el('div', { class: 'space-y-5' }, [topCard, form]));

  // Rendering

  const selected = () => ctx.envs.find((e) => e.id === selectedId) || ctx.activeEnv;

  function renderPills() {
    const current = selected();
    pills.replaceChildren(
      ...ctx.envs.map((e) =>
        el(
          'button',
          {
            type: 'button',
            role: 'tab',
            'aria-selected': String(current && e.id === current.id),
            class: 'flex items-center gap-2 rounded-md px-3 py-1.5 text-body-md text-slate-600 transition-colors hover:text-ink aria-selected:bg-white aria-selected:font-medium aria-selected:text-ink aria-selected:shadow-subtle',
            onclick: () => select(e.id),
          },
          [el('span', { class: `dot ${e.is_active ? 'bg-emerald-500' : 'bg-slate-300'}`, 'aria-hidden': 'true' }), e.env_name, e.is_active ? el('span', { class: 'text-body-sm text-emerald-700', text: '(Active)' }) : null],
        ),
      ),
    );
    const active = ctx.activeEnv;
    activeTarget.textContent = active ? active.base_url || '(no base URL)' : '—';
    renderEnvActions();
  }

  function renderEnvActions() {
    const e = selected();
    if (!e) return envActions.replaceChildren();
    // Native replaceChildren prints a null child as "null", hence the filter.
    envActions.replaceChildren(...[
      e.is_active
        ? el('span', { class: 'badge badge-success' }, [icon('check', 'text-[14px]'), 'Active environment'])
        : el('button', { type: 'button', class: 'btn btn-secondary btn-sm', onclick: () => activate(e) }, [icon('radio_button_checked'), 'Set as active']),
      editable && ctx.envs.length > 1
        ? el('button', { type: 'button', class: 'btn btn-ghost btn-sm text-rose-600 hover:!bg-rose-50 hover:!text-rose-700', onclick: () => remove(e) }, [icon('delete'), 'Delete'])
        : null,
    ].filter(Boolean));
  }

  function splitURL(url) {
    const m = /^(https?):\/\/(.*)$/i.exec(url || '');
    return m ? { scheme: m[1].toLowerCase(), host: m[2] } : { scheme: 'https', host: url || '' };
  }

  function currentBaseURL() {
    const host = hostInput.value.trim().replace(/^https?:\/\//i, '');
    return host ? `${schemeSelect.value}://${host}` : '';
  }

  function draftVars() {
    return variablesFor({ variables: variables ? variables.getRows() : [] });
  }

  function previewValue(value) {
    return value.includes('{{') ? highlight(value, draftVars()) : null;
  }

  function loadDraft() {
    const e = selected();
    clearFieldErrors(form);
    if (!e) {
      form.hidden = true;
      return;
    }
    form.hidden = false;
    nameInput.value = e.env_name;
    const { scheme, host } = splitURL(e.base_url);
    schemeSelect.value = scheme;
    hostInput.value = host;

    variables = kvEditor(
      (e.variables || []).map((v) => ({ ...v, revealed: !v.secret })),
      {
        secret: true,
        copy: true,
        mask: SECRET_MASK,
        name: 'variables',
        keyLabel: 'Variable',
        keyPlaceholder: 'customer_id',
        rowName: 'variable',
        readOnly: !editable,
        emptyText: 'No variables yet.',
        keyWidth: 'w-[30%]',
        onChange: changed,
      },
    );
    headers = kvEditor((e.default_headers || []).map((h) => ({ ...h })), {
      enabled: true,
      name: 'default_headers',
      keyLabel: 'Header',
      keyPlaceholder: 'Accept',
      valuePlaceholder: 'application/json',
      rowName: 'header',
      readOnly: !editable,
      emptyText: 'No default headers.',
      keyWidth: 'w-[30%]',
      preview: previewValue,
      onChange: changed,
    });
    varsHost.replaceChildren(variables.element);
    headersHost.replaceChildren(headers.element);
    loadLogin(e.auth);
    resetBaseSync();
    original = snapshot();
    changed();
  }

  function snapshot() {
    return JSON.stringify({ name: nameInput.value.trim(), base: currentBaseURL(), vars: variables.getRows(), headers: headers.getRows(), auth: draftAuth() });
  }

  // Login helper

  function loadLogin(auth) {
    const eps = [...(ctx.endpoints || [])].sort((a, b) =>
      Number(LOGIN_PATH_RE.test(b.path)) - Number(LOGIN_PATH_RE.test(a.path)) || a.path.localeCompare(b.path) || a.method.localeCompare(b.method));
    const current = auth && auth.endpoint_id;
    const missing = current && !eps.some((ep) => ep.id === current);
    loginEndpoint.replaceChildren(
      el('option', { value: '', text: 'Off: no login helper' }),
      ...eps.map((ep) => el('option', { value: ep.id, text: `${ep.method} ${ep.path}${ep.summary ? ` · ${ep.summary}` : ''}` })),
      ...(missing ? [el('option', { value: current, text: '(removed endpoint)' })] : []),
    );
    loginEndpoint.value = current ? String(current) : '';
    tokenPath.value = (auth && auth.token_path) || '';
    tokenVar.value = (auth && auth.variable) || '';
    renderLogin();
  }

  function draftAuth() {
    const id = Number(loginEndpoint.value);
    if (!id) return null;
    return { endpoint_id: id, token_path: tokenPath.value.trim(), variable: tokenVar.value.trim() };
  }

  function renderLogin() {
    const on = !!Number(loginEndpoint.value);
    loginFields.hidden = !on;
    const saved = selected() && selected().auth;
    // Viewers only see the helper when one is set up.
    loginCard.hidden = !editable && !(saved && saved.endpoint_id);
    loginTestBtn.hidden = !saved || !saved.endpoint_id;
    if (variables) {
      tokenVarList.replaceChildren(...variables.getRows().filter((r) => r.key).map((r) => el('option', { value: r.key })));
    }
  }

  async function testLogin() {
    if (dirty) {
      toast('info', 'Save the environment first, then get a token.');
      return;
    }
    const done = setBusy(loginTestBtn, 'Logging in…');
    try {
      const { variable } = await fetchToken(ctx, selected());
      toast('success', `Got a fresh {{${variable}}} for this browser tab. Try It Out uses it now.`);
    } catch (err) {
      toast('error', err.message);
    } finally {
      done();
    }
  }

  loginEndpoint.addEventListener('change', () => {
    if (Number(loginEndpoint.value)) {
      if (!tokenPath.value.trim()) tokenPath.value = 'access_token';
      if (!tokenVar.value.trim()) tokenVar.value = 'token';
    }
    renderLogin();
    changed();
  });
  for (const input of [tokenPath, tokenVar]) input.addEventListener('input', changed);

  // Base URL and {{baseUrl}}

  // Imports keep the base URL twice: in the Base URL field (what Try It Out uses) and as a
  // baseUrl / base_url variable (what Postman requests refer to). While the two match, editing
  // one updates the other. When they already differ, a note offers to copy the variable over.
  const BASE_KEYS = ['base_url', 'baseUrl', 'baseURL', 'BASE_URL'];
  let lastBase = '';
  let lastBaseVar = null; // the base variable's value at the last check; null when there is none
  let syncingBase = false;

  const normURL = (v) => (v || '').trim().replace(/\/+$/, '');
  const isHttp = (v) => /^https?:\/\/\S+$/i.test((v || '').trim());

  function baseVarRow(rows) {
    for (const key of BASE_KEYS) {
      const i = rows.findIndex((r) => r.key === key);
      if (i >= 0) return { i, key, value: rows[i].value };
    }
    return null;
  }

  function setBaseURL(url) {
    const { scheme, host } = splitURL(normURL(url));
    schemeSelect.value = scheme;
    hostInput.value = host;
  }

  function resetBaseSync() {
    lastBase = currentBaseURL();
    const bv = variables ? baseVarRow(variables.getRows()) : null;
    lastBaseVar = bv ? bv.value : null;
  }

  function syncBaseURL() {
    if (syncingBase || !variables) return;
    const rows = variables.getRows();
    const bv = baseVarRow(rows);
    const base = currentBaseURL();
    if (editable && bv && lastBaseVar !== null && normURL(lastBaseVar) === normURL(lastBase)) {
      if (bv.value !== lastBaseVar && isHttp(bv.value)) {
        setBaseURL(bv.value); // the variable was edited: the Base URL follows
      } else if (base !== lastBase && normURL(bv.value) !== normURL(base)) {
        rows[bv.i] = { ...rows[bv.i], value: base }; // the Base URL was edited: the variable follows
        syncingBase = true;
        variables.setRows(rows);
        syncingBase = false;
      }
    }
    resetBaseSync();
    renderBaseNote();
  }

  function renderBaseNote() {
    const bv = variables ? baseVarRow(variables.getRows()) : null;
    const drift = !!bv && isHttp(bv.value) && normURL(bv.value) !== normURL(currentBaseURL());
    baseSyncNote.hidden = !drift;
    if (!drift) {
      baseSyncNote.replaceChildren();
      return;
    }
    baseSyncNote.replaceChildren(...[
      icon('sync_problem', 'text-[16px]'),
      el('span', { class: 'min-w-0 flex-1' }, [
        'Variable ',
        el('code', { class: 'font-mono text-code-sm', text: `{{${bv.key}}}` }),
        ' is ',
        el('code', { class: 'break-all font-mono text-code-sm', text: bv.value }),
        ', but Try It Out uses the Base URL above.',
      ]),
      editable
        ? el('button', { type: 'button', class: 'btn btn-secondary btn-sm', onclick: () => { setBaseURL(bv.value); changed(); } }, `Use {{${bv.key}}}`)
        : null,
    ].filter(Boolean));
  }

  function changed() {
    if (!variables || !headers) return;
    syncBaseURL();
    const rows = variables.getRows();
    renderLogin();
    varCount.textContent = `${rows.length} variable${rows.length === 1 ? '' : 's'}`;
    const hs = headers.getRows();
    headerCount.textContent = `${hs.filter((h) => h.enabled).length} of ${hs.length} enabled`;
    const resolved = currentBaseURL();
    resolvedUrl.replaceChildren(resolved ? highlight(resolved, draftVars()) : el('span', { class: 'text-slate-400', text: 'No base URL — Try It Out cannot send requests.' }));
    dirty = editable && snapshot() !== original;
    saveStatus.replaceChildren(
      dirty
        ? el('span', { class: 'flex items-center gap-2 font-medium text-ink' }, [el('span', { class: 'dot h-2 w-2 bg-indigo-500', 'aria-hidden': 'true' }), 'Unsaved changes'])
        : el('span', { class: 'flex items-center gap-2' }, [icon('check_circle', 'text-[18px] text-emerald-600'), `${selected()?.env_name || 'Environment'} is saved`]),
    );
    discardBtn.disabled = !dirty;
    saveBtn.disabled = !dirty;
  }

  for (const input of [nameInput, hostInput]) input.addEventListener('input', changed);
  schemeSelect.addEventListener('change', changed);
  // Pasting a full URL into the host field picks the scheme too.
  hostInput.addEventListener('change', () => {
    const m = /^(https?):\/\/(.*)$/i.exec(hostInput.value.trim());
    if (m) {
      schemeSelect.value = m[1].toLowerCase();
      hostInput.value = m[2];
      changed();
    }
  });

  // Actions

  async function confirmLeave() {
    if (!dirty) return true;
    return confirmDialog({ title: 'Discard unsaved changes?', message: `Your changes to ${selected().env_name} have not been saved.`, confirmText: 'Discard changes', danger: true });
  }

  async function select(id) {
    if (id === selectedId) return;
    if (!(await confirmLeave())) return;
    selectedId = id;
    renderPills();
    loadDraft();
  }

  function discard() {
    loadDraft();
    toast('info', 'Changes discarded.');
  }

  async function save() {
    const e = selected();
    clearFieldErrors(form);
    variables.setErrors({});
    headers.setErrors({});
    const payload = { env_name: nameInput.value.trim(), base_url: currentBaseURL(), variables: variables.getRows(), default_headers: headers.getRows(), auth: draftAuth() };
    const restore = setBusy(saveBtn, 'Saving…');
    try {
      await api.put(`${base}/${e.id}`, payload);
      await ctx.reloadEnvs(); // re-fetch with revealed values; also refreshes Try It Out panels
      dirty = false;
      renderPills();
      loadDraft();
      toast('success', `Saved ${payload.env_name}.`);
    } catch (err) {
      restore();
      changed();
      if (err.fields && Object.keys(err.fields).length) {
        setFieldErrors(form, err.fields);
        variables.setErrors(err.fields);
        headers.setErrors(err.fields);
        toast('error', 'Please fix the highlighted fields.');
      } else {
        toastError(err);
      }
      return;
    }
    restore();
    changed();
  }

  async function activate(e) {
    try {
      await api.post(`${base}/${e.id}/activate`);
      ctx.envs.forEach((x) => {
        x.is_active = x.id === e.id;
      });
      ctx.preferredId = null; // an explicit choice replaces the user's default environment
      ctx.envChanged();
      toast('success', `${e.env_name} is now the active environment.`);
    } catch (err) {
      toastError(err);
    }
  }

  async function remove(e) {
    const ok = await confirmDialog({
      title: `Delete ${e.env_name}?`,
      message: `Its base URL, ${(e.variables || []).length} variables and default headers will be deleted. This can’t be undone.`,
      confirmText: 'Delete environment',
      danger: true,
    });
    if (!ok) return;
    try {
      await api.del(`${base}/${e.id}`);
      dirty = false;
      await ctx.reloadEnvs();
      selectedId = ctx.activeEnv ? ctx.activeEnv.id : null;
      renderPills();
      loadDraft();
      toast('success', `Deleted ${e.env_name}.`);
    } catch (err) {
      toastError(err);
    }
  }

  // Import Environment modal (env-import.js)

  async function openImport() {
    if (!(await confirmLeave())) return;
    try {
      const { openEnvImportModal } = await import('./env-import.js');
      openEnvImportModal(ctx, {
        selectedId,
        onDone: async (envId) => {
          dirty = false;
          await ctx.reloadEnvs();
          selectedId = envId;
          renderPills();
          loadDraft();
        },
      });
    } catch (err) {
      toastError(err, 'Could not open the import dialog.');
    }
  }

  // Add Environment modal

  function openAddModal() {
    const name = el('input', { id: 'new-env-name', name: 'env_name', class: 'input', maxlength: '50', placeholder: 'QA', autocomplete: 'off', required: true });
    const scheme = el('select', { class: 'select w-28 shrink-0 rounded-r-none', 'aria-label': 'Protocol' }, [el('option', { value: 'https', text: 'HTTPS' }), el('option', { value: 'http', text: 'HTTP' })]);
    const host = el('input', { id: 'new-env-url', name: 'base_url', class: 'input input-mono -ml-px rounded-l-none', placeholder: 'qa.api.example.com/v1', spellcheck: 'false', autocomplete: 'off' });
    const clone = el('select', { id: 'new-env-clone', name: 'clone_from', class: 'select' }, [
      el('option', { value: '', text: 'Start empty' }),
      ...ctx.envs.map((e) => el('option', { value: e.id, text: `Copy variables and headers from ${e.env_name}` })),
    ]);
    const submit = el('button', { type: 'submit', class: 'btn btn-primary' }, [
      el('span', { class: 'material-symbols-outlined', dataset: { icon: '' }, 'aria-hidden': 'true', text: 'add_circle' }),
      el('span', { dataset: { label: '' }, text: 'Create environment' }),
    ]);
    const presets = el('div', { class: 'flex flex-wrap gap-1.5' }, ['Development', 'QA', 'Staging', 'Production', 'Sandbox']
      .filter((n) => !ctx.envs.some((e) => e.env_name.toLowerCase() === n.toLowerCase()))
      .map((n) => el('button', { type: 'button', class: 'chip', onclick: () => { name.value = n; name.focus(); } }, n)));

    const formEl = el('form', { class: 'modal-panel max-w-xl overflow-hidden', role: 'dialog', 'aria-modal': 'true', 'aria-labelledby': 'add-env-title', novalidate: true }, [
      el('div', { class: 'aurora-strip' }),
      el('div', { class: 'flex items-start gap-4 px-6 pb-4 pt-5' }, [
        el('span', { class: 'grid h-10 w-10 shrink-0 place-items-center rounded-lg bg-indigo-50 text-indigo-600' }, icon('dns')),
        el('div', { class: 'min-w-0 flex-1' }, [
          el('h2', { id: 'add-env-title', class: 'text-headline-md text-ink', text: 'Add environment' }),
          el('p', { class: 'mt-1 text-body-md text-slate-500', text: 'A base URL plus its own variables and default headers for Try It Out.' }),
        ]),
        el('button', { type: 'button', class: 'btn btn-ghost btn-sm btn-icon', dataset: { close: '' }, 'aria-label': 'Close' }, icon('close')),
      ]),
      el('div', { class: 'space-y-4 px-6 pb-6' }, [
        el('div', {}, [
          el('label', { class: 'label', for: 'new-env-name', text: 'Environment name' }),
          name,
          el('p', { class: 'field-error', hidden: true, dataset: { errorFor: 'env_name' } }),
          presets.childElementCount ? el('div', { class: 'mt-2 flex items-center gap-2' }, [el('span', { class: 'text-body-sm text-slate-500', text: 'Suggestions:' }), presets]) : null,
        ]),
        el('div', {}, [
          el('label', { class: 'label', for: 'new-env-url', text: 'Base URL' }),
          el('div', { class: 'flex' }, [scheme, host]),
          el('p', { class: 'field-error', hidden: true, dataset: { errorFor: 'base_url' } }),
          el('p', { class: 'mt-1 text-body-sm text-slate-500', text: 'Leave empty to copy it from the environment you clone.' }),
        ]),
        el('div', {}, [el('label', { class: 'label', for: 'new-env-clone', text: 'Variables and headers' }), clone, el('p', { class: 'field-error', hidden: true, dataset: { errorFor: 'clone_from' } })]),
      ]),
      el('div', { class: 'flex justify-end gap-2 border-t border-line bg-canvas px-6 py-3' }, [el('button', { type: 'button', class: 'btn btn-secondary', dataset: { close: '' } }, 'Cancel'), submit]),
    ]);
    const root = el('div', { class: 'fixed inset-0 z-50 overflow-y-auto', hidden: true }, [
      el('div', { class: 'modal-backdrop', dataset: { close: '' } }),
      el('div', { class: 'relative flex min-h-full items-start justify-center p-4 sm:p-10' }, formEl),
    ]);
    document.body.appendChild(root);
    const close = openModal(root, { initialFocus: name, onClose: () => root.remove() });

    host.addEventListener('change', () => {
      const m = /^(https?):\/\/(.*)$/i.exec(host.value.trim());
      if (m) {
        scheme.value = m[1].toLowerCase();
        host.value = m[2];
      }
    });

    formEl.addEventListener('submit', async (ev) => {
      ev.preventDefault();
      clearFieldErrors(formEl);
      if (!name.value.trim()) {
        setFieldErrors(formEl, { env_name: 'Give the environment a name.' });
        return;
      }
      const hostValue = host.value.trim().replace(/^https?:\/\//i, '');
      const payload = { env_name: name.value.trim(), base_url: hostValue ? `${scheme.value}://${hostValue}` : '', clone_from: clone.value ? Number(clone.value) : 0 };
      if (!(await confirmLeave())) return;
      const restore = setBusy(submit, 'Creating…');
      try {
        const created = await api.post(base, payload);
        dirty = false;
        await ctx.reloadEnvs();
        selectedId = created.id;
        close();
        renderPills();
        loadDraft();
        toast('success', `Created ${created.env_name}.`);
      } catch (err) {
        restore();
        if (err.fields && Object.keys(err.fields).length) setFieldErrors(formEl, err.fields);
        else if (err.status === 409) setFieldErrors(formEl, { env_name: 'An environment with this name already exists.' });
        else toastError(err);
      }
    });
  }

  // Wiring

  // The header's environment selector changes which one is active.
  ctx.onEnvChange(() => renderPills());

  window.addEventListener('beforeunload', (e) => {
    if (dirty) {
      e.preventDefault();
      e.returnValue = '';
    }
  });

  renderPills();
  loadDraft();
}


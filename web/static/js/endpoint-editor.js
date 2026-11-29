// Add/Edit endpoint modal on the API List tab. Everything the docs show can be edited here.
// Path parameters follow the {placeholders} in the path.

import { api } from './api.js';
import { el, icon, openModal, setBusy, setFieldErrors, clearFieldErrors, toast, toastError } from './ui.js';
import { userIndent } from './json-view.js';

const METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD', 'OPTIONS'];
const TYPES = ['string', 'integer', 'number', 'boolean', 'array', 'object'];
const CONTENT_TYPES = ['application/json', 'application/x-www-form-urlencoded', 'multipart/form-data', 'text/plain', 'application/xml'];

let uid = 0;

// Stored examples are parsed JSON, or a string for non-JSON bodies.
function exampleText(example, contentType) {
  if (example === undefined || example === null) return '';
  if (typeof example === 'string' && !/json/i.test(contentType || '')) return example;
  return JSON.stringify(example, null, userIndent());
}

// {name} placeholders only, not {{variables}}.
function pathPlaceholders(path) {
  const out = [];
  const re = /\{([^{}/]+)\}/g;
  let m;
  while ((m = re.exec(path))) {
    const before = path[m.index - 1];
    const after = path[m.index + m[0].length];
    if (before === '{' || after === '}') continue;
    if (!out.includes(m[1])) out.push(m[1]);
  }
  return out;
}

// ep is null to add an endpoint. tags are the existing tag names, for suggestions.
// onSaved(endpoint) runs after a successful save.
export function openEndpointEditor(ctx, ep, { tags = [], onSaved }) {
  const isNew = !ep;
  const id = `epe-${++uid}`;
  const src = ep || { method: 'GET', path: '/', folder_tag: '', summary: '', description: '', params: [], headers: [], responses: [{ status: '200', description: 'OK' }] };

  const method = el('select', { id: `${id}-method`, name: 'method', class: 'select w-32 shrink-0 rounded-r-none font-mono font-semibold' }, METHODS.map((m) => el('option', { value: m, text: m })));
  method.value = METHODS.includes(src.method) ? src.method : 'GET';
  const path = el('input', { id: `${id}-path`, name: 'path', class: 'input input-mono -ml-px rounded-l-none', value: src.path, placeholder: '/api/v1/orders/{order_id}', spellcheck: 'false', autocomplete: 'off' });
  const tagList = el('datalist', { id: `${id}-tags` }, tags.map((t) => el('option', { value: t })));
  const tag = el('input', { id: `${id}-tag`, name: 'folder_tag', class: 'input', value: src.folder_tag || '', placeholder: 'General', list: `${id}-tags`, maxlength: '100', autocomplete: 'off' });
  const summary = el('input', { id: `${id}-summary`, name: 'summary', class: 'input', value: src.summary || '', placeholder: 'Create an order', maxlength: '300', autocomplete: 'off' });
  const description = el('textarea', { id: `${id}-description`, name: 'description', class: 'textarea min-h-[88px]', rows: '3', placeholder: 'What the endpoint does, when to use it, anything callers should know.' });
  description.value = src.description || '';

  // Parameters and headers

  const params = rowsEditor({
    name: 'params',
    rows: (src.params || []).map((p) => ({ ...p, in: p.in === 'path' ? 'path' : 'query' })),
    addLabel: 'Add query parameter',
    newRow: () => ({ name: '', in: 'query', type: 'string', required: false, default: '', description: '' }),
    columns: [
      { key: 'name', label: 'Name', type: 'text', cls: 'w-[20%]', mono: true, placeholder: 'limit' },
      { key: 'in', label: 'In', type: 'select', cls: 'w-[13%]', options: [['query', 'query'], ['path', 'path']] },
      { key: 'type', label: 'Type', type: 'select', cls: 'w-[14%]', options: TYPES.map((t) => [t, t]) },
      { key: 'required', label: 'Req.', type: 'checkbox', cls: 'w-[7%]' },
      { key: 'default', label: 'Default', type: 'text', cls: 'w-[18%]', mono: true },
      { key: 'description', label: 'Description', type: 'text' },
    ],
  });
  const headers = rowsEditor({
    name: 'headers',
    rows: src.headers || [],
    addLabel: 'Add header',
    newRow: () => ({ name: '', type: 'string', required: false, default: '', description: '' }),
    columns: [
      { key: 'name', label: 'Header', type: 'text', cls: 'w-[24%]', mono: true, placeholder: 'X-Request-Id' },
      { key: 'required', label: 'Req.', type: 'checkbox', cls: 'w-[7%]' },
      { key: 'default', label: 'Default value', type: 'text', cls: 'w-[30%]', mono: true, placeholder: '{{token}}' },
      { key: 'description', label: 'Description', type: 'text' },
    ],
  });

  // Keep path parameters in step with the {placeholders} typed into the path.
  function syncPathParams() {
    const names = pathPlaceholders(path.value);
    const rows = params.getRows();
    const kept = rows.filter((r) => r.in !== 'path' || names.includes(r.name));
    for (const n of names) {
      if (!kept.some((r) => r.in === 'path' && r.name === n)) kept.push({ name: n, in: 'path', type: 'string', required: true, default: '', description: '' });
    }
    if (kept.length !== rows.length || kept.some((r, i) => r !== rows[i])) params.setRows(kept);
  }
  path.addEventListener('change', syncPathParams);
  path.addEventListener('blur', syncPathParams);

  // Request body

  const ctList = el('datalist', { id: `${id}-ct` }, CONTENT_TYPES.map((t) => el('option', { value: t })));
  const bodyType = el('input', { id: `${id}-body-ct`, name: 'body.content_type', class: 'input input-mono', list: `${id}-ct`, placeholder: 'application/json', autocomplete: 'off', value: src.body ? src.body.content_type || '' : '' });
  const bodyExample = el('textarea', { id: `${id}-body-ex`, name: 'body.example', class: 'textarea input-mono min-h-[180px] text-code-md', spellcheck: 'false', placeholder: '{\n  "sku": "A1",\n  "qty": 2\n}' });
  bodyExample.value = src.body ? exampleText(src.body.example, src.body.content_type) : '';

  // Responses

  const responsesHost = el('div', { class: 'space-y-3' });
  let responses = (src.responses || []).map((r) => ({ status: r.status, description: r.description || '', content_type: r.content_type || '', example: exampleText(r.example, r.content_type) }));
  function renderResponses() {
    responsesHost.replaceChildren(
      ...responses.map((r, i) => {
        const status = el('input', { name: `responses.${i}.status`, class: 'input input-mono w-24', value: r.status, placeholder: '200', 'aria-label': `Response ${i + 1} status` });
        const desc = el('input', { name: `responses.${i}.description`, class: 'input', value: r.description, placeholder: 'OK', 'aria-label': `Response ${i + 1} description` });
        const ct = el('input', { name: `responses.${i}.content_type`, class: 'input input-mono', value: r.content_type, list: `${id}-ct`, placeholder: 'application/json', 'aria-label': `Response ${i + 1} content type` });
        const ex = el('textarea', { name: `responses.${i}.example`, class: 'textarea input-mono min-h-[96px] text-code-md', spellcheck: 'false', placeholder: 'Example body (optional)', 'aria-label': `Response ${i + 1} example` });
        ex.value = r.example;
        status.addEventListener('input', () => { r.status = status.value; });
        desc.addEventListener('input', () => { r.description = desc.value; });
        ct.addEventListener('input', () => { r.content_type = ct.value; });
        ex.addEventListener('input', () => { r.example = ex.value; });
        return el('div', { class: 'rounded-lg border border-line bg-canvas p-3' }, [
          el('div', { class: 'grid gap-2 sm:grid-cols-[auto_1fr_220px_auto]' }, [
            status, desc, ct,
            el('button', { type: 'button', class: 'btn btn-ghost btn-sm btn-icon text-slate-400 hover:text-rose-600', 'aria-label': `Remove response ${r.status || i + 1}`, onclick: () => { responses.splice(i, 1); renderResponses(); } }, icon('delete')),
          ]),
          errorSlot(`responses.${i}.status`),
          errorSlot(`responses.${i}.description`),
          el('div', { class: 'mt-2' }, [ex, errorSlot(`responses.${i}.example`), formatButton(ex, () => ct.value)]),
        ]);
      }),
      el('button', { type: 'button', class: 'btn btn-ghost btn-sm', onclick: () => { responses.push({ status: '', description: '', content_type: 'application/json', example: '' }); renderResponses(); } }, [icon('add'), 'Add response']),
    );
  }
  renderResponses();

  // Layout

  const submit = el('button', { type: 'submit', class: 'btn btn-primary' }, [
    el('span', { class: 'material-symbols-outlined', dataset: { icon: '' }, 'aria-hidden': 'true', text: 'save' }),
    el('span', { dataset: { label: '' }, text: isNew ? 'Add endpoint' : 'Save endpoint' }),
  ]);
  const titleId = `${id}-title`;
  const form = el('form', { class: 'modal-panel max-w-5xl overflow-hidden', role: 'dialog', 'aria-modal': 'true', 'aria-labelledby': titleId, novalidate: true }, [
    el('div', { class: 'aurora-strip' }),
    el('div', { class: 'flex items-start gap-4 px-6 pb-4 pt-5' }, [
      el('span', { class: 'grid h-10 w-10 shrink-0 place-items-center rounded-lg bg-indigo-50 text-indigo-600' }, icon(isNew ? 'add_circle' : 'edit')),
      el('div', { class: 'min-w-0 flex-1' }, [
        el('h2', { id: titleId, class: 'truncate text-headline-md text-ink', text: isNew ? 'Add endpoint' : `Edit ${src.method} ${src.path}` }),
        el('p', { class: 'mt-1 text-body-md text-slate-500', text: isNew
          ? 'Document an endpoint the imported file doesn’t have.'
          : 'Changes show in the docs, Try It Out and exports. A later re-import asks whether to keep them.' }),
      ]),
      el('button', { type: 'button', class: 'btn btn-ghost btn-sm btn-icon', dataset: { close: '' }, 'aria-label': 'Close' }, icon('close')),
    ]),
    el('div', { class: 'max-h-[70vh] space-y-6 overflow-y-auto px-6 pb-6' }, [
      section('Endpoint', [
        el('div', {}, [
          el('label', { class: 'label', for: path.id, text: 'Method and path' }),
          el('div', { class: 'flex' }, [method, path]),
          errorSlot('method'),
          errorSlot('path'),
          el('p', { class: 'mt-1 text-body-sm text-slate-500' }, [
            'Relative to the environment’s Base URL. Write path parameters as ',
            el('code', { class: 'font-mono text-code-sm text-ink', text: '{order_id}' }),
            '; they are added under Parameters automatically.',
          ]),
        ]),
        el('div', { class: 'grid gap-4 md:grid-cols-[240px_1fr]' }, [
          el('div', {}, [el('label', { class: 'label', for: tag.id, text: 'Tag' }), tag, tagList, errorSlot('folder_tag')]),
          el('div', {}, [el('label', { class: 'label', for: summary.id, text: 'Summary' }), summary, errorSlot('summary')]),
        ]),
        el('div', {}, [el('label', { class: 'label', for: description.id, text: 'Description' }), description, errorSlot('description')]),
      ]),
      section('Parameters', [params.element], 'Path and query parameters. Defaults prefill Try It Out and may use {{variables}}.'),
      section('Headers', [headers.element], 'Sent with this endpoint in Try It Out, on top of the environment’s default headers.'),
      section('Request body', [
        el('div', { class: 'max-w-md' }, [el('label', { class: 'label', for: bodyType.id, text: 'Content type' }), bodyType, ctList, errorSlot('body.content_type')]),
        el('div', {}, [
          el('label', { class: 'label', for: bodyExample.id, text: 'Example body' }),
          bodyExample,
          errorSlot('body.example'),
          formatButton(bodyExample, () => bodyType.value),
        ]),
      ], 'Leave both empty for an endpoint without a body. JSON examples must be valid JSON and may use {{variables}} inside strings.'),
      section('Responses', [responsesHost], 'One entry per status code, such as 200, 404 or default.'),
    ]),
    el('div', { class: 'flex justify-end gap-2 border-t border-line bg-canvas px-6 py-3' }, [el('button', { type: 'button', class: 'btn btn-secondary', dataset: { close: '' } }, 'Cancel'), submit]),
  ]);
  const root = el('div', { class: 'fixed inset-0 z-50 overflow-y-auto', hidden: true }, [
    el('div', { class: 'modal-backdrop', dataset: { close: '' } }),
    el('div', { class: 'relative flex min-h-full items-start justify-center p-4 sm:p-8' }, form),
  ]);
  document.body.appendChild(root);
  const close = openModal(root, { initialFocus: isNew ? path : summary, onClose: () => root.remove() });
  if (isNew) path.setSelectionRange(path.value.length, path.value.length);

  // Save

  form.addEventListener('submit', async (ev) => {
    ev.preventDefault();
    syncPathParams();
    clearFieldErrors(form);
    const bodyCt = bodyType.value.trim();
    const bodyEx = bodyExample.value.trim();
    const payload = {
      method: method.value,
      path: path.value.trim(),
      folder_tag: tag.value.trim(),
      summary: summary.value.trim(),
      description: description.value.trim(),
      params: params.getRows().map((r) => ({ name: r.name.trim(), in: r.in, type: r.type, required: !!r.required, default: r.default, description: r.description })),
      headers: headers.getRows().map((r) => ({ name: r.name.trim(), type: r.type || 'string', required: !!r.required, default: r.default, description: r.description })),
      body: bodyCt || bodyEx ? { content_type: bodyCt, example: bodyEx } : null,
      responses: responses.map((r) => ({ status: r.status.trim(), description: r.description.trim(), content_type: r.content_type.trim(), example: r.example.trim() })),
    };
    if (!payload.path) {
      setFieldErrors(form, { path: 'Path is required.' });
      return;
    }
    const restore = setBusy(submit, 'Saving…');
    try {
      const saved = isNew
        ? await api.post(`/projects/${ctx.projectId}/endpoints`, payload)
        : await api.put(`/projects/${ctx.projectId}/endpoints/${ep.id}`, payload);
      close();
      await onSaved(saved);
      toast('success', isNew ? `Added ${saved.method} ${saved.path}.` : `Saved ${saved.method} ${saved.path}.`);
    } catch (err) {
      restore();
      if (err.fields && Object.keys(err.fields).length) {
        setFieldErrors(form, err.fields);
        const first = form.querySelector('.field-error:not([hidden])');
        if (first) first.scrollIntoView({ block: 'center', behavior: 'smooth' });
      } else {
        toastError(err);
      }
    }
  });
}

function section(title, children, hint) {
  return el('section', { class: 'space-y-3' }, [
    el('div', {}, [
      el('h3', { class: 'section-title', text: title }),
      hint ? el('p', { class: 'mt-0.5 text-body-sm text-slate-500', text: hint }) : null,
    ]),
    ...children,
  ]);
}

function errorSlot(name) {
  return el('p', { class: 'field-error', hidden: true, dataset: { errorFor: name } });
}

// Pretty-prints the textarea with the user's indent if it holds valid JSON.
function formatButton(textarea, contentType) {
  return el('div', { class: 'mt-1 flex justify-end' }, el('button', {
    type: 'button',
    class: 'btn btn-ghost btn-sm',
    onclick: () => {
      const text = textarea.value.trim();
      if (!text) return;
      if (contentType() && !/json/i.test(contentType())) {
        toast('info', 'Format works on JSON bodies only.');
        return;
      }
      try {
        textarea.value = JSON.stringify(JSON.parse(text), null, userIndent());
      } catch {
        toast('error', 'Not valid JSON yet, so it can’t be formatted.');
      }
    },
  }, [icon('format_align_left'), 'Format JSON']));
}

// A table of inputs for a list of objects. Inputs are named "<name>.<i>.<key>" so server field
// errors land next to them. Returns { element, getRows, setRows }.
function rowsEditor({ name, rows, columns, newRow, addLabel }) {
  let state = rows.map((r) => ({ ...newRow(), ...r }));
  const tbody = el('tbody');
  const element = el('div', {}, [
    el('div', { class: 'table-wrap' }, el('table', { class: 'table-base min-w-[640px] table-fixed' }, [
      el('thead', {}, el('tr', {}, [...columns.map((c) => el('th', { class: c.cls || '', text: c.label })), el('th', { class: 'w-10' }, el('span', { class: 'sr-only', text: 'Remove' }))])),
      tbody,
    ])),
    el('button', { type: 'button', class: 'btn btn-ghost btn-sm mt-2', onclick: () => { state.push(newRow()); render(); tbody.querySelector('tr:last-child input')?.focus(); } }, [icon('add'), addLabel]),
  ]);

  function render() {
    if (!state.length) {
      tbody.replaceChildren(el('tr', {}, el('td', { colspan: String(columns.length + 1), class: 'py-4 text-center text-body-sm text-slate-400', text: 'None yet.' })));
      return;
    }
    tbody.replaceChildren(...state.map((row, i) => el('tr', {}, [
      ...columns.map((c) => el('td', { class: 'align-top' }, [cell(row, i, c), errorSlot(`${name}.${i}.${c.key}`)])),
      el('td', { class: 'align-top' }, el('button', {
        type: 'button',
        class: 'btn btn-ghost btn-sm btn-icon text-slate-400 hover:text-rose-600',
        'aria-label': `Remove ${row.name || `row ${i + 1}`}`,
        onclick: () => { state.splice(i, 1); render(); },
      }, icon('delete'))),
    ])));
  }

  function cell(row, i, c) {
    const fieldName = `${name}.${i}.${c.key}`;
    const label = `${c.label} ${i + 1}`;
    if (c.type === 'checkbox') {
      const box = el('input', { type: 'checkbox', name: fieldName, class: 'mt-2.5 h-4 w-4 accent-indigo-600', 'aria-label': label });
      box.checked = !!row[c.key];
      box.disabled = c.key === 'required' && row.in === 'path'; // path parameters are always required
      box.addEventListener('change', () => { row[c.key] = box.checked; });
      return box;
    }
    if (c.type === 'select') {
      const select = el('select', { name: fieldName, class: 'select h-9 text-body-sm', 'aria-label': label }, c.options.map(([v, t]) => el('option', { value: v, text: t })));
      select.value = row[c.key] || c.options[0][0];
      select.addEventListener('change', () => {
        row[c.key] = select.value;
        if (c.key === 'in') {
          if (select.value === 'path') row.required = true;
          render();
        }
      });
      return select;
    }
    const input = el('input', {
      name: fieldName,
      class: `input h-9 text-body-sm ${c.mono ? 'input-mono' : ''}`.trim(),
      value: row[c.key] || '',
      placeholder: c.placeholder || '',
      'aria-label': label,
      spellcheck: 'false',
      autocomplete: 'off',
    });
    input.addEventListener('input', () => { row[c.key] = input.value; });
    return input;
  }

  render();
  return {
    element,
    getRows: () => state.map((r) => ({ ...r })),
    setRows(next) {
      state = next.map((r) => ({ ...newRow(), ...r }));
      render();
    },
  };
}

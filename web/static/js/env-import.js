// Import Environment modal. Reads a Postman environment export, previews what the server parsed,
// then creates a new environment from it or merges it into an existing one.

import { api } from './api.js';
import { el, icon, openModal, setBusy, setFieldErrors, clearFieldErrors, formatBytes, toast, toastError } from './ui.js';

const MAX_FILE = 900 * 1024; // the API accepts 1 MB request bodies, the JSON wrapper included

// ctx is the project page context (projectId, envs). selectedId, the environment open in the tab,
// is the default merge target. onDone(envId, summary) runs after a successful import.
export function openEnvImportModal(ctx, { selectedId, onDone }) {
  const url = `/projects/${ctx.projectId}/environments/import`;
  let raw = '';
  let parsed = null;

  const fileInput = el('input', { type: 'file', accept: '.json,application/json', class: 'sr-only', id: 'env-import-file', tabindex: '-1' });
  const drop = el('label', {
    for: 'env-import-file',
    tabindex: '0',
    class: 'flex cursor-pointer flex-col items-center justify-center gap-1 rounded-lg border-2 border-dashed border-line bg-canvas px-4 py-6 text-center transition-colors hover:border-indigo-300 aurora-ring',
  }, [
    el('span', { class: 'grid h-10 w-10 place-items-center rounded-full bg-indigo-50 text-indigo-600' }, icon('upload_file')),
    el('span', { class: 'text-label-md text-ink', text: 'Choose a file or drop it here' }),
    el('span', { class: 'text-body-sm text-slate-500', text: 'Postman environment export (.json), up to 900 KB' }),
  ]);
  const fileCard = el('div', { class: 'flex items-center gap-3 rounded-lg border border-line bg-white px-3 py-2', hidden: true });
  const dropError = el('p', { class: 'field-error', hidden: true, dataset: { errorFor: 'raw' } });
  const previewBox = el('div', { class: 'space-y-3', hidden: true, 'aria-live': 'polite' });

  const modeCreate = el('input', { type: 'radio', name: 'mode', value: 'create', class: 'mt-1 accent-indigo-600' });
  const modeMerge = el('input', { type: 'radio', name: 'mode', value: 'merge', class: 'mt-1 accent-indigo-600' });
  const nameInput = el('input', { id: 'env-import-name', name: 'env_name', class: 'input mt-2', maxlength: '50', autocomplete: 'off', placeholder: 'Environment name' });
  const targetSelect = el('select', { id: 'env-import-target', name: 'env_id', class: 'select mt-2' }, ctx.envs.map((e) => el('option', { value: e.id, text: e.env_name })));
  const mergeHint = el('p', {
    class: 'mt-2 text-body-sm text-slate-500',
    text: 'Matching variables take the value from the file and new ones are added. Variables only in the environment stay, and an empty value in the file keeps the stored one.',
  });
  const destination = el('fieldset', { class: 'space-y-3', hidden: true }, [
    el('legend', { class: 'label', text: 'Where to put it' }),
    el('label', { class: 'flex items-start gap-3 rounded-lg border border-line p-3 has-[:checked]:border-indigo-400 has-[:checked]:bg-indigo-50/40' }, [
      modeCreate,
      el('span', { class: 'min-w-0 flex-1' }, [
        el('span', { class: 'block text-label-md text-ink', text: 'Create a new environment' }),
        nameInput,
        el('p', { class: 'field-error', hidden: true, dataset: { errorFor: 'env_name' } }),
      ]),
    ]),
    el('label', { class: 'flex items-start gap-3 rounded-lg border border-line p-3 has-[:checked]:border-indigo-400 has-[:checked]:bg-indigo-50/40' }, [
      modeMerge,
      el('span', { class: 'min-w-0 flex-1' }, [
        el('span', { class: 'block text-label-md text-ink', text: 'Merge into an existing environment' }),
        targetSelect,
        el('p', { class: 'field-error', hidden: true, dataset: { errorFor: 'env_id' } }),
        mergeHint,
      ]),
    ]),
  ]);

  const submit = el('button', { type: 'submit', class: 'btn btn-primary', disabled: true }, [
    el('span', { class: 'material-symbols-outlined', dataset: { icon: '' }, 'aria-hidden': 'true', text: 'download_done' }),
    el('span', { dataset: { label: '' }, text: 'Import environment' }),
  ]);

  const form = el('form', { class: 'modal-panel max-w-2xl overflow-hidden', role: 'dialog', 'aria-modal': 'true', 'aria-labelledby': 'env-import-title', novalidate: true }, [
    el('div', { class: 'aurora-strip' }),
    el('div', { class: 'flex items-start gap-4 px-6 pb-4 pt-5' }, [
      el('span', { class: 'grid h-10 w-10 shrink-0 place-items-center rounded-lg bg-indigo-50 text-indigo-600' }, icon('upload_file')),
      el('div', { class: 'min-w-0 flex-1' }, [
        el('h2', { id: 'env-import-title', class: 'text-headline-md text-ink', text: 'Import environment' }),
        el('p', { class: 'mt-1 text-body-md text-slate-500', text: 'Bring in variables from a Postman environment export. A baseUrl or base_url variable becomes the Base URL.' }),
      ]),
      el('button', { type: 'button', class: 'btn btn-ghost btn-sm btn-icon', dataset: { close: '' }, 'aria-label': 'Close' }, icon('close')),
    ]),
    el('div', { class: 'max-h-[65vh] space-y-4 overflow-y-auto px-6 pb-6' }, [fileInput, drop, fileCard, dropError, previewBox, destination]),
    el('div', { class: 'flex justify-end gap-2 border-t border-line bg-canvas px-6 py-3' }, [el('button', { type: 'button', class: 'btn btn-secondary', dataset: { close: '' } }, 'Cancel'), submit]),
  ]);
  const root = el('div', { class: 'fixed inset-0 z-50 overflow-y-auto', hidden: true }, [
    el('div', { class: 'modal-backdrop', dataset: { close: '' } }),
    el('div', { class: 'relative flex min-h-full items-start justify-center p-4 sm:p-10' }, form),
  ]);
  document.body.appendChild(root);
  const close = openModal(root, { initialFocus: drop, onClose: () => root.remove() });

  const showError = (msg) => {
    dropError.textContent = msg;
    dropError.hidden = !msg;
  };

  function reset() {
    parsed = null;
    raw = '';
    previewBox.hidden = true;
    destination.hidden = true;
    submit.disabled = true;
    fileCard.hidden = true;
    drop.hidden = false;
  }

  async function loadFile(file) {
    clearFieldErrors(form);
    showError('');
    if (!file) return;
    if (file.size > MAX_FILE) {
      reset();
      showError(`The file is ${formatBytes(file.size)}; environment files can be at most 900 KB.`);
      return;
    }
    raw = await file.text();
    fileCard.replaceChildren(
      el('span', { class: 'grid h-9 w-9 shrink-0 place-items-center rounded bg-slate-100 text-slate-600' }, icon('data_object')),
      el('div', { class: 'min-w-0 flex-1' }, [
        el('p', { class: 'truncate text-label-md text-ink', text: file.name }),
        el('p', { class: 'text-body-sm text-slate-500', text: formatBytes(file.size) }),
      ]),
      el('button', { type: 'button', class: 'btn btn-ghost btn-sm', onclick: () => { reset(); fileInput.value = ''; drop.focus(); } }, 'Change'),
    );
    fileCard.hidden = false;
    drop.hidden = true;
    previewBox.hidden = false;
    previewBox.replaceChildren(el('p', { class: 'text-body-sm text-slate-500', text: 'Reading the file…' }));
    try {
      const res = await api.post(url, { raw, preview: true });
      parsed = res.file;
      renderPreview(parsed);
      pickDefaults(parsed);
      destination.hidden = false;
      submit.disabled = false;
    } catch (err) {
      parsed = null;
      previewBox.hidden = true;
      destination.hidden = true;
      submit.disabled = true;
      showError(err.message || 'Could not read this file.');
    }
  }

  fileInput.addEventListener('change', () => loadFile(fileInput.files[0]));
  drop.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      fileInput.click();
    }
  });
  ['dragenter', 'dragover'].forEach((type) => drop.addEventListener(type, (e) => {
    e.preventDefault();
    drop.classList.add('border-indigo-400', 'bg-indigo-50/50');
  }));
  ['dragleave', 'drop'].forEach((type) => drop.addEventListener(type, (e) => {
    e.preventDefault();
    drop.classList.remove('border-indigo-400', 'bg-indigo-50/50');
  }));
  drop.addEventListener('drop', (e) => loadFile(e.dataTransfer?.files?.[0]));

  function renderPreview(f) {
    const secrets = f.variables.filter((v) => v.secret).length;
    const rows = f.variables.map((v) => el('tr', {}, [
      el('td', { class: 'max-w-[180px] truncate font-mono text-code-md text-ink', title: v.key, text: v.key }),
      el('td', { class: 'max-w-[260px] truncate font-mono text-code-md text-slate-600', title: v.secret ? '' : v.value }, v.value
        ? (v.secret ? '••••••••' : v.value)
        : el('span', { class: 'font-sans text-body-sm italic text-slate-400', text: 'empty' })),
      el('td', { class: 'text-right' }, v.secret ? el('span', { class: 'badge badge-neutral' }, [icon('lock', 'text-[13px]'), 'Secret']) : null),
    ]));
    // Native replaceChildren would print a null child as the text "null", hence the filter.
    previewBox.replaceChildren(...[
      el('div', { class: 'grid gap-3 sm:grid-cols-3' }, [
        stat('Name in file', f.name || '(none)'),
        stat('Base URL', f.base_url || 'Not in the file', !f.base_url),
        stat('Variables', `${f.variables.length}${secrets ? ` · ${secrets} secret` : ''}`),
      ]),
      f.variables.length
        ? el('div', { class: 'table-wrap max-h-56 overflow-y-auto' }, el('table', { class: 'table-base' }, [
          el('thead', {}, el('tr', {}, [el('th', { text: 'Variable' }), el('th', { text: 'Value' }), el('th', {}, el('span', { class: 'sr-only', text: 'Secret' }))])),
          el('tbody', {}, rows),
        ]))
        : el('p', { class: 'rounded-lg border border-line bg-canvas px-3 py-2 text-body-sm text-slate-500', text: 'The file has no enabled variables.' }),
      f.warnings && f.warnings.length
        ? el('ul', { class: 'space-y-1 rounded-lg border border-line bg-canvas px-3 py-2 text-body-sm text-slate-600' },
          f.warnings.map((w) => el('li', { class: 'flex items-start gap-2' }, [icon('info', 'mt-0.5 text-[16px] text-indigo-500'), el('span', { text: w })])))
        : null,
    ].filter(Boolean));
  }

  function stat(label, value, muted = false) {
    return el('div', { class: 'min-w-0 rounded-lg border border-line bg-white px-3 py-2' }, [
      el('p', { class: 'text-[10px] font-medium uppercase tracking-wider text-slate-400', text: label }),
      el('p', { class: `mt-0.5 truncate ${muted ? 'text-body-sm text-slate-400' : 'font-mono text-code-md text-ink'}`, title: value, text: value }),
    ]);
  }

  // An environment with the same name as the file is the likely merge target; otherwise create.
  function pickDefaults(f) {
    const same = f.name && ctx.envs.find((e) => e.env_name.toLowerCase() === f.name.toLowerCase());
    nameInput.value = (f.name || 'Imported').slice(0, 50);
    if (same) {
      modeMerge.checked = true;
      targetSelect.value = String(same.id);
    } else {
      modeCreate.checked = true;
      if (selectedId) targetSelect.value = String(selectedId);
    }
    syncMode();
  }

  // Both inputs stay enabled because a disabled control inside a label swallows the click.
  // Using one selects its option instead.
  function syncMode() {
    clearFieldErrors(destination);
  }
  modeCreate.addEventListener('change', syncMode);
  modeMerge.addEventListener('change', syncMode);
  nameInput.addEventListener('focus', () => { modeCreate.checked = true; });
  targetSelect.addEventListener('focus', () => { modeMerge.checked = true; });
  targetSelect.addEventListener('change', () => { modeMerge.checked = true; });

  form.addEventListener('submit', async (ev) => {
    ev.preventDefault();
    if (!parsed) return;
    clearFieldErrors(form);
    showError('');
    const merge = modeMerge.checked;
    if (!merge && !nameInput.value.trim()) {
      setFieldErrors(form, { env_name: 'Give the environment a name.' });
      return;
    }
    const payload = merge
      ? { raw, mode: 'merge', env_id: Number(targetSelect.value) }
      : { raw, mode: 'create', env_name: nameInput.value.trim() };
    const restore = setBusy(submit, 'Importing…');
    try {
      const res = await api.post(url, payload);
      close();
      const env = res.environment;
      const message = merge
        ? `Merged into ${env.env_name}: ${res.added} added, ${res.updated} updated${res.kept ? `, ${res.kept} kept (empty in the file)` : ''}.`
        : `Created ${env.env_name} with ${res.added} ${res.added === 1 ? 'variable' : 'variables'}.`;
      await onDone(env.id);
      toast('success', message);
    } catch (err) {
      restore();
      if (err.fields && Object.keys(err.fields).length) {
        if (err.fields.raw) showError(err.fields.raw);
        setFieldErrors(form, err.fields);
      } else if (err.status === 409) {
        setFieldErrors(form, { env_name: 'An environment with this name already exists. Pick another name or merge into it.' });
      } else {
        toastError(err);
      }
    }
  });
}

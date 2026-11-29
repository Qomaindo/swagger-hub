// Import API dialog: upload a file or paste JSON, preview it, then create or update a project.
// Loaded on demand by shell.js.

import { api, canEdit } from './api.js';
import { el, icon, methodPills, formatBytes, debounce, openModal, setFieldErrors, clearFieldErrors, setBusy, flash, toastError } from './ui.js';

const MAX_SIZE = 25 * 1024 * 1024;
const FORMAT_LABELS = { postman: 'Postman Collection', openapi: 'OpenAPI 3', swagger2: 'Swagger 2.0' };
const MAX_WARNINGS = 5;

let modal;
let form;
let nodes;
let close = null;
let state;

function freshState() {
  return {
    mode: 'create',
    tab: 'file',
    file: null,
    raw: '',
    preview: null,
    previewError: null,
    previewing: false,
    controller: null,
    // Fields the user typed into are never overwritten by the preview.
    dirty: { name: false, version: false, description: false },
    submitting: false,
  };
}

// With projectId the dialog starts in Update mode for that project. With file, such as one dropped
// on a page, that file is loaded and previewed straight away.
export function openImportModal({ projectId, file } = {}) {
  modal = document.getElementById('import-modal');
  if (!modal) return; // viewers have no import dialog
  if (!form) init();
  if (close) return;
  reset();
  // Project editors who are not developers or admins may re-import, but not create projects.
  const mayCreate = canEdit();
  const createRadio = modal.querySelector('input[name=mode][value=create]');
  createRadio.disabled = !mayCreate;
  createRadio.closest('label').classList.toggle('pointer-events-none', !mayCreate);
  createRadio.closest('label').classList.toggle('opacity-50', !mayCreate);
  createRadio.closest('label').title = mayCreate ? '' : 'Only developers and admins create projects.';
  if (projectId || !mayCreate) setMode('update');
  loadProjects(projectId);
  if (file) setFile(file);
  close = openModal(modal, {
    initialFocus: projectId ? nodes.drop : modal.querySelector('input[name=mode]:checked'),
    onClose: () => {
      close = null;
      state.controller?.abort();
      previewSoon.cancel();
    },
  });
}

function init() {
  form = document.getElementById('import-form');
  const q = (sel) => modal.querySelector(sel);
  nodes = {
    projectWrap: q('#import-project-wrap'),
    project: q('#import-project'),
    edits: q('#import-edits'),
    editsText: q('[data-edits-text]'),
    keepLabel: q('[data-keep-label]'),
    tabs: [...modal.querySelectorAll('[role=tab]')],
    panels: [...modal.querySelectorAll('[data-panel]')],
    drop: q('#import-drop'),
    fileInput: q('#import-file'),
    fileCard: q('#import-file-card'),
    fileName: q('[data-file-name]'),
    fileSize: q('[data-file-size]'),
    fileError: q('[data-error-for="file"]'),
    raw: q('#import-raw'),
    preview: q('#import-preview'),
    name: q('#import-name'),
    version: q('#import-version'),
    description: q('#import-description'),
    submit: q('#import-submit'),
  };

  modal.querySelectorAll('input[name=mode]').forEach((r) => r.addEventListener('change', () => setMode(r.value)));
  nodes.project.addEventListener('change', () => {
    updateSubmit();
    loadEditCount();
  });

  nodes.tabs.forEach((tab, i) => {
    tab.addEventListener('click', () => setTab(tab.dataset.tab));
    tab.addEventListener('keydown', (e) => {
      if (e.key !== 'ArrowRight' && e.key !== 'ArrowLeft') return;
      e.preventDefault();
      const next = nodes.tabs[(i + (e.key === 'ArrowRight' ? 1 : -1) + nodes.tabs.length) % nodes.tabs.length];
      setTab(next.dataset.tab);
      next.focus();
    });
  });

  nodes.fileInput.addEventListener('change', () => setFile(nodes.fileInput.files[0]));
  nodes.drop.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      nodes.fileInput.click();
    }
  });
  nodes.drop.tabIndex = 0;
  ['dragenter', 'dragover'].forEach((type) =>
    nodes.drop.addEventListener(type, (e) => {
      e.preventDefault();
      nodes.drop.classList.add('border-indigo-400', 'bg-indigo-50/50');
    }),
  );
  ['dragleave', 'drop'].forEach((type) =>
    nodes.drop.addEventListener(type, (e) => {
      e.preventDefault();
      nodes.drop.classList.remove('border-indigo-400', 'bg-indigo-50/50');
    }),
  );
  nodes.drop.addEventListener('drop', (e) => setFile(e.dataTransfer?.files?.[0]));
  modal.querySelector('[data-action="clear-file"]').addEventListener('click', () => {
    setFile(null);
    nodes.drop.focus();
  });

  nodes.raw.addEventListener('input', () => {
    state.raw = nodes.raw.value;
    previewSoon();
  });

  for (const key of ['name', 'version', 'description']) {
    nodes[key].addEventListener('input', () => {
      state.dirty[key] = nodes[key].value.trim() !== '';
    });
  }

  form.addEventListener('submit', submit);
}

function reset() {
  state = freshState();
  form.reset();
  clearFieldErrors(form);
  nodes.fileInput.value = '';
  nodes.raw.value = '';
  showFile(null);
  setTab('file');
  setMode('create');
  renderPreview();
}

function setMode(mode) {
  state.mode = mode;
  modal.querySelectorAll('input[name=mode]').forEach((r) => {
    r.checked = r.value === mode;
  });
  nodes.projectWrap.hidden = mode !== 'update';
  loadEditCount();
  nodes.name.placeholder = mode === 'update' ? 'Leave blank to keep the current name' : 'Taken from the document';
  nodes.description.placeholder = mode === 'update' ? 'Leave blank to keep the current description' : 'Taken from the document';
  nodes.version.placeholder = mode === 'update' ? 'Taken from the document' : '1.0.0';
  // Auto-filled name/description only make sense when creating.
  if (mode === 'update') {
    if (!state.dirty.name) nodes.name.value = '';
    if (!state.dirty.description) nodes.description.value = '';
  } else if (state.preview) {
    prefill(state.preview);
  }
  nodes.submit.querySelector('[data-label]').textContent = mode === 'update' ? 'Re-import project' : 'Import and generate docs';
  updateSubmit();
}

function setTab(tab) {
  state.tab = tab;
  nodes.tabs.forEach((t) => {
    const on = t.dataset.tab === tab;
    t.classList.toggle('is-active', on);
    t.setAttribute('aria-selected', String(on));
    t.tabIndex = on ? 0 : -1;
  });
  nodes.panels.forEach((p) => {
    p.hidden = p.dataset.panel !== tab;
  });
  showFileError('');
  preview();
}

async function loadProjects(selectId) {
  const select = nodes.project;
  select.replaceChildren(el('option', { value: '', text: 'Loading projects…' }));
  try {
    // Only projects the caller may re-import. Admins are editors everywhere.
    const projects = ((await api.get('/projects')) || []).filter((p) => p.my_role === 'editor');
    select.replaceChildren(
      el('option', { value: '', text: projects.length ? 'Choose a project…' : 'No projects you can edit' }),
      ...projects.map((p) => el('option', { value: p.id, text: p.version ? `${p.name} (v${p.version})` : p.name })),
    );
    if (selectId) select.value = String(selectId);
    loadEditCount();
  } catch (err) {
    select.replaceChildren(el('option', { value: '', text: 'Could not load projects' }));
    toastError(err);
  }
  updateSubmit();
}

// Offers keep or overwrite when the project being updated has endpoints edited or added by hand.
// Keep is preselected every time.
let editSeq = 0;
async function loadEditCount() {
  const seq = ++editSeq;
  const id = state.mode === 'update' ? nodes.project.value : '';
  nodes.edits.hidden = true;
  form.querySelector('input[name=keep_edits][value=true]').checked = true;
  if (!id) return;
  try {
    const p = await api.get(`/projects/${encodeURIComponent(id)}`);
    if (seq !== editSeq || !p.edited_count) return;
    const n = p.edited_count;
    nodes.editsText.textContent = `${n} endpoint${n === 1 ? ' in this project was' : 's in this project were'} edited or added by hand. What should the re-import do with ${n === 1 ? 'it' : 'them'}?`;
    nodes.keepLabel.textContent = `Keep ${n} edited endpoint${n === 1 ? '' : 's'}`;
    nodes.edits.hidden = false;
  } catch {
    // Without the count the server default (keep edits) applies.
  }
}

// Source

function setFile(file) {
  showFileError('');
  if (file && file.size > MAX_SIZE) {
    showFileError(`This file is ${formatBytes(file.size)}. The limit is 25 MB.`);
    file = null;
  }
  state.file = file || null;
  if (!file) nodes.fileInput.value = '';
  showFile(state.file);
  preview();
}

function showFile(file) {
  nodes.drop.hidden = !!file;
  nodes.fileCard.hidden = !file;
  if (file) {
    nodes.fileName.textContent = file.name;
    nodes.fileSize.textContent = formatBytes(file.size);
  }
}

function showFileError(message) {
  nodes.fileError.textContent = message;
  nodes.fileError.hidden = !message;
}

// Multipart form data, or null when there is no source yet.
function sourceData() {
  const fd = new FormData();
  if (state.tab === 'file') {
    if (!state.file) return null;
    fd.append('file', state.file, state.file.name);
  } else {
    if (!state.raw.trim()) return null;
    fd.append('raw', state.raw);
  }
  return fd;
}

// Preview

const previewSoon = debounce(() => preview(), 450);

async function preview() {
  previewSoon.cancel();
  state.controller?.abort();
  const fd = sourceData();
  state.preview = null;
  state.previewError = null;
  if (!fd) {
    state.previewing = false;
    renderPreview();
    updateSubmit();
    return;
  }
  const controller = (state.controller = new AbortController());
  state.previewing = true;
  renderPreview();
  updateSubmit();
  try {
    const result = await api.upload('/projects/import/preview', fd, { signal: controller.signal });
    if (controller !== state.controller) return;
    state.preview = result;
    prefill(result);
  } catch (err) {
    if (err.name === 'AbortError' || controller !== state.controller) return;
    state.previewError = err;
  }
  state.previewing = false;
  renderPreview();
  updateSubmit();
}

function prefill(p) {
  const set = (key, value) => {
    if (!state.dirty[key]) nodes[key].value = value || '';
  };
  if (state.mode === 'create') {
    set('name', p.title);
    set('description', p.description);
  }
  set('version', p.version);
}

function stat(label, value, extra) {
  return el('div', { class: 'min-w-0' }, [
    el('p', { class: 'section-title', text: label }),
    el('p', { class: 'mt-1 truncate text-headline-sm text-ink', title: typeof value === 'string' ? value : null }, value),
    extra ? el('div', { class: 'mt-1.5' }, extra) : null,
  ]);
}

function renderPreview() {
  const box = nodes.preview;
  box.replaceChildren();
  if (state.previewing) {
    box.appendChild(
      el('div', { class: 'flex items-center gap-3 rounded-lg border border-line bg-white p-4' }, [
        icon('progress_activity', 'animate-spin text-indigo-600'),
        el('span', { class: 'text-body-md text-slate-600', text: 'Reading the document…' }),
      ]),
    );
    return;
  }
  if (state.previewError) {
    box.appendChild(
      el('div', { class: 'flex items-start gap-3 rounded-lg border border-rose-200 bg-rose-50 p-4', role: 'alert' }, [
        icon('error', 'text-rose-600 mt-px'),
        el('div', { class: 'min-w-0' }, [
          el('p', { class: 'text-label-md text-rose-700', text: 'This document can’t be imported' }),
          el('p', { class: 'mt-0.5 break-words text-body-md text-rose-700', text: state.previewError.message }),
        ]),
      ]),
    );
    return;
  }
  const p = state.preview;
  if (!p) return;

  const vars = p.variables || [];
  const tags = p.tags || [];
  const warnings = p.warnings || [];
  box.appendChild(
    el('div', { class: 'rounded-lg border border-line bg-white' }, [
      el('div', { class: 'flex flex-wrap items-center gap-2 border-b border-line-soft px-4 py-3' }, [
        icon('check_circle', 'filled text-emerald-600'),
        el('span', { class: 'text-label-md text-emerald-700', text: `Valid ${FORMAT_LABELS[p.format] || p.format}` }),
        p.title ? el('span', { class: 'truncate text-body-md text-slate-600', text: `· ${p.title}` }) : null,
        p.version ? el('span', { class: 'badge badge-version ml-auto', text: `v${p.version}` }) : null,
      ]),
      el('div', { class: 'grid gap-4 bg-canvas/60 px-4 py-3 sm:grid-cols-2 lg:grid-cols-4' }, [
        stat('Endpoints', String(p.endpoint_count), el('div', { class: 'flex flex-wrap gap-1' }, methodPills(p.method_counts))),
        stat('Tags', String(tags.length), tags.length ? el('p', { class: 'truncate text-body-sm text-slate-500', text: tags.join(', ') }) : null),
        stat(
          'Base URL',
          p.base_url ? el('span', { class: 'font-mono text-code-md', text: p.base_url }) : el('span', { class: 'text-body-md text-slate-400', text: 'Not set' }),
          el('p', { class: 'text-body-sm text-slate-500', text: 'Seeds the Development environment' }),
        ),
        stat('Variables', String(vars.length), vars.length ? el('p', { class: 'truncate font-mono text-code-sm text-slate-500', text: vars.join(', ') }) : null),
      ]),
      warnings.length
        ? el('div', { class: 'border-t border-line-soft px-4 py-3' }, [
            el('p', { class: 'flex items-center gap-1.5 text-label-md text-sky-700' }, [icon('info', 'text-[16px]'), `${warnings.length} note${warnings.length > 1 ? 's' : ''} from the parser`]),
            el(
              'ul',
              { class: 'mt-1.5 list-disc space-y-0.5 pl-6 text-body-sm text-slate-600' },
              [
                ...warnings.slice(0, MAX_WARNINGS).map((w) => el('li', { text: w })),
                warnings.length > MAX_WARNINGS ? el('li', { class: 'list-none text-slate-400', text: `and ${warnings.length - MAX_WARNINGS} more` }) : null,
              ],
            ),
          ])
        : null,
    ]),
  );
}

function updateSubmit() {
  const needsProject = state.mode === 'update' && !nodes.project.value;
  nodes.submit.disabled = state.submitting || state.previewing || !state.preview || needsProject;
}

// Submit

async function submit(e) {
  e.preventDefault();
  if (nodes.submit.disabled) return;
  clearFieldErrors(form);
  if (state.mode === 'update' && !nodes.project.value) {
    setFieldErrors(form, { project_id: 'Choose the project to update.' });
    return;
  }
  const fd = sourceData();
  if (!fd) return;
  fd.append('name', nodes.name.value.trim());
  fd.append('version', nodes.version.value.trim());
  fd.append('description', nodes.description.value.trim());
  if (state.mode === 'update') {
    fd.append('project_id', nodes.project.value);
    if (!nodes.edits.hidden) fd.append('keep_edits', form.querySelector('input[name=keep_edits]:checked').value);
  }

  state.submitting = true;
  const restore = setBusy(nodes.submit, state.mode === 'update' ? 'Re-importing…' : 'Importing…');
  try {
    const res = await api.upload('/projects/import', fd);
    const name = nodes.name.value.trim() || state.preview?.title || 'the project';
    flash('success', res.created ? `Imported ${name} with ${res.endpoint_count} endpoints.` : `Re-imported ${res.endpoint_count} endpoints${res.kept_edits ? ` (kept ${res.kept_edits} edited)` : ''}.`);
    close?.();
    location.assign('/projects/' + encodeURIComponent(res.id));
  } catch (err) {
    state.submitting = false;
    restore();
    updateSubmit();
    if (err.fields && Object.keys(err.fields).length) {
      setFieldErrors(form, err.fields);
    } else {
      toastError(err, 'The import failed.');
    }
  }
}

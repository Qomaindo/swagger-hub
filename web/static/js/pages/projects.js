import { api, canEdit, currentUser } from '../api.js';
import { el, icon, methodPills, timeAgo, formatDate, debounce, confirmDialog, copy, toast, toastError, FORMAT_LABELS } from '../ui.js';
import { openImport } from '../shell.js';

const VIEW_KEY = 'sh.projects.view';

const root = document.getElementById('projects-root');
const countBadge = document.getElementById('project-count');
const search = document.getElementById('project-search');
const sortSelect = document.getElementById('project-sort');
const sourceButtons = [...document.querySelectorAll('[data-source]')];
const viewButtons = [...document.querySelectorAll('[data-view]')];
// editable: may create projects (developers and admins). What each card offers follows the
// caller's role in that project (my_role). Only admins delete projects.
const editable = canEdit();
const isAdmin = currentUser()?.role === 'admin';

const params = new URLSearchParams(location.search);
const state = {
  q: params.get('q') || '',
  source: ['postman', 'openapi'].includes(params.get('source')) ? params.get('source') : '',
  sort: ['updated', 'name', 'endpoints'].includes(params.get('sort')) ? params.get('sort') : 'updated',
  view: localStorage.getItem(VIEW_KEY) === 'list' ? 'list' : 'grid',
  projects: null, // all projects matching q, before the source filter
  total: null, // projects in the hub (no filters), for the empty state
  controller: null,
};

// URL and controls

function syncURL() {
  const p = new URLSearchParams();
  if (state.q) p.set('q', state.q);
  if (state.source) p.set('source', state.source);
  if (state.sort !== 'updated') p.set('sort', state.sort);
  const qs = p.toString();
  history.replaceState(null, '', location.pathname + (qs ? '?' + qs : ''));
}

function syncControls() {
  search.value = state.q;
  sortSelect.value = state.sort;
  sourceButtons.forEach((b) => {
    const on = b.dataset.source === state.source;
    b.classList.toggle('is-active', on);
    b.setAttribute('aria-pressed', String(on));
  });
  viewButtons.forEach((b) => b.setAttribute('aria-pressed', String(b.dataset.view === state.view)));
}

const isOpenAPI = (p) => p.source_format === 'openapi' || p.source_format === 'swagger2';

function updateCounts() {
  const all = state.projects || [];
  const counts = { '': all.length, postman: all.filter((p) => p.source_format === 'postman').length, openapi: all.filter(isOpenAPI).length };
  sourceButtons.forEach((b) => {
    b.querySelector('[data-count]').textContent = state.projects ? `(${counts[b.dataset.source]})` : '';
  });
  if (state.total !== null) {
    countBadge.hidden = false;
    countBadge.textContent = `${state.total} project${state.total === 1 ? '' : 's'}`;
  }
}

function visibleProjects() {
  let list = (state.projects || []).filter((p) => !state.source || (state.source === 'postman' ? p.source_format === 'postman' : isOpenAPI(p)));
  const byName = (a, b) => a.name.localeCompare(b.name, undefined, { sensitivity: 'base' });
  if (state.sort === 'name') list = [...list].sort(byName);
  else if (state.sort === 'endpoints') list = [...list].sort((a, b) => b.endpoint_count - a.endpoint_count || byName(a, b));
  else list = [...list].sort((a, b) => new Date(b.updated_at) - new Date(a.updated_at));
  return list;
}

// Rendering

const href = (p) => '/projects/' + encodeURIComponent(p.id);

function actionButtons(p) {
  const cls = 'btn btn-ghost btn-sm btn-icon text-slate-500';
  return el('div', { class: 'flex items-center gap-0.5' }, [
    el('button', { type: 'button', class: cls, title: 'Copy link to the docs', 'aria-label': `Copy link to ${p.name}`, onclick: () => copy(location.origin + href(p), 'Link copied') }, icon('link')),
    el('a', { class: cls, href: `/api/v1/projects/${encodeURIComponent(p.id)}/export`, download: '', title: 'Export OpenAPI JSON', 'aria-label': `Export ${p.name} as OpenAPI JSON` }, icon('download')),
    p.my_role === 'editor'
      ? el('button', { type: 'button', class: cls, title: 'Re-import JSON', 'aria-label': `Re-import ${p.name}`, onclick: () => openImport({ projectId: p.id }) }, icon('refresh'))
      : null,
    isAdmin
      ? el('button', { type: 'button', class: ` hover:!bg-rose-50 hover:!text-rose-600`, title: 'Delete project', 'aria-label': `Delete ${p.name}`, onclick: () => remove(p) }, icon('delete'))
      : null,
  ]);
}

function metric(label, value, accent = false) {
  return el('div', { class: 'min-w-0' }, [
    el('p', { class: 'text-[10px] font-medium uppercase tracking-wider text-slate-400', text: label }),
    el('p', { class: `mt-0.5 truncate font-mono text-code-md font-semibold ${accent ? 'text-indigo-600' : 'text-ink'}`, text: value }),
  ]);
}

function updatedLabel(p) {
  return el('span', { class: 'flex items-center gap-2 text-body-sm text-slate-500' }, [
    el('span', { class: 'h-2 w-2 rounded-full bg-emerald-500 ring-4 ring-emerald-100', 'aria-hidden': 'true' }),
    el('span', {}, ['Updated ', el('time', { datetime: p.updated_at, title: formatDate(p.updated_at), text: timeAgo(p.updated_at) })]),
  ]);
}

function card(p) {
  const pills = methodPills(p.method_counts || {});
  return el('article', { class: 'card card-hover group flex flex-col p-5' }, [
    el('div', { class: 'flex items-start justify-between gap-3' }, [
      el('div', { class: 'min-w-0 space-y-1' }, [
        updatedLabel(p),
        el('h2', { class: 'truncate text-headline-sm' }, el('a', { href: href(p), class: 'text-ink transition-colors hover:text-indigo-600 group-hover:text-indigo-600', text: p.name })),
      ]),
      p.version ? el('span', { class: 'badge badge-version shrink-0', text: `v${p.version}` }) : null,
    ]),
    el('p', { class: 'mt-3 line-clamp-2 min-h-[32px] text-body-sm text-slate-500', text: p.description || 'No description.' }),
    el('div', { class: 'mt-4 grid grid-cols-3 gap-2 rounded-lg bg-canvas px-3 py-2.5 text-center ring-1 ring-line-soft' }, [
      metric('Endpoints', String(p.endpoint_count)),
      metric('Envs', String(p.env_count)),
      metric('Spec type', FORMAT_LABELS[p.source_format] || p.source_format, isOpenAPI(p)),
    ]),
    el('div', { class: 'mt-4 space-y-1.5' }, [
      el('p', { class: 'text-label-sm text-slate-400', text: 'Method distribution' }),
      el('div', { class: 'flex flex-wrap gap-1.5' }, pills.length ? pills : el('span', { class: 'text-body-sm text-slate-400', text: 'No endpoints' })),
    ]),
    el('div', { class: 'mt-auto flex items-center justify-between pt-5' }, [
      el('a', { href: href(p), class: 'inline-flex items-center gap-1 whitespace-nowrap text-label-md font-semibold text-indigo-600 hover:text-indigo-700' }, ['Open Swagger', icon('arrow_forward', 'text-[16px]')]),
      actionButtons(p),
    ]),
  ]);
}

function grid(list) {
  return el('div', { class: 'grid gap-5 md:grid-cols-2 xl:grid-cols-3 min-[1760px]:grid-cols-4' }, list.map(card));
}

function table(list) {
  return el('div', { class: 'table-wrap' }, [
    el('table', { class: 'table-base' }, [
      el('thead', {}, el('tr', {}, [
        el('th', { text: 'Project' }),
        el('th', { text: 'Version' }),
        el('th', { text: 'Spec type' }),
        el('th', { class: 'text-right', text: 'Endpoints' }),
        el('th', { class: 'hidden lg:table-cell', text: 'Methods' }),
        el('th', { class: 'hidden text-right 2xl:table-cell', text: 'Envs' }),
        el('th', { text: 'Updated' }),
        el('th', {}, el('span', { class: 'sr-only', text: 'Actions' })),
      ])),
      el('tbody', {}, list.map((p) =>
        el('tr', { class: 'hover:bg-canvas' }, [
          el('td', { class: 'max-w-[200px]' }, [
            el('a', { href: href(p), class: 'block truncate font-medium text-ink hover:text-indigo-600', text: p.name }),
            p.description ? el('p', { class: 'truncate text-body-sm text-slate-500', text: p.description }) : null,
          ]),
          el('td', {}, p.version ? el('span', { class: 'badge badge-version', text: `v${p.version}` }) : '—'),
          el('td', { class: 'whitespace-nowrap', text: FORMAT_LABELS[p.source_format] || p.source_format }),
          el('td', { class: 'text-right font-mono', text: String(p.endpoint_count) }),
          el('td', { class: 'hidden lg:table-cell' }, el('div', { class: 'flex min-w-[150px] max-w-[230px] flex-wrap gap-1' }, methodPills(p.method_counts || {}))),
          el('td', { class: 'hidden text-right font-mono 2xl:table-cell', text: String(p.env_count) }),
          el('td', { class: 'whitespace-nowrap text-slate-500' }, el('time', { datetime: p.updated_at, title: formatDate(p.updated_at), text: timeAgo(p.updated_at) })),
          el('td', { class: 'w-px whitespace-nowrap' }, actionButtons(p)),
        ]),
      )),
    ]),
  ]);
}

// For editors the template's Quick Import banner is the call to action.
function emptyHub() {
  if (!editable) {
    return el('div', { class: 'card flex flex-col items-center px-6 py-16 text-center' }, [
      el('span', { class: 'grid h-12 w-12 place-items-center rounded-full bg-slate-100 text-slate-400' }, icon('folder_open')),
      el('p', { class: 'mt-3 text-headline-sm text-ink', text: 'No projects for you yet' }),
      el('p', { class: 'mt-1 max-w-sm text-body-md text-slate-500', text: 'You see a project once an admin adds you to it. Ask an admin for access to the APIs you need.' }),
    ]);
  }
  const banner = el('div', { class: 'card card-hover group relative cursor-pointer overflow-hidden p-6', role: 'button', tabindex: '0', 'aria-label': 'Import an API: drop a JSON file or browse' }, [
    el('div', { class: 'aurora-strip absolute inset-x-0 top-0' }),
    el('div', { class: 'flex flex-col items-start justify-between gap-5 md:flex-row md:items-center' }, [
      el('div', { class: 'flex min-w-0 items-center gap-5' }, [
        el('span', { class: 'grid h-12 w-12 shrink-0 place-items-center rounded-lg bg-indigo-50 text-indigo-600 transition-colors group-hover:bg-indigo-100' }, icon('upload_file', 'text-[26px]')),
        el('div', { class: 'space-y-1' }, [
          el('div', { class: 'flex flex-wrap items-center gap-2' }, [
            el('p', { class: 'text-headline-sm text-ink', text: 'Quick import and spec generator' }),
            el('span', { class: 'badge badge-success', text: 'Instant parse' }),
          ]),
          el('p', { class: 'text-body-md text-slate-500', text: 'Drop a Postman Collection v2.1 or OpenAPI / Swagger JSON file here to generate interactive documentation.' }),
        ]),
      ]),
      el('div', { class: 'flex shrink-0 items-center gap-3' }, [
        el('div', { class: 'hidden gap-1.5 sm:flex' }, ['OpenAPI 3', 'Swagger 2.0', 'Postman v2.1'].map((t) => el('span', { class: 'badge badge-neutral font-mono', text: t }))),
        el('span', { class: 'btn btn-accent btn-sm', text: 'Browse files' }),
      ]),
    ]),
  ]);
  const open = (file) => openImport(file ? { file } : {});
  banner.addEventListener('click', () => open());
  banner.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      open();
    }
  });
  banner.addEventListener('dragover', (e) => {
    e.preventDefault();
    banner.classList.add('ring-2', 'ring-indigo-400');
  });
  banner.addEventListener('dragleave', () => banner.classList.remove('ring-2', 'ring-indigo-400'));
  banner.addEventListener('drop', (e) => {
    e.preventDefault();
    banner.classList.remove('ring-2', 'ring-indigo-400');
    open(e.dataTransfer?.files?.[0]);
  });
  return el('div', { class: 'space-y-4' }, [
    banner,
    el('p', { class: 'text-center text-body-sm text-slate-500' }, [
      'New here? ',
      el('a', { href: '/samples/core-payment.postman.json', download: '', class: 'font-medium text-indigo-600 hover:text-indigo-700', text: 'Download a sample collection' }),
      ' and import it.',
    ]),
  ]);
}

function noMatches() {
  return el('div', { class: 'card flex flex-col items-center px-6 py-14 text-center' }, [
    el('span', { class: 'grid h-12 w-12 place-items-center rounded-full bg-slate-100 text-slate-400' }, icon('search_off')),
    el('p', { class: 'mt-3 text-headline-sm text-ink', text: 'No projects match' }),
    el('p', { class: 'mt-1 text-body-md text-slate-500', text: 'Try a different search or source filter.' }),
    el('button', {
      type: 'button',
      class: 'btn btn-secondary btn-sm mt-4',
      onclick: () => {
        state.q = '';
        state.source = '';
        syncControls();
        syncURL();
        load();
      },
    }, 'Clear filters'),
  ]);
}

function render() {
  updateCounts();
  root.removeAttribute('aria-busy');
  if (state.total === 0) {
    root.replaceChildren(emptyHub());
    return;
  }
  const list = visibleProjects();
  if (!list.length) {
    root.replaceChildren(noMatches());
    return;
  }
  root.replaceChildren(state.view === 'list' ? table(list) : grid(list));
}

function renderError(err) {
  root.removeAttribute('aria-busy');
  root.replaceChildren(
    el('div', { class: 'card flex flex-col items-center px-6 py-14 text-center', role: 'alert' }, [
      el('span', { class: 'grid h-12 w-12 place-items-center rounded-full bg-rose-50 text-rose-600' }, icon('cloud_off')),
      el('p', { class: 'mt-3 text-headline-sm text-ink', text: 'Could not load projects' }),
      el('p', { class: 'mt-1 text-body-md text-slate-500', text: err.message }),
      el('button', { type: 'button', class: 'btn btn-secondary btn-sm mt-4', onclick: () => load() }, [icon('refresh'), 'Try again']),
    ]),
  );
}

// Data

async function load() {
  state.controller?.abort();
  const controller = (state.controller = new AbortController());
  root.setAttribute('aria-busy', 'true');
  try {
    const q = state.q.trim();
    const projects = (await api.get('/projects' + (q ? '?q=' + encodeURIComponent(q) : ''), { signal: controller.signal })) || [];
    if (controller !== state.controller) return;
    state.projects = projects;
    // Without a search the list is the whole hub; with one, only an empty result needs a check.
    if (!q) state.total = projects.length;
    else if (state.total === null) state.total = (await api.get('/projects', { signal: controller.signal }) || []).length;
    render();
  } catch (err) {
    if (err.name === 'AbortError') return;
    renderError(err);
  }
}

async function remove(p) {
  const ok = await confirmDialog({
    title: `Delete ${p.name}?`,
    message: `This permanently deletes the project with its ${p.endpoint_count} endpoints, its environments and import history. This can’t be undone.`,
    confirmText: 'Delete project',
    danger: true,
  });
  if (!ok) return;
  try {
    await api.del('/projects/' + encodeURIComponent(p.id));
    toast('success', `Deleted ${p.name}.`);
    state.projects = state.projects.filter((x) => x.id !== p.id);
    if (state.total !== null) state.total -= 1;
    render();
  } catch (err) {
    toastError(err);
    load();
  }
}

// Events

const searchSoon = debounce(() => {
  syncURL();
  load();
}, 250);

search.addEventListener('input', () => {
  state.q = search.value;
  searchSoon();
});
search.addEventListener('keydown', (e) => {
  if (e.key === 'Escape' && search.value) {
    e.stopPropagation();
    search.value = '';
    state.q = '';
    searchSoon();
  }
});

sortSelect.addEventListener('change', () => {
  state.sort = sortSelect.value;
  syncURL();
  render();
});

sourceButtons.forEach((b) =>
  b.addEventListener('click', () => {
    state.source = b.dataset.source;
    syncControls();
    syncURL();
    render();
  }),
);

viewButtons.forEach((b) =>
  b.addEventListener('click', () => {
    state.view = b.dataset.view;
    localStorage.setItem(VIEW_KEY, state.view);
    syncControls();
    render();
  }),
);

syncControls();
load();

import { api, canEdit } from '../api.js';
import { el, icon, methodPills, timeAgo, formatDate, FORMAT_LABELS } from '../ui.js';

const FORMAT_ICONS = { postman: ['send', 'bg-indigo-50 text-indigo-600'], openapi: ['data_object', 'bg-emerald-50 text-emerald-600'], swagger2: ['data_object', 'bg-violet-50 text-violet-600'] };

const recentList = document.getElementById('recent-imports');
const topList = document.getElementById('top-projects');
const numberFormat = new Intl.NumberFormat();

function projectHref(id) {
  return '/projects/' + encodeURIComponent(id);
}

function setMetrics(counts) {
  document.querySelectorAll('[data-metric]').forEach((card) => {
    const value = counts[card.dataset.metric];
    card.querySelector('[data-value]').textContent = Number.isFinite(value) ? numberFormat.format(value) : '—';
  });
}

function emptyRow(iconName, title, text, action) {
  return el('li', { class: 'flex flex-col items-center px-6 py-10 text-center' }, [
    el('span', { class: 'grid h-11 w-11 place-items-center rounded-full bg-slate-100 text-slate-400' }, icon(iconName)),
    el('p', { class: 'mt-3 text-headline-sm text-ink', text: title }),
    el('p', { class: 'mt-1 max-w-xs text-body-md text-slate-500', text }),
    action || null,
  ]);
}

function importButton() {
  return canEdit()
    ? el('button', { type: 'button', class: 'btn btn-primary btn-sm mt-4', dataset: { action: 'import' } }, [icon('upload_file'), 'Import your first API'])
    : null;
}

function renderRecent(imports) {
  recentList.removeAttribute('aria-busy');
  if (!imports.length) {
    recentList.replaceChildren(
      emptyRow('history', 'No imports yet', canEdit() ? 'Import a Postman collection or OpenAPI file to see it here.' : 'Imports by developers and admins will show up here.', importButton()),
    );
    return;
  }
  recentList.replaceChildren(
    ...imports.map((imp) => {
      const [iconName, tint] = FORMAT_ICONS[imp.source_format] || ['description', 'bg-slate-100 text-slate-500'];
      const who = imp.imported_by_name ? `by ${imp.imported_by_name}` : 'by a removed user';
      return el('li', {}, [
        el('a', { href: projectHref(imp.project_id), class: 'flex items-center gap-3 px-5 py-3.5 transition-colors hover:bg-canvas aurora-ring' }, [
          el('span', { class: `grid h-9 w-9 shrink-0 place-items-center rounded-lg ${tint}` }, icon(iconName)),
          el('div', { class: 'min-w-0 flex-1' }, [
            el('div', { class: 'flex min-w-0 items-center gap-2' }, [
              el('span', { class: 'truncate text-body-md font-medium text-ink', text: imp.project_name }),
              imp.version ? el('span', { class: 'badge badge-version shrink-0', text: `v${imp.version}` }) : null,
            ]),
            el('p', { class: 'mt-0.5 truncate text-body-sm text-slate-500', text: `${FORMAT_LABELS[imp.source_format] || imp.source_format} · ${imp.endpoint_count} endpoints · ${who}` }),
          ]),
          el('time', { class: 'shrink-0 text-body-sm text-slate-400', datetime: imp.created_at, title: formatDate(imp.created_at), text: timeAgo(imp.created_at) }),
        ]),
      ]);
    }),
  );
}

function renderTop(projects) {
  topList.removeAttribute('aria-busy');
  if (!projects.length) {
    topList.replaceChildren(emptyRow('folder_open', 'No projects yet', 'Imported APIs get interactive Swagger docs and their own environments.', importButton()));
    return;
  }
  topList.replaceChildren(
    ...projects.map((p) =>
      el('li', { class: 'px-5 py-4' }, [
        el('div', { class: 'flex items-start justify-between gap-3' }, [
          el('div', { class: 'min-w-0' }, [
            el('a', { href: projectHref(p.id), class: 'block truncate text-body-md font-semibold text-ink hover:text-indigo-600', text: p.name }),
            el('p', { class: 'mt-0.5 text-body-sm text-slate-500' }, [
              `${p.endpoint_count} endpoints · ${p.env_count} environments · updated `,
              el('time', { datetime: p.updated_at, title: formatDate(p.updated_at), text: timeAgo(p.updated_at) }),
            ]),
          ]),
          p.version ? el('span', { class: 'badge badge-version shrink-0', text: `v${p.version}` }) : null,
        ]),
        el('div', { class: 'mt-2.5 flex flex-wrap items-center gap-1.5' }, [
          ...methodPills(p.method_counts || {}),
          el('a', { href: projectHref(p.id), class: 'ml-auto inline-flex items-center gap-1 text-body-sm font-medium text-indigo-600 hover:text-indigo-700' }, [
            'Open Swagger',
            icon('arrow_forward', 'text-[16px]'),
          ]),
        ]),
      ]),
    ),
  );
}

function renderError(err) {
  setMetrics({});
  const retry = () => {
    load();
  };
  for (const list of [recentList, topList]) {
    list.removeAttribute('aria-busy');
    list.replaceChildren(
      emptyRow('cloud_off', 'Could not load the dashboard', err.message, el('button', { type: 'button', class: 'btn btn-secondary btn-sm mt-4', onclick: retry }, [icon('refresh'), 'Try again'])),
    );
  }
}

async function load() {
  try {
    const data = await api.get('/dashboard/summary');
    setMetrics(data.counts || {});
    renderRecent(data.recent_imports || []);
    renderTop(data.top_projects || []);
  } catch (err) {
    renderError(err);
  }
}

load();

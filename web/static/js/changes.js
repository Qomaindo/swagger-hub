// Changes tab, newest import first. Each re-import is compared with the endpoints the project had
// before it (internal/changelog). Changes that can break an existing client, like a new required
// parameter or a removed response field, are marked "Breaking".

import { api } from './api.js';
import { el, icon, methodBadge, timeAgo, formatDate } from './ui.js';

const KIND = {
  added: { label: 'Added', cls: 'bg-emerald-50 text-emerald-700 ring-emerald-200', sign: '+' },
  removed: { label: 'Removed', cls: 'bg-rose-50 text-rose-700 ring-rose-200', sign: '−' },
  changed: { label: 'Changed', cls: 'bg-sky-50 text-sky-700 ring-sky-200', sign: '~' },
};

export async function renderChanges(panel, ctx) {
  const imports = (await api.get(`/projects/${ctx.projectId}/changes`)) || [];
  if (!imports.length) {
    panel.replaceChildren(empty('history', 'No imports yet', 'Import or re-import a spec to see what changed.'));
    return;
  }
  panel.replaceChildren(
    el('div', { class: 'space-y-4' }, [
      el('div', {}, [
        el('h2', { class: 'text-headline-sm text-ink', text: 'Changes between imports' }),
        el('p', { class: 'mt-1 text-body-md text-slate-500', text: 'Each re-import is compared with the endpoints the project had before. Breaking changes can stop existing clients from working.' }),
      ]),
      el('ol', { class: 'space-y-3' }, imports.map((imp, i) => importCard(imp, i === 0))),
    ]),
  );
}

function importCard(imp, open) {
  const cl = imp.changes;
  const s = cl ? cl.summary : null;
  const header = el('div', { class: 'flex flex-wrap items-center gap-x-3 gap-y-2' }, [
    el('span', { class: 'grid h-9 w-9 shrink-0 place-items-center rounded-full bg-indigo-50 text-indigo-600' }, icon(cl && cl.initial ? 'upload_file' : 'sync')),
    el('div', { class: 'min-w-0 flex-1' }, [
      el('p', { class: 'text-label-md text-ink' }, [
        cl && cl.initial ? 'First import' : 'Re-import',
        imp.version ? el('span', { class: 'ml-2 badge badge-version', text: `v${imp.version}` }) : null,
      ]),
      el('p', { class: 'text-body-sm text-slate-500', title: formatDate(imp.created_at) }, [
        `${imp.imported_by_name || 'Someone'} · ${timeAgo(imp.created_at)} · ${imp.endpoint_count} endpoints`,
      ]),
    ]),
    s ? summaryBadges(s, cl.initial) : el('span', { class: 'text-body-sm text-slate-400', text: 'No change details (imported before change tracking)' }),
  ]);

  const changes = (cl && cl.changes) || [];
  if (!changes.length) {
    return el('li', { class: 'card p-4' }, [
      header,
      cl && !cl.initial ? el('p', { class: 'mt-3 text-body-sm text-slate-500', text: 'No endpoint changed.' }) : null,
    ]);
  }
  const details = el('details', { class: 'group card', open }, [
    el('summary', { class: 'cursor-pointer list-none p-4 [&::-webkit-details-marker]:hidden' }, [
      el('div', { class: 'flex items-start gap-2' }, [
        el('div', { class: 'min-w-0 flex-1' }, header),
        icon('expand_more', 'mt-2 text-slate-400 transition-transform group-open:rotate-180'),
      ]),
    ]),
    el('ul', { class: 'divide-y divide-line border-t border-line' }, changes.map(changeRow)),
  ]);
  return el('li', {}, details);
}

function summaryBadges(s, initial) {
  const pill = (cls, text, title) => el('span', { class: `rounded-full px-2 py-0.5 font-mono text-[11px] font-semibold ring-1 ring-inset ${cls}`, text, title });
  if (initial) return el('div', { class: 'flex gap-1.5' }, pill(KIND.added.cls, `${s.added} endpoints`, 'Endpoints in the first import'));
  const items = [];
  if (s.breaking) items.push(pill('bg-rose-600 text-white ring-rose-600', `${s.breaking} breaking`, 'Changes that can break existing clients'));
  if (s.added) items.push(pill(KIND.added.cls, `+${s.added}`, `${s.added} added`));
  if (s.removed) items.push(pill(KIND.removed.cls, `−${s.removed}`, `${s.removed} removed`));
  if (s.changed) items.push(pill(KIND.changed.cls, `~${s.changed}`, `${s.changed} changed`));
  if (!items.length) items.push(pill('bg-slate-50 text-slate-500 ring-slate-200', 'No changes'));
  return el('div', { class: 'flex flex-wrap gap-1.5' }, items);
}

function changeRow(c) {
  const k = KIND[c.kind] || KIND.changed;
  return el('li', { class: 'px-4 py-3' }, [
    el('div', { class: 'flex flex-wrap items-center gap-2' }, [
      el('span', { class: `rounded px-1.5 py-px text-[11px] font-semibold ring-1 ring-inset ${k.cls}`, text: k.label }),
      methodBadge(c.method),
      el('span', { class: `font-mono text-code-md ${c.kind === 'removed' ? 'text-slate-500 line-through' : 'text-ink'}`, text: c.path }),
      c.summary ? el('span', { class: 'truncate text-body-sm text-slate-500', text: c.summary }) : null,
      c.breaking ? el('span', { class: 'badge badge-danger', text: 'Breaking' }) : null,
    ]),
    c.details && c.details.length
      ? el('ul', { class: 'mt-2 space-y-1 pl-1' }, c.details.map((d) =>
          el('li', { class: `flex items-start gap-2 text-body-sm ${d.breaking ? 'text-rose-700' : 'text-slate-600'}` }, [
            icon(d.breaking ? 'error' : 'chevron_right', 'text-[16px] mt-px shrink-0'),
            el('span', { text: d.text }),
          ])))
      : null,
  ]);
}

export function empty(iconName, title, text) {
  return el('div', { class: 'card flex flex-col items-center px-6 py-14 text-center' }, [
    el('span', { class: 'grid h-12 w-12 place-items-center rounded-full bg-slate-100 text-slate-400' }, icon(iconName)),
    el('p', { class: 'mt-3 text-headline-sm text-ink', text: title }),
    el('p', { class: 'mt-1 max-w-sm text-body-md text-slate-500', text }),
  ]);
}

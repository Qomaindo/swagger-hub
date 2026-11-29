// Activity tab: who changed what in this project, newest first. Entries come from the server's
// activity log (internal/handlers/activity.go) and never hold secret values.

import { api } from './api.js';
import { el, icon, avatar, timeAgo, toastError, setBusy } from './ui.js';
import { empty } from './changes.js';

const ROLE = { viewer: 'Viewer', editor: 'Editor' };
const EXPIRY = { '1h': '1 hour', '24h': '24 hours', '7d': '7 days', '30d': '30 days' };

// Returns [icon, parts]. Parts are strings or nodes.
function describe(a) {
  const d = a.details || {};
  const t = (text) => el('span', { class: 'font-medium text-ink', text });
  const code = (text) => el('span', { class: 'font-mono text-code-md text-ink', text });
  switch (a.action) {
    case 'project.created':
      return ['upload_file', ['created the project from an import', d.endpoints != null ? ` with ${d.endpoints} endpoints` : '', d.version ? ` (v${d.version})` : '']];
    case 'project.reimported': {
      const c = d.changes || {};
      const bits = [];
      if (c.added) bits.push(`+${c.added}`);
      if (c.removed) bits.push(`−${c.removed}`);
      if (c.changed) bits.push(`~${c.changed}`);
      return ['sync', [
        're-imported the spec',
        d.version ? ` (v${d.version})` : '',
        bits.length ? `: ${bits.join(' ')} endpoints` : ': no endpoint changed',
        c.breaking ? el('span', { class: 'ml-1 badge badge-danger', text: `${c.breaking} breaking` }) : '',
        d.kept_edits ? `, kept ${d.kept_edits} manual edits` : '',
      ]];
    }
    case 'project.updated':
      return ['edit', ['updated the project', d.fields && d.fields.length ? ` (${d.fields.join(', ')})` : '']];
    case 'endpoint.created':
      return ['add_circle', ['added endpoint ', code(a.target)]];
    case 'endpoint.updated':
      return ['edit_note', ['edited endpoint ', code(a.target), d.was ? [' (was ', code(d.was), ')'] : '']];
    case 'endpoint.deleted':
      return ['delete', ['deleted endpoint ', code(a.target)]];
    case 'environment.created':
      return ['dns', ['created environment ', t(a.target)]];
    case 'environment.updated':
      return ['tune', ['updated environment ', t(a.target), d.was ? ` (renamed from ${d.was})` : '']];
    case 'environment.deleted':
      return ['delete', ['deleted environment ', t(a.target)]];
    case 'environment.activated':
      return ['check_circle', ['switched the active environment to ', t(a.target)]];
    case 'environment.imported':
      return ['file_open', d.mode === 'merge'
        ? ['imported variables into ', t(a.target), ` (${d.added || 0} added, ${d.updated || 0} updated, ${d.kept || 0} kept)`]
        : ['imported environment ', t(a.target), d.added != null ? ` with ${d.added} variables` : '']];
    case 'member.added':
      return ['person_add', ['added ', t(a.target), ` as ${ROLE[d.role] || d.role || 'member'}`]];
    case 'member.role_changed':
      return ['manage_accounts', ['changed ', t(a.target), `'s role to ${ROLE[d.role] || d.role}`]];
    case 'member.removed':
      return ['person_remove', ['removed ', t(a.target), ' from the project']];
    case 'share.created':
      return ['share', ['shared a response: ', t(a.target), d.expires_in ? ` (${EXPIRY[d.expires_in] || d.expires_in})` : '']];
    case 'share.revoked':
      return ['link_off', ['revoked the shared link ', t(a.target)]];
    default:
      return ['history', [a.action, a.target ? [' ', t(a.target)] : '']];
  }
}

export async function renderActivity(panel, ctx) {
  const list = el('ol', { class: 'divide-y divide-line' });
  const more = el('button', { type: 'button', class: 'btn btn-secondary btn-sm', hidden: true }, [
    el('span', { class: 'material-symbols-outlined', 'aria-hidden': 'true', 'data-icon': true, text: 'expand_more' }),
    el('span', { 'data-label': true, text: 'Load more' }),
  ]);
  let lastId = 0;

  async function load() {
    const page = await api.get(`/projects/${ctx.projectId}/activity${lastId ? `?before=${lastId}` : ''}`);
    const items = page.items || [];
    items.forEach((a) => list.append(row(a)));
    if (items.length) lastId = items[items.length - 1].id;
    more.hidden = !page.more;
    return items.length;
  }

  more.addEventListener('click', async () => {
    const done = setBusy(more, 'Loading…');
    try {
      await load();
    } catch (err) {
      toastError(err, 'Could not load more activity.');
    } finally {
      done();
    }
  });

  const count = await load();
  if (!count) {
    panel.replaceChildren(empty('history', 'No activity yet', 'Changes to endpoints, environments, members and shared links show up here.'));
    return;
  }
  panel.replaceChildren(
    el('div', { class: 'space-y-4' }, [
      el('div', {}, [
        el('h2', { class: 'text-headline-sm text-ink', text: 'Activity' }),
        el('p', { class: 'mt-1 text-body-md text-slate-500', text: 'Who changed what in this project. Secret values are never recorded.' }),
      ]),
      el('div', { class: 'card overflow-hidden' }, list),
      el('div', { class: 'flex justify-center' }, more),
    ]),
  );
}

function row(a) {
  const [iconName, parts] = describe(a);
  const who = a.user_name || 'A deleted user';
  return el('li', { class: 'flex items-start gap-3 px-4 py-3' }, [
    avatar({ name: who, avatar_url: a.avatar_url }),
    el('div', { class: 'min-w-0 flex-1' }, [
      el('p', { class: 'text-body-md text-slate-600' }, [el('span', { class: 'font-semibold text-ink', text: who }), ' ', parts]),
      el('p', { class: 'mt-0.5 flex items-center gap-1 text-body-sm text-slate-400', title: new Date(a.created_at).toLocaleString() }, [
        icon(iconName, 'text-[14px]'),
        timeAgo(a.created_at),
      ]),
    ]),
  ]);
}

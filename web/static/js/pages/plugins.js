// Plugin page: the ngrok tunnel, the server domain and the shared response links people created.
// Only admins change plugins, but everyone sees their state.

import { api, currentUser } from '../api.js';
import { el, icon, copy, setBusy, toast, toastError, confirmDialog, setFieldErrors, clearFieldErrors, methodBadge, timeAgo } from '../ui.js';

const isAdmin = currentUser()?.role === 'admin';
const listSlot = document.getElementById('plugin-list');
const sharesSlot = document.getElementById('share-list');

const STATE = {
  connected: ['Connected', 'badge-success', 'check_circle'],
  connecting: ['Connecting…', 'badge-info', 'progress_activity'],
  disconnected: ['Not connected', 'badge-neutral', 'radio_button_unchecked'],
  error: ['Error', 'badge-danger', 'error'],
};

function stateBadge(state) {
  const [label, cls, ic] = STATE[state] || STATE.disconnected;
  return el('span', { class: `badge ${cls}` }, [icon(ic, 'text-[14px]'), label]);
}

function pluginCard({ iconName, title, badge, intro, children }) {
  return el('section', { class: 'card flex flex-col', 'aria-label': title }, [
    el('div', { class: 'flex items-start gap-3 border-b border-line px-5 py-4' }, [
      el('span', { class: 'grid h-10 w-10 shrink-0 place-items-center rounded-lg bg-slate-900 text-white' }, icon(iconName)),
      el('div', { class: 'min-w-0 flex-1' }, [
        el('div', { class: 'flex flex-wrap items-center gap-2' }, [el('h3', { class: 'text-headline-sm text-ink', text: title }), badge]),
        el('p', { class: 'mt-1 text-body-sm text-slate-500', text: intro }),
      ]),
    ]),
    el('div', { class: 'flex-1 space-y-4 px-5 py-4' }, children),
  ]);
}

function urlRow(url) {
  return el('div', { class: 'flex min-w-0 items-center gap-2 rounded-lg border border-line bg-canvas px-3 py-2' }, [
    icon('public', 'text-[16px] text-slate-400'),
    el('code', { class: 'min-w-0 flex-1 truncate font-mono text-code-md text-ink', text: url, title: url }),
    el('button', { type: 'button', class: 'btn btn-ghost btn-sm btn-icon', 'aria-label': 'Copy address', title: 'Copy address', onclick: () => copy(url, 'Address copied') }, icon('content_copy')),
  ]);
}

// ngrok

function ngrokCard(state, redraw) {
  const n = state.ngrok;
  const children = [];
  if (n.state === 'connected') children.push(urlRow(n.url));
  if (n.state === 'error' && n.error) {
    children.push(el('p', { class: 'flex items-start gap-2 rounded-lg border border-rose-200 bg-rose-50 px-3 py-2 text-body-sm text-rose-800', role: 'alert' }, [icon('error', 'mt-px text-[16px]'), el('span', { class: 'min-w-0 break-words', text: n.error })]));
  }
  children.push(el('ul', { class: 'space-y-1 text-body-sm text-slate-600' }, [
    el('li', { class: 'flex gap-2' }, [icon('lock', 'text-[16px] text-indigo-600'), 'Only shared response links (/s/…) go through the tunnel. Sign-in, the API and every other page stay private.']),
    el('li', { class: 'flex gap-2' }, [icon('info', 'text-[16px] text-indigo-600'), 'Links made through ngrok stop opening while it is disconnected, and change if the ngrok address changes. A reserved domain keeps them stable.']),
  ]));

  if (!isAdmin) {
    children.push(el('p', { class: 'text-body-sm text-slate-500', text: n.state === 'connected' ? 'Connected by an admin.' : 'Ask an admin to connect ngrok to share responses from this server.' }));
  } else {
    children.push(ngrokForm(n, redraw));
  }
  return pluginCard({
    iconName: 'lan',
    title: 'ngrok',
    badge: stateBadge(n.state),
    intro: 'A public HTTPS address for shared response links while Swagger Hub runs on a laptop or inside a private network.',
    children,
  });
}

function ngrokForm(n, redraw) {
  const token = el('input', {
    id: 'ngrok-token', name: 'authtoken', type: 'password', class: 'input input-mono', autocomplete: 'off', spellcheck: 'false',
    placeholder: n.configured ? 'Saved. Paste a new one to replace it.' : 'Paste your authtoken',
  });
  const domain = el('input', { id: 'ngrok-domain', name: 'domain', class: 'input input-mono', value: n.domain || '', placeholder: 'my-team.ngrok-free.app', spellcheck: 'false', autocomplete: 'off' });
  const auto = el('input', { id: 'ngrok-auto', type: 'checkbox', class: 'h-4 w-4 accent-indigo-600', checked: n.auto_connect });
  const save = el('button', { type: 'submit', class: 'btn btn-primary' }, [
    el('span', { class: 'material-symbols-outlined', dataset: { icon: '' }, 'aria-hidden': 'true', text: 'power' }),
    el('span', { dataset: { label: '' }, text: n.state === 'connected' ? 'Save & reconnect' : 'Save & connect' }),
  ]);

  const actions = [save];
  if (n.state === 'connected') {
    actions.push(el('button', { type: 'button', class: 'btn btn-secondary', onclick: (e) => run(e.currentTarget, 'Disconnecting…', () => api.post('/plugins/ngrok/disconnect'), 'ngrok disconnected. Links through it stop opening.') }, [icon('power_off'), 'Disconnect']));
  } else if (n.configured) {
    actions.push(el('button', { type: 'button', class: 'btn btn-secondary', onclick: (e) => run(e.currentTarget, 'Connecting…', () => api.post('/plugins/ngrok/connect')) }, [icon('refresh'), 'Connect']));
  }
  if (n.configured) {
    actions.push(el('button', {
      type: 'button',
      class: 'btn btn-ghost text-rose-600 hover:!bg-rose-50 hover:!text-rose-700 sm:ml-auto',
      onclick: async (e) => {
        const btn = e.currentTarget;
        const ok = await confirmDialog({ title: 'Remove the ngrok authtoken?', message: 'The tunnel closes and the saved authtoken is deleted from this server. Links through ngrok stop opening.', confirmText: 'Remove', danger: true });
        if (ok) run(btn, 'Removing…', () => api.del('/plugins/ngrok'), 'Authtoken removed.');
      },
    }, [icon('delete'), 'Remove authtoken']));
  }

  async function run(btn, busy, call, okMessage) {
    const done = setBusy(btn, busy);
    try {
      const state = await call();
      redraw(state);
      if (state.ngrok.state === 'connected') toast('success', okMessage || 'ngrok connected.');
      else if (state.ngrok.state === 'error') toast('error', 'ngrok could not connect. See the message on the card.');
      else if (okMessage) toast('success', okMessage);
    } catch (err) {
      done();
      toastError(err);
    }
  }

  const form = el('form', { class: 'space-y-3 border-t border-line-soft pt-4', novalidate: true }, [
    el('div', { class: 'grid gap-3 md:grid-cols-2' }, [
      el('div', {}, [
        el('label', { class: 'label', for: 'ngrok-token', text: 'Authtoken' }),
        token,
        el('p', { class: 'field-error', dataset: { errorFor: 'authtoken' }, hidden: true }),
        el('p', { class: 'mt-1 text-body-sm text-slate-500' }, [
          'From ',
          el('a', { href: 'https://dashboard.ngrok.com/get-started/your-authtoken', target: '_blank', rel: 'noopener noreferrer', class: 'text-indigo-600 hover:underline', text: 'dashboard.ngrok.com' }),
          '. Stored encrypted; never shown again.',
        ]),
      ]),
      el('div', {}, [
        el('label', { class: 'label', for: 'ngrok-domain' }, ['Reserved domain ', el('span', { class: 'font-normal text-slate-400', text: '(optional)' })]),
        domain,
        el('p', { class: 'field-error', dataset: { errorFor: 'domain' }, hidden: true }),
        el('p', { class: 'mt-1 text-body-sm text-slate-500', text: 'Your static ngrok domain. Empty lets ngrok pick an address.' }),
      ]),
    ]),
    el('label', { class: 'flex items-center gap-2 text-body-md text-slate-700', for: 'ngrok-auto' }, [auto, 'Connect again when the server starts']),
    el('div', { class: 'flex flex-wrap items-center gap-2' }, actions),
  ]);
  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    clearFieldErrors(form);
    const done = setBusy(save, 'Connecting…');
    try {
      const state = await api.put('/plugins/ngrok', { authtoken: token.value.trim(), domain: domain.value.trim(), auto_connect: auto.checked });
      redraw(state);
      if (state.ngrok.state === 'connected') toast('success', 'ngrok connected.');
      else toast('error', 'Saved, but ngrok could not connect. See the message on the card.');
    } catch (err) {
      done();
      if (err.fields && Object.keys(err.fields).length) setFieldErrors(form, err.fields);
      else toastError(err);
    }
  });
  return form;
}

// Server domain

function domainCard(state) {
  const url = state.public_base_url;
  return pluginCard({
    iconName: 'dns',
    title: 'Server domain',
    badge: url ? el('span', { class: 'badge badge-success' }, [icon('check_circle', 'text-[14px]'), 'Configured']) : el('span', { class: 'badge badge-neutral', text: 'Not set' }),
    intro: 'On a server with its own domain, share links use it directly. Traffic stays on your server, so this is the safer choice when it is available.',
    children: url
      ? [urlRow(url), el('p', { class: 'text-body-sm text-slate-500', text: 'Set by PUBLIC_BASE_URL in the server configuration.' })]
      : [
          el('p', { class: 'text-body-md text-slate-600' }, [
            'Not set. On a public server, add ',
            el('code', { class: 'rounded bg-slate-100 px-1 font-mono text-code-sm', text: 'PUBLIC_BASE_URL=https://swagger-hub.example.com' }),
            ' to its .env and restart it.',
          ]),
        ],
  });
}

// Shared links

function shareState(s) {
  if (s.revoked_at) return ['Revoked', 'badge-neutral'];
  if (new Date(s.expires_at) <= new Date()) return ['Expired', 'badge-neutral'];
  return ['Active', 'badge-success'];
}

function drawShares(shares) {
  if (!shares.length) {
    sharesSlot.replaceChildren(el('div', { class: 'card flex flex-col items-center px-6 py-10 text-center' }, [
      el('span', { class: 'grid h-12 w-12 place-items-center rounded-full bg-slate-100 text-slate-400' }, icon('link')),
      el('p', { class: 'mt-3 text-headline-sm text-ink', text: 'No shared links yet' }),
      el('p', { class: 'mt-1 max-w-md text-body-md text-slate-500', text: 'Send a request with Try It Out on a project, then choose Share on the response.' }),
    ]));
    return;
  }
  sharesSlot.replaceChildren(el('div', { class: 'table-wrap' }, el('table', { class: 'table-base' }, [
    el('thead', {}, el('tr', {}, [
      el('th', { text: 'Response' }),
      isAdmin ? el('th', { class: 'hidden md:table-cell', text: 'Shared by' }) : null,
      el('th', { text: 'Status' }),
      el('th', { class: 'hidden lg:table-cell', text: 'Expires' }),
      el('th', { class: 'hidden sm:table-cell text-right', text: 'Views' }),
      el('th', { class: 'text-right' }, el('span', { class: 'sr-only', text: 'Actions' })),
    ].filter(Boolean))),
    el('tbody', {}, shares.map((s) => shareRow(s, shares))),
  ])));
}

function shareRow(s, shares) {
  const [label, cls] = shareState(s);
  const active = label === 'Active';
  return el('tr', { class: active ? '' : 'opacity-60' }, [
    el('td', {}, el('div', { class: 'min-w-0' }, [
      el('p', { class: 'flex min-w-0 items-center gap-2' }, [methodBadge(s.method, 'shrink-0'), el('span', { class: 'truncate text-label-md text-ink', text: s.title })]),
      el('p', { class: 'mt-0.5 truncate text-body-sm text-slate-500', text: `${s.project_name} · ${s.status} · shared ${timeAgo(s.created_at)}` }),
    ])),
    isAdmin ? el('td', { class: 'hidden text-body-sm text-slate-600 md:table-cell', text: s.created_by_name || '—' }) : null,
    el('td', {}, el('span', { class: `badge ${cls}`, text: label })),
    el('td', { class: 'hidden whitespace-nowrap text-body-sm text-slate-500 lg:table-cell', text: new Date(s.expires_at).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' }) }),
    el('td', { class: 'hidden text-right text-body-sm text-slate-500 sm:table-cell', text: String(s.view_count) }),
    el('td', { class: 'text-right' }, active
      ? el('button', {
          type: 'button',
          class: 'btn btn-ghost btn-sm text-rose-600 hover:!bg-rose-50 hover:!text-rose-700',
          onclick: async () => {
            const ok = await confirmDialog({ title: 'Revoke this link?', message: `"${s.title}" stops opening for everyone who has the link. This cannot be undone.`, confirmText: 'Revoke link', danger: true });
            if (!ok) return;
            try {
              await api.del(`/shares/${s.id}`);
              s.revoked_at = new Date().toISOString();
              drawShares(shares);
              toast('success', 'Link revoked.');
            } catch (err) {
              toastError(err);
            }
          },
        }, [icon('link_off'), el('span', { class: 'hidden sm:inline', text: 'Revoke' })])
      : null),
  ].filter(Boolean));
}

function drawPlugins(state) {
  listSlot.replaceChildren(ngrokCard(state, drawPlugins), domainCard(state));
}

async function load() {
  try {
    const [state, shares] = await Promise.all([api.get('/plugins'), api.get('/shares')]);
    drawPlugins(state);
    drawShares(shares);
  } catch (err) {
    toastError(err);
  }
}

load();

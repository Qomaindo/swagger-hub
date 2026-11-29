// Turns one Try It Out response into a read-only public link. The server builds the snapshot from
// its own copy of the response (result_id, or history_id for a history entry), hides sensitive
// headers and secret values, and returns the link only once. It stores just a hash of it.

import { api, currentUser } from './api.js';
import { el, icon, openModal, copy, setBusy, toast, toastError } from './ui.js';

const EXPIRIES = [
  ['1h', '1 hour'],
  ['24h', '24 hours'],
  ['7d', '7 days'],
  ['30d', '30 days'],
];
const KIND_LABEL = { domain: 'Server domain', ngrok: 'ngrok tunnel' };

function hostOf(url) {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}

function plural(n, word) {
  return `${n} ${word}${n === 1 ? '' : 's'}`;
}

export async function openShareDialog({ projectId, endpointId, resultId, historyId }) {
  const body = el('div', { class: 'mt-4 space-y-4' }, el('div', { class: 'skeleton h-24 w-full' }));
  const root = el('div', { class: 'fixed inset-0 z-[55]', hidden: true }, [
    el('div', { class: 'modal-backdrop', dataset: { close: '' } }),
    el('div', { class: 'relative flex min-h-full items-center justify-center p-4' }, [
      el('div', { class: 'modal-panel max-w-lg p-6', role: 'dialog', 'aria-modal': 'true', 'aria-labelledby': 'share-title' }, [
        el('div', { class: 'flex items-start justify-between gap-3' }, [
          el('div', { class: 'flex items-center gap-3' }, [
            el('span', { class: 'grid h-9 w-9 shrink-0 place-items-center rounded-full bg-indigo-50 text-indigo-600' }, icon('share')),
            el('h2', { id: 'share-title', class: 'text-headline-sm text-ink', text: 'Share this response' }),
          ]),
          el('button', { type: 'button', class: 'btn btn-ghost btn-sm btn-icon', dataset: { close: '' }, 'aria-label': 'Close' }, icon('close')),
        ]),
        body,
      ]),
    ]),
  ]);
  document.body.appendChild(root);
  const close = openModal(root, { onClose: () => root.remove() });

  let plugins;
  try {
    plugins = await api.get('/plugins');
  } catch (err) {
    toastError(err);
    close();
    return;
  }
  const targets = [];
  if (plugins.public_base_url) targets.push(['domain', hostOf(plugins.public_base_url)]);
  if (plugins.ngrok.state === 'connected') targets.push(['ngrok', hostOf(plugins.ngrok.url)]);
  if (!targets.length) {
    body.replaceChildren(...noAddress(close));
    body.querySelector('a[href]')?.focus();
    return;
  }

  // Step 1: how long the link lives

  const expiry = el('select', { id: 'share-expiry', class: 'select' },
    EXPIRIES.map(([v, l]) => el('option', { value: v, text: l, selected: v === '7d' })));
  const error = el('p', { class: 'field-error', hidden: true });
  const create = el('button', { type: 'submit', class: 'btn btn-primary' }, [
    el('span', { class: 'material-symbols-outlined', dataset: { icon: '' }, 'aria-hidden': 'true', text: 'link' }),
    el('span', { dataset: { label: '' }, text: 'Create link' }),
  ]);
  const where = targets.map(([kind, host]) => `${host} (${KIND_LABEL[kind]})`).join(' and ');
  const form = el('form', { class: 'space-y-4', novalidate: true }, [
    el('p', { class: 'text-body-md text-slate-600', text: 'Anyone with the link can open a read-only copy of this response, and nothing else in Swagger Hub. No sign-in needed.' }),
    el('ul', { class: 'space-y-1.5 rounded-lg border border-line bg-canvas px-3 py-2.5 text-body-sm text-slate-600' }, [
      el('li', { class: 'flex gap-2' }, [
        icon('shield_lock', 'text-[16px] text-indigo-600'),
        el('span', { text: 'Cookies, Authorization and other sensitive headers are left out. Tokens, API keys and secret variables are replaced with [hidden].' }),
      ]),
      el('li', { class: 'flex gap-2' }, [icon('public', 'text-[16px] text-indigo-600'), el('span', { class: 'min-w-0 break-words', text: `Opens at ${where}.` })]),
    ]),
    el('div', {}, [el('label', { class: 'label', for: 'share-expiry', text: 'Link expires after' }), expiry, error]),
    el('div', { class: 'flex justify-end gap-2' }, [el('button', { type: 'button', class: 'btn btn-secondary', dataset: { close: '' }, text: 'Cancel' }), create]),
  ]);
  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    error.hidden = true;
    const done = setBusy(create, 'Creating…');
    try {
      const share = await api.post(`/projects/${projectId}/shares`, { result_id: resultId || '', history_id: historyId || 0, endpoint_id: endpointId || 0, expires_in: expiry.value });
      showLinks(share);
    } catch (err) {
      done();
      const msg = err.fields && Object.values(err.fields)[0];
      if (msg) {
        error.textContent = msg;
        error.hidden = false;
      } else {
        toastError(err);
      }
    }
  });
  body.replaceChildren(form);
  expiry.focus();

  // Step 2: copy the link

  function showLinks(share) {
    const expires = new Date(share.expires_at).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
    const rows = share.links.map((l, i) =>
      el('div', {}, [
        el('label', { class: 'label', for: `share-link-${i}`, text: KIND_LABEL[l.kind] || l.kind }),
        el('div', { class: 'flex gap-2' }, [
          el('input', { id: `share-link-${i}`, class: 'input input-mono min-w-0 flex-1 text-body-sm', readonly: true, value: l.url, onfocus: (e) => e.target.select() }),
          el('button', { type: 'button', class: 'btn btn-secondary shrink-0', onclick: () => copy(l.url, 'Link copied') }, [icon('content_copy'), 'Copy']),
        ]),
      ]),
    );
    const removed = [share.hidden_headers ? plural(share.hidden_headers, 'header') : '', share.redactions ? plural(share.redactions, 'secret value') : ''].filter(Boolean);
    const removedNote = removed.length ? `Removed before sharing: ${removed.join(', ')}.` : 'No sensitive headers or secret values were found in this response.';

    const revoke = el('button', { type: 'button', class: 'btn btn-ghost text-rose-600 hover:!bg-rose-50 hover:!text-rose-700' }, [
      el('span', { class: 'material-symbols-outlined', dataset: { icon: '' }, 'aria-hidden': 'true', text: 'link_off' }),
      el('span', { dataset: { label: '' }, text: 'Revoke link' }),
    ]);
    revoke.addEventListener('click', async () => {
      const done = setBusy(revoke, 'Revoking…');
      try {
        await api.del(`/shares/${share.id}`);
        toast('success', 'Link revoked. It no longer opens.');
        close();
      } catch (err) {
        done();
        toastError(err);
      }
    });

    body.replaceChildren(
      el('div', { class: 'space-y-3' }, rows),
      el('div', { class: 'space-y-1 text-body-sm text-slate-500' }, [
        el('p', { text: `Expires ${expires}. ${removedNote}` }),
        el('p', {}, ['Copy it now: for safety the link is not shown again. You can revoke it any time on the ', el('a', { href: '/plugins', class: 'text-indigo-600 hover:underline', text: 'Plugin page' }), '.']),
      ]),
      el('div', { class: 'flex flex-wrap justify-between gap-2' }, [revoke, el('button', { type: 'button', class: 'btn btn-primary', dataset: { close: '' }, text: 'Done' })]),
    );
    body.querySelector('input')?.focus();
  }
}

// Links need ngrok or a server domain first, both set up on the Plugin page.
function noAddress(close) {
  const admin = currentUser()?.role === 'admin';
  return [
    el('div', { class: 'flex items-start gap-2 rounded-lg border border-sky-200 bg-sky-50 px-3 py-3 text-body-md text-sky-900' }, [
      icon('info', 'mt-px'),
      el('div', { class: 'min-w-0 space-y-1' }, [
        el('p', { class: 'font-medium', text: 'No public address for share links yet' }),
        el('p', {
          class: 'text-body-sm',
          text: admin
            ? 'Connect ngrok on the Plugin page so people outside this network can open the link. On a server with its own domain, set PUBLIC_BASE_URL instead.'
            : 'An admin has to connect ngrok on the Plugin page first (or give the server a public domain). Ask an admin, then share again.',
        }),
      ]),
    ]),
    el('div', { class: 'flex justify-end gap-2' }, [
      el('button', { type: 'button', class: 'btn btn-secondary', onclick: close, text: 'Close' }),
      el('a', { href: '/plugins', class: 'btn btn-primary' }, [icon('extension'), admin ? 'Open Plugin page' : 'View Plugin page']),
    ]),
  ];
}

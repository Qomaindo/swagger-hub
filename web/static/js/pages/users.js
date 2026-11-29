// User List. Admins can add users, change roles inline and deactivate or reactivate accounts.
// Everyone else gets a read-only table.

import { api, currentUser } from '../api.js';
import { el, icon, avatar, timeAgo, formatDate, toast, toastError, copy, openModal, confirmDialog, setBusy, setFieldErrors, clearFieldErrors, debounce } from '../ui.js';

const me = currentUser();
const isAdmin = !!me && me.role === 'admin';
const ROLES = [
  ['admin', 'Admin'],
  ['developer', 'Developer'],
  ['viewer', 'Viewer'],
];
const ROLE_LABEL = Object.fromEntries(ROLES);
const ROLE_BADGE = { admin: 'badge-version font-sans', developer: 'badge-success', viewer: 'badge-neutral' };

const root = document.getElementById('users-root');
const search = document.getElementById('user-search');
const countBadge = document.getElementById('user-count');
const roleChips = [...document.querySelectorAll('[data-role]')];

let users = [];
let roleFilter = '';

function matches(u, q) {
  if (roleFilter && u.role !== roleFilter) return false;
  if (!q) return true;
  return u.name.toLowerCase().includes(q) || u.email.toLowerCase().includes(q);
}

function renderCounts() {
  countBadge.hidden = false;
  countBadge.textContent = String(users.length);
  roleChips.forEach((chip) => {
    const n = chip.dataset.role ? users.filter((u) => u.role === chip.dataset.role).length : users.length;
    chip.querySelector('[data-count]').textContent = String(n);
    chip.setAttribute('aria-pressed', String(chip.dataset.role === roleFilter));
  });
}

function render() {
  renderCounts();
  const q = search.value.trim().toLowerCase();
  const list = users.filter((u) => matches(u, q));
  root.setAttribute('aria-busy', 'false');
  if (!list.length) {
    root.replaceChildren(
      el('div', { class: 'card px-6 py-14 text-center' }, [
        el('span', { class: 'mx-auto grid h-12 w-12 place-items-center rounded-full bg-slate-100 text-slate-500' }, icon('person_search')),
        el('p', { class: 'mt-3 text-headline-sm text-ink', text: 'No users match' }),
        el('p', { class: 'mt-1 text-body-md text-slate-500', text: 'Try another name, email or role.' }),
      ]),
    );
    return;
  }
  root.replaceChildren(
    el('div', { class: 'table-wrap' }, [
      el('table', { class: 'table-base' }, [
        el('thead', {}, el('tr', {}, [
          el('th', { text: 'User' }),
          el('th', { text: 'Role' }),
          el('th', { class: 'hidden sm:table-cell', text: 'Status' }),
          el('th', { class: 'hidden md:table-cell', text: 'Last login' }),
          el('th', { class: 'hidden lg:table-cell', text: 'Added' }),
          isAdmin ? el('th', { class: 'text-right' }, el('span', { class: 'sr-only', text: 'Actions' })) : null,
        ])),
        el('tbody', {}, list.map(row)),
      ]),
    ]),
  );
}

function row(u) {
  const self = me && u.id === me.id;
  const inactive = u.status !== 'active';
  return el('tr', { class: inactive ? 'bg-slate-50/60' : '', dataset: { userId: u.id } }, [
    el('td', {}, el('div', { class: `flex min-w-0 items-center gap-3${inactive ? ' opacity-60' : ''}` }, [
      avatar(u),
      el('div', { class: 'min-w-0' }, [
        el('p', { class: 'flex items-center gap-1.5 truncate font-medium text-ink' }, [
          el('span', { class: 'truncate', text: u.name }),
          self ? el('span', { class: 'badge badge-neutral', text: 'You' }) : null,
          inactive ? el('span', { class: 'badge badge-neutral sm:hidden', text: 'Inactive' }) : null,
        ]),
        el('p', { class: 'truncate text-body-sm text-slate-500', text: u.email }),
      ]),
    ])),
    el('td', {}, isAdmin && !self ? roleSelect(u) : el('span', { class: `badge ${ROLE_BADGE[u.role] || 'badge-neutral'}`, text: ROLE_LABEL[u.role] || u.role })),
    el('td', { class: 'hidden sm:table-cell' }, el('span', { class: 'inline-flex items-center gap-1.5 whitespace-nowrap text-body-sm' }, [
      el('span', { class: `dot ${inactive ? 'bg-slate-400' : 'bg-emerald-500'}`, 'aria-hidden': 'true' }),
      el('span', { class: inactive ? 'text-slate-500' : 'text-ink', text: inactive ? 'Inactive' : 'Active' }),
    ])),
    el('td', {
      class: 'hidden whitespace-nowrap text-body-sm text-slate-600 md:table-cell',
      title: u.last_login_at ? new Date(u.last_login_at).toLocaleString() : '',
      text: u.last_login_at ? timeAgo(u.last_login_at) : 'Never',
    }),
    el('td', { class: 'hidden whitespace-nowrap text-body-sm text-slate-600 lg:table-cell', text: formatDate(u.created_at) }),
    isAdmin ? el('td', { class: 'text-right' }, self ? null : statusButton(u)) : null,
  ]);
}

function roleSelect(u) {
  const select = el('select', {
    class: 'select h-8 w-36 text-body-sm',
    'aria-label': `Role for ${u.name}`,
  }, ROLES.map(([value, label]) => el('option', { value, text: label })));
  select.value = u.role;
  select.addEventListener('change', async () => {
    const role = select.value;
    const ok = await confirmDialog({
      title: `Change ${u.name}'s role?`,
      message: `${ROLE_LABEL[u.role]} → ${ROLE_LABEL[role]}. It applies on their next request.`,
      confirmText: 'Change role',
    });
    if (!ok) {
      select.value = u.role;
      return;
    }
    select.disabled = true;
    try {
      replaceUser(await api.patch(`/users/${u.id}`, { role }));
      toast('success', `${u.name} is now ${articleFor(ROLE_LABEL[role])} ${ROLE_LABEL[role].toLowerCase()}.`);
    } catch (err) {
      select.value = u.role;
      select.disabled = false;
      toastError(err);
    }
  });
  return select;
}

function statusButton(u) {
  const active = u.status === 'active';
  const button = el('button', {
    type: 'button',
    class: `btn btn-sm whitespace-nowrap ${active ? 'btn-ghost text-rose-600 hover:bg-rose-50' : 'btn-secondary'}`,
  }, [
    el('span', { class: 'material-symbols-outlined', dataset: { icon: '' }, 'aria-hidden': 'true', text: active ? 'person_off' : 'person_check' }),
    el('span', { dataset: { label: '' }, text: active ? 'Deactivate' : 'Activate' }),
  ]);
  button.addEventListener('click', async () => {
    const ok = await confirmDialog(active
      ? { title: `Deactivate ${u.name}?`, message: 'They are signed out on their next request and cannot log in until reactivated.', confirmText: 'Deactivate', danger: true }
      : { title: `Activate ${u.name}?`, message: `They can sign in again as ${articleFor(ROLE_LABEL[u.role])} ${ROLE_LABEL[u.role].toLowerCase()}.`, confirmText: 'Activate' });
    if (!ok) return;
    const restore = setBusy(button, active ? 'Deactivating…' : 'Activating…');
    try {
      replaceUser(await api.patch(`/users/${u.id}`, { status: active ? 'inactive' : 'active' }));
      toast('success', active ? `Deactivated ${u.name}.` : `Activated ${u.name}.`);
    } catch (err) {
      restore();
      toastError(err);
    }
  });
  return button;
}

function articleFor(word) {
  return /^[aeiou]/i.test(word) ? 'an' : 'a';
}

function replaceUser(updated) {
  users = users.map((u) => (u.id === updated.id ? updated : u));
  render();
}

// Add User modal

const PW_CHARS = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnpqrstuvwxyz23456789!@#$%*-_';

function generatePassword(length = 16) {
  const out = [];
  const buf = new Uint32Array(1);
  while (out.length < length) {
    crypto.getRandomValues(buf);
    // Rejection sampling keeps every character equally likely.
    const limit = Math.floor(0x100000000 / PW_CHARS.length) * PW_CHARS.length;
    if (buf[0] < limit) out.push(PW_CHARS[buf[0] % PW_CHARS.length]);
  }
  return out.join('');
}

function field(id, labelText, input, errorFor, hint) {
  return el('div', {}, [
    el('label', { class: 'label', for: id, text: labelText }),
    input,
    el('p', { class: 'field-error', hidden: true, dataset: { errorFor } }),
    hint ? el('p', { class: 'mt-1 text-body-sm text-slate-500', text: hint }) : null,
  ]);
}

function openAddUser() {
  const name = el('input', { id: 'new-user-name', name: 'name', class: 'input', maxlength: '100', autocomplete: 'off', placeholder: 'Jane Cooper', required: true });
  const email = el('input', { id: 'new-user-email', name: 'email', type: 'email', class: 'input', maxlength: '254', autocomplete: 'off', placeholder: 'jane@company.com', required: true });
  const role = el('select', { id: 'new-user-role', name: 'role', class: 'select' }, ROLES.map(([value, label]) => el('option', { value, text: label })));
  role.value = 'developer';
  const password = el('input', { id: 'new-user-password', name: 'password', type: 'password', class: 'input input-mono rounded-r-none', autocomplete: 'new-password', spellcheck: 'false', minlength: '8', required: true });
  const showBtn = el('button', { type: 'button', class: 'btn btn-secondary btn-icon -ml-px rounded-none', 'aria-label': 'Show password', title: 'Show password' }, icon('visibility'));
  const copyBtn = el('button', { type: 'button', class: 'btn btn-secondary btn-icon -ml-px rounded-none', 'aria-label': 'Copy password', title: 'Copy password' }, icon('content_copy'));
  const genBtn = el('button', { type: 'button', class: 'btn btn-secondary -ml-px rounded-l-none whitespace-nowrap' }, [icon('autorenew'), 'Generate']);
  const submit = el('button', { type: 'submit', class: 'btn btn-primary' }, [
    el('span', { class: 'material-symbols-outlined', dataset: { icon: '' }, 'aria-hidden': 'true', text: 'person_add' }),
    el('span', { dataset: { label: '' }, text: 'Add user' }),
  ]);

  const setVisible = (on) => {
    password.type = on ? 'text' : 'password';
    showBtn.replaceChildren(icon(on ? 'visibility_off' : 'visibility'));
    showBtn.setAttribute('aria-label', on ? 'Hide password' : 'Show password');
    showBtn.title = on ? 'Hide password' : 'Show password';
  };
  showBtn.addEventListener('click', () => setVisible(password.type === 'password'));
  genBtn.addEventListener('click', () => {
    password.value = generatePassword();
    setVisible(true);
    password.focus();
    password.select();
  });
  copyBtn.addEventListener('click', () => {
    if (password.value) copy(password.value, 'Password copied');
  });

  const formEl = el('form', { class: 'modal-panel max-w-lg overflow-hidden', role: 'dialog', 'aria-modal': 'true', 'aria-labelledby': 'add-user-title', novalidate: true }, [
    el('div', { class: 'aurora-strip' }),
    el('div', { class: 'flex items-start gap-4 px-6 pb-4 pt-5' }, [
      el('span', { class: 'grid h-10 w-10 shrink-0 place-items-center rounded-lg bg-indigo-50 text-indigo-600' }, icon('person_add')),
      el('div', { class: 'min-w-0 flex-1' }, [
        el('h2', { id: 'add-user-title', class: 'text-headline-md text-ink', text: 'Add user' }),
        el('p', { class: 'mt-1 text-body-md text-slate-500', text: 'Create an account and share the temporary password with them privately.' }),
      ]),
      el('button', { type: 'button', class: 'btn btn-ghost btn-sm btn-icon', dataset: { close: '' }, 'aria-label': 'Close' }, icon('close')),
    ]),
    el('div', { class: 'space-y-4 px-6 pb-6' }, [
      field('new-user-name', 'Full name', name, 'name'),
      field('new-user-email', 'Email', email, 'email'),
      field('new-user-role', 'Role', role, 'role', 'Admins manage users; developers import and edit; viewers only read.'),
      el('div', {}, [
        el('label', { class: 'label', for: 'new-user-password', text: 'Temporary password' }),
        el('div', { class: 'flex' }, [password, showBtn, copyBtn, genBtn]),
        el('p', { class: 'field-error', hidden: true, dataset: { errorFor: 'password' } }),
        el('p', { class: 'mt-1 text-body-sm text-slate-500', text: 'At least 8 characters. They can change it in Setting Profile.' }),
      ]),
    ]),
    el('div', { class: 'flex justify-end gap-2 border-t border-line bg-canvas px-6 py-3' }, [el('button', { type: 'button', class: 'btn btn-secondary', dataset: { close: '' } }, 'Cancel'), submit]),
  ]);
  const modal = el('div', { class: 'fixed inset-0 z-50 overflow-y-auto', hidden: true }, [
    el('div', { class: 'modal-backdrop', dataset: { close: '' } }),
    el('div', { class: 'relative flex min-h-full items-start justify-center p-4 sm:p-10' }, formEl),
  ]);
  document.body.appendChild(modal);
  const close = openModal(modal, { initialFocus: name, onClose: () => modal.remove() });

  formEl.addEventListener('submit', async (ev) => {
    ev.preventDefault();
    clearFieldErrors(formEl);
    const payload = { name: name.value.trim(), email: email.value.trim(), role: role.value, password: password.value };
    const local = {};
    if (!payload.name) local.name = 'Enter their name.';
    if (!payload.email) local.email = 'Enter their email address.';
    else if (!email.checkValidity()) local.email = 'Enter a valid email address.';
    if (payload.password.length < 8) local.password = 'Use at least 8 characters, or press Generate.';
    if (setFieldErrors(formEl, local)) return;

    const restore = setBusy(submit, 'Adding…');
    try {
      const created = await api.post('/users', payload);
      users = [...users, created].sort((a, b) => a.name.localeCompare(b.name));
      close();
      render();
      toast('success', `Added ${created.name}. Share the temporary password with them privately.`);
    } catch (err) {
      restore();
      if (err.fields && Object.keys(err.fields).length) setFieldErrors(formEl, err.fields);
      else if (err.status === 409) setFieldErrors(formEl, { email: 'A user with this email already exists.' });
      else toastError(err);
    }
  });
}

search.addEventListener('input', debounce(render, 120));
roleChips.forEach((chip) => {
  chip.addEventListener('click', () => {
    roleFilter = chip.dataset.role;
    render();
  });
});
const addBtn = document.querySelector('[data-action="add-user"]');
if (addBtn && isAdmin) addBtn.addEventListener('click', openAddUser);

async function load() {
  try {
    users = (await api.get('/users')) || [];
    render();
  } catch (err) {
    root.setAttribute('aria-busy', 'false');
    root.replaceChildren(
      el('div', { class: 'card flex flex-col items-center px-6 py-14 text-center', role: 'alert' }, [
        el('span', { class: 'grid h-12 w-12 place-items-center rounded-full bg-rose-50 text-rose-600' }, icon('cloud_off')),
        el('p', { class: 'mt-3 text-headline-sm text-ink', text: 'Could not load users' }),
        el('p', { class: 'mt-1 text-body-md text-slate-500', text: err.message }),
        el('button', { type: 'button', class: 'btn btn-secondary btn-sm mt-4', onclick: () => location.reload() }, [icon('refresh'), 'Try again']),
      ]),
    );
  }
}

load();

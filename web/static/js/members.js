// Members tab. A project is visible only to its members. Viewers read the docs and use Try It
// Out, editors can also change endpoints and environments and re-import. Admins see every project
// without being members, and only they manage members.

import { api } from './api.js';
import { el, icon, avatar, confirmDialog, toast, toastError, setBusy, setFieldErrors, clearFieldErrors, timeAgo } from './ui.js';

const PROJECT_ROLES = [
  ['viewer', 'Viewer', 'Read the docs, use Try It Out, export'],
  ['editor', 'Editor', 'Also edit endpoints and environments, re-import'],
];
const ROLE_LABEL = Object.fromEntries(PROJECT_ROLES.map(([v, l]) => [v, l]));
const USER_ROLE_LABEL = { admin: 'Admin', developer: 'Developer', viewer: 'Viewer' };

export async function renderMembers(panel, ctx) {
  const manage = ctx.canManage;
  let members = await api.get(`/projects/${ctx.projectId}/members`);
  // Only admins need the user list, to pick who to add.
  let users = manage ? await api.get('/users') : [];

  const list = el('div');
  const countBadge = document.querySelector('[data-member-total]');

  function draw() {
    if (countBadge) {
      countBadge.hidden = false;
      countBadge.textContent = String(members.length);
    }
    list.replaceChildren(
      members.length
        ? el('div', { class: 'table-wrap' }, el('table', { class: 'table-base' }, [
            el('thead', {}, el('tr', {}, [
              el('th', { text: 'Member' }),
              el('th', { text: 'Project role' }),
              el('th', { class: 'hidden md:table-cell', text: 'Added' }),
              manage ? el('th', { class: 'text-right' }, el('span', { class: 'sr-only', text: 'Actions' })) : null,
            ])),
            el('tbody', {}, members.map(row)),
          ]))
        : el('div', { class: 'card flex flex-col items-center px-6 py-12 text-center' }, [
            el('span', { class: 'grid h-12 w-12 place-items-center rounded-full bg-slate-100 text-slate-400' }, icon('group_off')),
            el('p', { class: 'mt-3 text-headline-sm text-ink', text: 'No members yet' }),
            el('p', { class: 'mt-1 max-w-sm text-body-md text-slate-500', text: manage ? 'Add people below. Until then only admins can open this project.' : 'Only admins can open this project.' }),
          ]),
    );
  }

  function row(m) {
    const inactive = m.status !== 'active';
    return el('tr', { class: inactive ? 'opacity-60' : '' }, [
      el('td', {}, el('div', { class: 'flex items-center gap-3' }, [
        avatar(m),
        el('div', { class: 'min-w-0' }, [
          el('p', { class: 'truncate text-label-md text-ink' }, [
            m.name,
            el('span', { class: 'ml-2 badge badge-neutral', text: USER_ROLE_LABEL[m.user_role] || m.user_role }),
            inactive ? el('span', { class: 'ml-1 badge badge-neutral', text: 'Inactive' }) : null,
          ]),
          el('p', { class: 'truncate text-body-sm text-slate-500', text: m.email }),
        ]),
      ])),
      el('td', {}, manage ? roleSelect(m) : el('span', { class: `badge ${m.role === 'editor' ? 'badge-info' : 'badge-neutral'}`, text: ROLE_LABEL[m.role] || m.role })),
      el('td', { class: 'hidden whitespace-nowrap text-body-sm text-slate-500 md:table-cell', title: m.added_by_name ? `Added by ${m.added_by_name}` : '' }, timeAgo(m.created_at)),
      manage
        ? el('td', { class: 'text-right' }, el('button', {
            type: 'button',
            class: 'btn btn-ghost btn-sm text-rose-600 hover:!bg-rose-50 hover:!text-rose-700',
            onclick: () => remove(m),
          }, [icon('person_remove'), el('span', { class: 'hidden sm:inline', text: 'Remove' })]))
        : null,
    ]);
  }

  function roleSelect(m) {
    const select = el('select', { class: 'select h-8 w-32 text-body-sm', 'aria-label': `Project role of ${m.name}` },
      PROJECT_ROLES.map(([v, l]) => el('option', { value: v, text: l, selected: v === m.role })));
    select.addEventListener('change', async () => {
      const previous = m.role;
      select.disabled = true;
      try {
        const updated = await api.patch(`/projects/${ctx.projectId}/members/${m.user_id}`, { role: select.value });
        Object.assign(m, updated);
        toast('success', `${m.name} is now ${ROLE_LABEL[m.role]} on this project.`);
      } catch (err) {
        select.value = previous;
        toastError(err);
      } finally {
        select.disabled = false;
      }
    });
    return select;
  }

  async function remove(m) {
    const ok = await confirmDialog({
      title: `Remove ${m.name}?`,
      message: `${m.name} will no longer see this project, its endpoints or its environments. You can add them again later.`,
      confirmText: 'Remove member',
      danger: true,
    });
    if (!ok) return;
    try {
      await api.del(`/projects/${ctx.projectId}/members/${m.user_id}`);
      members = members.filter((x) => x.user_id !== m.user_id);
      draw();
      drawAddForm();
      toast('success', `Removed ${m.name}.`);
    } catch (err) {
      toastError(err);
    }
  }

  const addSlot = el('div');
  function drawAddForm() {
    if (!manage) return;
    const memberIds = new Set(members.map((m) => m.user_id));
    // Admins already see everything; inactive users can't sign in.
    const candidates = users.filter((u) => u.role !== 'admin' && u.status === 'active' && !memberIds.has(u.id));
    const userSelect = el('select', { id: 'member-user', name: 'user_id', class: 'select', disabled: !candidates.length }, [
      el('option', { value: '', text: candidates.length ? 'Choose a user…' : 'Everyone already has access' }),
      ...candidates.map((u) => el('option', { value: u.id, text: `${u.name} · ${u.email}` })),
    ]);
    const roleSelect = el('select', { id: 'member-role', name: 'role', class: 'select' },
      PROJECT_ROLES.map(([v, l, hint]) => el('option', { value: v, text: `${l} — ${hint}` })));
    const submit = el('button', { type: 'submit', class: 'btn btn-primary', disabled: !candidates.length }, [
      el('span', { class: 'material-symbols-outlined', dataset: { icon: '' }, 'aria-hidden': 'true', text: 'person_add' }),
      el('span', { dataset: { label: '' }, text: 'Add member' }),
    ]);
    const form = el('form', { class: 'card space-y-3 p-4', novalidate: true }, [
      el('div', {}, [
        el('h3', { class: 'text-headline-sm text-ink', text: 'Add a member' }),
        el('p', { class: 'mt-0.5 text-body-sm text-slate-500', text: 'Only members (and admins) can open this project.' }),
      ]),
      el('div', { class: 'grid gap-3 md:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto] md:items-start' }, [
        el('div', {}, [
          el('label', { class: 'label', for: 'member-user', text: 'User' }),
          userSelect,
          el('p', { class: 'field-error', dataset: { errorFor: 'user_id' }, hidden: true }),
        ]),
        el('div', {}, [
          el('label', { class: 'label', for: 'member-role', text: 'Project role' }),
          roleSelect,
          el('p', { class: 'field-error', dataset: { errorFor: 'role' }, hidden: true }),
        ]),
        el('div', { class: 'md:pt-6' }, submit),
      ]),
    ]);
    form.addEventListener('submit', async (e) => {
      e.preventDefault();
      clearFieldErrors(form);
      if (!userSelect.value) {
        setFieldErrors(form, { user_id: 'Choose a user.' });
        return;
      }
      const done = setBusy(submit, 'Adding…');
      try {
        const m = await api.post(`/projects/${ctx.projectId}/members`, { user_id: Number(userSelect.value), role: roleSelect.value });
        members = [...members, m];
        draw();
        drawAddForm();
        toast('success', `${m.name} can now open this project as ${ROLE_LABEL[m.role]}.`);
      } catch (err) {
        done();
        if (err.fields && Object.keys(err.fields).length) setFieldErrors(form, err.fields);
        else toastError(err);
      }
    });
    addSlot.replaceChildren(form);
  }

  const intro = el('div', { class: 'flex flex-col gap-1' }, [
    el('h2', { class: 'text-headline-md text-ink', text: 'Members' }),
    el('p', { class: 'text-body-md text-slate-500', text: manage
      ? 'People who can open this project. Admins open every project whether or not they are listed.'
      : 'People who can open this project. Admins can open every project, and they manage this list.' }),
  ]);

  draw();
  drawAddForm();
  panel.replaceChildren(el('div', { class: 'space-y-4' }, [intro, addSlot, list]));
}

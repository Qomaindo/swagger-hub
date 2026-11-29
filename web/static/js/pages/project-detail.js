// Project page. The API List tab is api-list.js, with try-it.js per endpoint. The other tabs are
// loaded on demand.

import { api, boot, currentUser } from '../api.js';
import { el, icon, toast, toastError, FORMAT_LABELS } from '../ui.js';
import { renderApiList } from '../api-list.js';

const projectId = boot().project_id;
// The server put the caller's role in this project into the boot data. Admins get editor.
const editable = boot().project_role === 'editor';
const canManage = boot().can_manage === true;

// ctx is shared with the tabs. envs hold revealed secrets for developers and admins, masked ones
// for viewers. onEnvChange listeners run after the active environment or an environment's values
// change.
//
// preferredId is the user's "Default environment" preference when it differs from the project's
// active one. It only affects this user's Try It Out and header selector, and is cleared once they
// choose or activate an environment.
export const ctx = {
  projectId,
  project: null,
  envs: [],
  // endpoints is the flat list of the project's endpoints (the login helper picks one).
  endpoints: [],
  editable,
  canManage,
  preferredId: null,
  get activeEnv() {
    return this.envs.find((e) => e.id === this.preferredId) || this.envs.find((e) => e.is_active) || this.envs[0] || null;
  },
  listeners: new Set(),
  onEnvChange(fn) {
    this.listeners.add(fn);
    return () => this.listeners.delete(fn);
  },
  envChanged() {
    renderEnvSelect();
    this.listeners.forEach((fn) => fn(this.activeEnv));
  },
  async reloadEnvs() {
    this.envs = (await api.get(`/projects/${projectId}/environments${editable ? '?reveal=1' : ''}`)) || [];
    this.envChanged();
  },
  // Redraws the API List tab and keeps its filters. With openId, that endpoint is opened and
  // scrolled to.
  async reloadEndpoints({ openId } = {}) {
    const endpoints = await api.get(`/projects/${projectId}/endpoints`);
    this.endpoints = flatEndpoints(endpoints);
    document.querySelector('[data-endpoint-total]').textContent = String(endpoints.total);
    if (openId) history.replaceState(null, '', `#ep-${openId}`);
    renderApiList(panels.api, endpoints, this);
  },
};

const envSelect = document.getElementById('env-select');
const panels = {
  api: document.getElementById('panel-api'),
  env: document.getElementById('panel-env'),
  members: document.getElementById('panel-members'),
  changes: document.getElementById('panel-changes'),
  activity: document.getElementById('panel-activity'),
};
const HASHES = { env: '#env', members: '#members', changes: '#changes', activity: '#activity' };
const tabs = [...document.querySelectorAll('[role=tab][data-tab]')];
let envTabLoaded = false;
let membersTabLoaded = false;

function renderHeader(p) {
  document.querySelector('[data-project-name]').textContent = p.name;
  document.title = `${p.name} · Swagger Hub`;
  const version = document.querySelector('[data-project-version]');
  version.hidden = !p.version;
  version.textContent = p.version ? `v${p.version}` : '';
  const format = document.querySelector('[data-project-format]');
  format.hidden = false;
  format.textContent = FORMAT_LABELS[p.source_format] || p.source_format;
  document.querySelector('[data-project-description]').textContent = p.description || '';
  document.getElementById('export-link').href = `/api/v1/projects/${projectId}/export`;
  const crumb = document.querySelector('[data-crumb-current]');
  if (crumb) crumb.textContent = p.name;
}

function renderEnvSelect() {
  const active = ctx.activeEnv;
  envSelect.replaceChildren(...ctx.envs.map((e) => el('option', { value: e.id, text: e.env_name })));
  envSelect.disabled = ctx.envs.length < 2;
  if (active) envSelect.value = String(active.id);
  const target = active && active.base_url ? active.base_url : 'No base URL set';
  const projectActive = ctx.envs.find((e) => e.is_active);
  envSelect.title = active && active.id === ctx.preferredId && projectActive
    ? `${target}\nYour default environment. The project's active one is ${projectActive.env_name}.`
    : target;
}

// Matched by name, ignoring case.
function preferredEnvId(envs) {
  const name = (currentUser()?.preferences?.default_env || '').trim().toLowerCase();
  if (!name) return null;
  const match = envs.find((e) => e.env_name.toLowerCase() === name);
  return match && !match.is_active ? match.id : null;
}

envSelect.addEventListener('change', async () => {
  const id = Number(envSelect.value);
  if (!editable) {
    // Viewers can't switch the project's shared active environment; their choice applies to
    // their own Try It Out until the page is reloaded.
    const chosen = ctx.envs.find((e) => e.id === id);
    ctx.preferredId = chosen && !chosen.is_active ? id : null;
    ctx.envChanged();
    toast('info', `Using ${chosen ? chosen.env_name : 'that'} for your requests. Only project editors change the shared environment.`);
    return;
  }
  const previous = ctx.activeEnv;
  const previousPreferred = ctx.preferredId;
  ctx.preferredId = null;
  ctx.envs.forEach((e) => {
    e.is_active = e.id === id;
  });
  ctx.envChanged();
  try {
    await api.post(`/projects/${projectId}/environments/${id}/activate`);
    toast('success', `Using the ${ctx.activeEnv.env_name} environment.`);
  } catch (err) {
    ctx.envs.forEach((e) => {
      e.is_active = previous && e.id === previous.id;
    });
    ctx.preferredId = previousPreferred;
    ctx.envChanged();
    toastError(err);
  }
});

function showTab(name, { focus = false } = {}) {
  tabs.forEach((t) => {
    const on = t.dataset.tab === name;
    t.classList.toggle('is-active', on);
    t.setAttribute('aria-selected', String(on));
    t.tabIndex = on ? 0 : -1;
    if (on && focus) t.focus();
  });
  Object.entries(panels).forEach(([key, panel]) => {
    panel.hidden = key !== name;
  });
  if (name === 'env' && !envTabLoaded) {
    envTabLoaded = true;
    loadEnvTab();
  }
  if (name === 'members' && !membersTabLoaded) {
    membersTabLoaded = true;
    loadMembersTab();
  }
  // Changes and Activity are read again each time they are opened, so they show what others
  // (or this user, in another tab) just did.
  if (name === 'changes') loadFeed('changes', '../changes.js', 'renderChanges', 'Could not load the changes.');
  if (name === 'activity') loadFeed('activity', '../activity.js', 'renderActivity', 'Could not load the activity.');
}

async function loadFeed(name, path, fn, message) {
  const panel = panels[name];
  if (!panel.childElementCount) {
    panel.replaceChildren(el('div', { class: 'space-y-3', 'aria-busy': 'true' }, [1, 2, 3].map(() => el('span', { class: 'skeleton block h-16 w-full' }))));
  }
  try {
    const mod = await import(path);
    await mod[fn](panel, ctx);
  } catch (err) {
    toastError(err, message);
  }
}

function flatEndpoints(res) {
  return ((res && res.tags) || []).flatMap((t) => t.endpoints || []);
}

function tabFromHash() {
  return Object.keys(HASHES).find((k) => HASHES[k] === location.hash) || null;
}

async function loadMembersTab() {
  try {
    const mod = await import('../members.js');
    await mod.renderMembers(panels.members, ctx);
  } catch (err) {
    membersTabLoaded = false;
    toastError(err, 'Could not load the members.');
  }
}

async function loadEnvTab() {
  try {
    const mod = await import('../env-settings.js');
    mod.renderEnvSettings(panels.env, ctx);
  } catch {
    panels.env.replaceChildren(
      el('div', { class: 'card px-6 py-14 text-center' }, [
        el('span', { class: 'mx-auto grid h-12 w-12 place-items-center rounded-full bg-indigo-50 text-indigo-600' }, icon('dns')),
        el('p', { class: 'mt-3 text-headline-sm text-ink', text: 'Environment settings' }),
        el('p', { class: 'mt-1 text-body-md text-slate-500', text: 'Editing environments is not available yet.' }),
      ]),
    );
  }
}

tabs.forEach((tab, i) => {
  tab.addEventListener('click', () => {
    showTab(tab.dataset.tab);
    const hash = HASHES[tab.dataset.tab];
    history.replaceState(null, '', hash || location.pathname + location.search);
  });
  tab.addEventListener('keydown', (e) => {
    if (e.key !== 'ArrowRight' && e.key !== 'ArrowLeft') return;
    e.preventDefault();
    const next = tabs[(i + (e.key === 'ArrowRight' ? 1 : -1) + tabs.length) % tabs.length];
    next.click();
    next.focus();
  });
});

window.addEventListener('hashchange', () => {
  const name = tabFromHash();
  if (name) showTab(name);
  else if (location.hash.startsWith('#ep-')) showTab('api');
});

async function load() {
  try {
    const [project, endpoints, envs] = await Promise.all([
      api.get(`/projects/${projectId}`),
      api.get(`/projects/${projectId}/endpoints`),
      api.get(`/projects/${projectId}/environments${editable ? '?reveal=1' : ''}`),
    ]);
    ctx.project = project;
    ctx.envs = envs || [];
    ctx.endpoints = flatEndpoints(endpoints);
    ctx.preferredId = preferredEnvId(ctx.envs);
    renderHeader(project);
    renderEnvSelect();
    document.querySelector('[data-endpoint-total]').textContent = String(endpoints.total);
    renderApiList(panels.api, endpoints, ctx);
    const name = tabFromHash();
    if (name) showTab(name);
  } catch (err) {
    panels.api.replaceChildren(
      el('div', { class: 'card flex flex-col items-center px-6 py-14 text-center', role: 'alert' }, [
        el('span', { class: 'grid h-12 w-12 place-items-center rounded-full bg-rose-50 text-rose-600' }, icon('cloud_off')),
        el('p', { class: 'mt-3 text-headline-sm text-ink', text: 'Could not load this project' }),
        el('p', { class: 'mt-1 text-body-md text-slate-500', text: err.message }),
        el('button', { type: 'button', class: 'btn btn-secondary btn-sm mt-4', onclick: () => location.reload() }, [icon('refresh'), 'Try again']),
      ]),
    );
  }
}

load();

// Shared by every app page: search palette, sidebar, logout and the import button.

import { api } from './api.js';
import { el, icon, methodBadge, openModal, debounce, toastError, showFlash, flash } from './ui.js';

showFlash();

const isMac = /Mac|iPhone|iPad/i.test(navigator.userAgentData?.platform || navigator.platform || '');
document.querySelectorAll('[data-shortcut-label]').forEach((n) => {
  n.textContent = isMac ? '⌘K' : 'Ctrl K';
});

// Pages pass {projectId} to re-import, or {file}.
export async function openImport(opts = {}) {
  try {
    const mod = await import('./import-modal.js');
    mod.openImportModal(opts);
  } catch (err) {
    toastError(err, 'Could not open the import dialog.');
  }
}

document.addEventListener('click', (e) => {
  const target = e.target.closest('[data-action]');
  if (!target) return;
  switch (target.dataset.action) {
    case 'logout':
      logout(target);
      break;
    case 'open-search':
      openSearch();
      break;
    case 'import':
      openImport({ projectId: target.dataset.projectId ? Number(target.dataset.projectId) : undefined });
      break;
    case 'toggle-sidebar':
      toggleSidebar();
      break;
    case 'collapse-sidebar':
      collapseSidebar();
      break;
    default:
      return;
  }
  e.preventDefault();
});

async function logout(button) {
  button.disabled = true;
  try {
    await api.post('/auth/logout');
  } catch {
    // The cookie is cleared server-side when possible; go to the login page either way.
  }
  flash('info', 'You have been signed out.');
  location.assign('/login');
}

const sidebar = document.getElementById('sidebar');
const sidebarBackdrop = document.getElementById('sidebar-backdrop');
const sidebarToggle = document.querySelector('[data-action="toggle-sidebar"]');

// Below 768px this slides the drawer in; from 768px to 1023px it expands the icon rail over the
// page (CSS keys off .is-open). From 1024px the sidebar is always open and the button is hidden.
function toggleSidebar(open) {
  if (!sidebar) return;
  const show = open ?? !sidebar.classList.contains('is-open');
  sidebar.classList.toggle('is-open', show);
  sidebar.classList.toggle('-translate-x-full', !show);
  if (sidebarBackdrop) sidebarBackdrop.hidden = !show;
  if (sidebarToggle) {
    sidebarToggle.setAttribute('aria-expanded', String(show));
    sidebarToggle.setAttribute('aria-label', show ? 'Close navigation' : 'Open navigation');
  }
}
sidebarBackdrop?.addEventListener('click', () => toggleSidebar(false));

// Minimizing turns the sidebar into the same icon rail used on tablets. The choice is kept in a
// cookie so the server renders the next page already collapsed, without a flash.
function collapseSidebar(collapse) {
  const root = document.documentElement;
  const next = collapse ?? !root.classList.contains('sidebar-collapsed');
  root.classList.toggle('sidebar-collapsed', next);
  const secure = location.protocol === 'https:' ? '; Secure' : '';
  document.cookie = `sh_sidebar=${next ? 'collapsed' : 'open'}; Path=/; Max-Age=31536000; SameSite=Lax${secure}`;
  const btn = document.querySelector('[data-action="collapse-sidebar"]');
  if (btn) {
    const label = next ? 'Expand sidebar' : 'Collapse sidebar';
    btn.setAttribute('aria-expanded', String(!next));
    btn.setAttribute('aria-label', label);
    btn.title = `${label} (Ctrl+B)`;
    btn.querySelector('[data-collapse-icon]').textContent = next ? 'left_panel_open' : 'left_panel_close';
  }
  // Layouts that size themselves from the page width (the project columns) re-measure.
  window.dispatchEvent(new Event('resize'));
}
document.addEventListener('keydown', (e) => {
  if (!(e.ctrlKey || e.metaKey) || e.altKey || e.shiftKey || e.key.toLowerCase() !== 'b') return;
  if (!window.matchMedia('(min-width: 1024px)').matches) return;
  // Leave Ctrl+B alone while typing, where editors may use it.
  const t = e.target;
  if (t instanceof HTMLElement && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName))) return;
  e.preventDefault();
  collapseSidebar();
});
window.matchMedia('(min-width: 1024px)').addEventListener('change', (e) => {
  if (e.matches) toggleSidebar(false);
});

// Search palette (Ctrl+K / Cmd+K)

const palette = document.getElementById('cmdk');
const input = document.getElementById('cmdk-input');
const list = document.getElementById('cmdk-list');
const hint = document.getElementById('cmdk-hint');

let closePalette = null;
let results = [];
let active = -1;
let controller = null;

function openSearch() {
  if (!palette || closePalette) return;
  toggleSidebar(false);
  input.value = '';
  showHint('Type at least 2 characters to search.');
  closePalette = openModal(palette, {
    initialFocus: input,
    onClose: () => {
      closePalette = null;
      controller?.abort();
      runSearch.cancel();
    },
  });
}

function showHint(text) {
  results = [];
  active = -1;
  list.replaceChildren();
  list.hidden = true;
  hint.hidden = false;
  hint.textContent = text;
  input.removeAttribute('aria-activedescendant');
}

function hrefFor(hit) {
  const base = '/projects/' + encodeURIComponent(hit.project_id);
  return hit.kind === 'endpoint' ? `${base}#ep-${hit.endpoint_id}` : base;
}

function renderResults(hits) {
  if (!hits.length) {
    showHint('No projects or endpoints match.');
    return;
  }
  results = hits;
  list.replaceChildren();
  let lastKind = '';
  hits.forEach((hit, i) => {
    if (hit.kind !== lastKind) {
      lastKind = hit.kind;
      list.appendChild(el('li', { role: 'presentation', class: 'section-title px-2 pb-1 pt-2', text: hit.kind === 'project' ? 'Projects' : 'Endpoints' }));
    }
    const body =
      hit.kind === 'project'
        ? [icon('folder_open', 'text-slate-400'), el('span', { class: 'min-w-0 flex-1 truncate text-body-md font-medium text-ink', text: hit.project_name })]
        : [
            methodBadge(hit.method),
            el('span', { class: 'min-w-0 flex-1' }, [
              el('span', { class: 'block truncate font-mono text-code-md text-ink', text: hit.path }),
              hit.summary ? el('span', { class: 'block truncate text-body-sm text-slate-500', text: hit.summary }) : null,
            ]),
            el('span', { class: 'hidden max-w-[40%] shrink-0 truncate text-body-sm text-slate-400 sm:block', text: hit.project_name }),
          ];
    list.appendChild(
      el(
        'li',
        {
          id: `cmdk-opt-${i}`,
          role: 'option',
          'aria-selected': 'false',
          class: 'flex cursor-pointer items-center gap-3 rounded-md px-2 py-2 aria-selected:bg-slate-100',
          onmousemove: () => setActive(i, false),
          onclick: () => go(i),
        },
        body,
      ),
    );
  });
  list.hidden = false;
  hint.hidden = true;
  setActive(0);
}

function setActive(i, scroll = true) {
  if (!results.length) return;
  active = (i + results.length) % results.length;
  list.querySelectorAll('[role=option]').forEach((n) => n.setAttribute('aria-selected', String(n.id === `cmdk-opt-${active}`)));
  const node = document.getElementById(`cmdk-opt-${active}`);
  input.setAttribute('aria-activedescendant', node.id);
  if (scroll) node.scrollIntoView({ block: 'nearest' });
}

function go(i) {
  const hit = results[i];
  if (!hit) return;
  const href = hrefFor(hit);
  closePalette?.();
  location.assign(href);
}

const runSearch = debounce(async (q) => {
  controller?.abort();
  controller = new AbortController();
  try {
    const hits = await api.get('/search?q=' + encodeURIComponent(q), { signal: controller.signal });
    if (q === input.value.trim()) renderResults(hits || []);
  } catch (err) {
    if (err.name !== 'AbortError') showHint(err.message);
  }
}, 180);

input?.addEventListener('input', () => {
  const q = input.value.trim();
  if (q.length < 2) {
    controller?.abort();
    runSearch.cancel();
    showHint('Type at least 2 characters to search.');
    return;
  }
  runSearch(q);
});

input?.addEventListener('keydown', (e) => {
  if (e.key === 'ArrowDown') {
    e.preventDefault();
    setActive(active + 1);
  } else if (e.key === 'ArrowUp') {
    e.preventDefault();
    setActive(active - 1);
  } else if (e.key === 'Enter') {
    e.preventDefault();
    go(active);
  }
});

function isTyping(node) {
  return node && (node.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(node.tagName));
}

document.addEventListener('keydown', (e) => {
  if ((e.metaKey || e.ctrlKey) && !e.altKey && e.key.toLowerCase() === 'k') {
    e.preventDefault();
    if (closePalette) closePalette();
    else openSearch();
  } else if (e.key === '/' && !e.metaKey && !e.ctrlKey && !e.altKey && !isTyping(e.target) && !document.documentElement.classList.contains('overflow-hidden')) {
    e.preventDefault();
    openSearch();
  } else if (e.key === 'Escape' && sidebar && sidebar.classList.contains('is-open')) {
    toggleSidebar(false);
  }
});

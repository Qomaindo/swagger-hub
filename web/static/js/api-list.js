import { api } from './api.js';
import { el, icon, methodBadge, debounce, confirmDialog, toast, toastError } from './ui.js';
import { renderJson } from './json-view.js';
import { createTryIt } from './try-it.js';

// Loaded on first use. ep is null for a new endpoint.
async function openEditor(ctx, ep, tags) {
  try {
    const { openEndpointEditor } = await import('./endpoint-editor.js');
    openEndpointEditor(ctx, ep, {
      tags,
      onSaved: (saved) => ctx.reloadEndpoints({ openId: saved.id }),
    });
  } catch (err) {
    toastError(err, 'Could not open the endpoint editor.');
  }
}

async function deleteEndpoint(ctx, ep) {
  const ok = await confirmDialog({
    title: `Delete ${ep.method} ${ep.path}?`,
    message: 'The endpoint is removed from the docs, Try It Out and exports. A re-import that keeps edits brings it back if the file still has it.',
    confirmText: 'Delete endpoint',
    danger: true,
  });
  if (!ok) return;
  try {
    await api.del(`/projects/${ctx.projectId}/endpoints/${ep.id}`);
    if (location.hash === `#ep-${ep.id}`) history.replaceState(null, '', location.pathname + location.search);
    await ctx.reloadEndpoints();
    toast('success', `Deleted ${ep.method} ${ep.path}.`);
  } catch (err) {
    toastError(err);
  }
}

const METHOD_ORDER = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD', 'OPTIONS'];
const PARAM_SECTIONS = [
  ['path', 'Path parameters'],
  ['query', 'Query parameters'],
  ['header', 'Headers'],
  ['cookie', 'Cookies'],
];

// data is the GET /projects/:id/endpoints response.
export function renderApiList(panel, data, ctx) {
  // The filter state lives on ctx so a redraw after an edit keeps it.
  const state = ctx.apiListState || { q: '', method: '', tag: '' };
  ctx.apiListState = state;
  const tagNames = data.tags.map((t) => t.name).filter(Boolean);
  const rows = []; // {ep, node, header, body, built, tagName}
  const sections = []; // {name, node, countNode, rows: []}

  // Filter bar

  const searchInput = el('input', {
    type: 'search',
    class: 'input h-9 pl-9',
    placeholder: 'Filter endpoints by path or summary (e.g. /charges)…',
    'aria-label': 'Filter endpoints',
    autocomplete: 'off',
    spellcheck: 'false',
  });
  const methodChips = el('div', { class: 'flex flex-wrap items-center gap-1.5', role: 'group', 'aria-label': 'Filter by method' });
  const tagChips = el('div', { class: 'flex flex-wrap items-center gap-1.5', role: 'group', 'aria-label': 'Filter by tag' });

  const chip = (label, count, active, onClick, extra = '') =>
    el('button', { type: 'button', class: `chip ${extra} ${active ? 'is-active' : ''}`.trim(), 'aria-pressed': String(active), onclick: onClick }, [
      label,
      el('span', { class: 'font-mono text-[10px] opacity-70', text: `(${count})` }),
    ]);

  function renderChips() {
    const methods = METHOD_ORDER.filter((m) => data.method_counts[m]).concat(Object.keys(data.method_counts).filter((m) => !METHOD_ORDER.includes(m)));
    methodChips.replaceChildren(
      el('span', { class: 'section-title mr-1', text: 'Method' }),
      chip('All', data.total, !state.method, () => setFilter({ method: '' })),
      ...methods.map((m) =>
        chip(m, data.method_counts[m], state.method === m, () => setFilter({ method: state.method === m ? '' : m }), state.method === m ? '' : `font-mono font-bold ${methodText(m)}`),
      ),
    );
    tagChips.replaceChildren(
      el('span', { class: 'section-title mr-1', text: 'Tag' }),
      chip('All tags', data.total, !state.tag, () => setFilter({ tag: '' })),
      ...data.tags.map((t) => chip(t.name || 'default', t.endpoints.length, state.tag === t.name, () => setFilter({ tag: state.tag === t.name ? '' : t.name }))),
    );
    renderRail();
  }

  // Category rail. Below lg the tag chips stand in for it.

  const railItem = (label, count, active, onClick) =>
    el('button', {
      type: 'button',
      class: `flex w-full items-center justify-between gap-2 rounded-md px-2.5 py-1.5 text-left text-body-md transition-colors aurora-ring ${
        active ? 'bg-indigo-50 font-medium text-indigo-700' : 'text-slate-600 hover:bg-slate-50 hover:text-ink'
      }`,
      'aria-pressed': String(active),
      onclick: onClick,
    }, [
      el('span', { class: 'min-w-0 truncate', text: label }),
      el('span', { class: `shrink-0 rounded-full px-1.5 font-mono text-[11px] ${active ? 'bg-indigo-600 text-white' : 'bg-slate-100 text-slate-500'}`, text: String(count) }),
    ]);

  const railList = el('div', { class: 'space-y-0.5', role: 'group', 'aria-label': 'Filter by category' });
  const railFilter = data.tags.length > 8
    ? el('input', { type: 'search', class: 'input h-8 pl-8 text-body-sm', placeholder: 'Filter categories…', 'aria-label': 'Filter categories', autocomplete: 'off', spellcheck: 'false' })
    : null;
  railFilter?.addEventListener('input', () => renderRail());

  function renderRail() {
    const q = (railFilter?.value || '').trim().toLowerCase();
    const items = data.tags
      .filter((t) => !q || (t.name || 'default').toLowerCase().includes(q))
      .map((t) => railItem(t.name || 'default', t.endpoints.length, state.tag === t.name, () => setFilter({ tag: state.tag === t.name ? '' : t.name })));
    // Native replaceChildren prints a null child as "null", so drop the missing hint.
    railList.replaceChildren(...[
      railItem('All APIs', data.total, !state.tag, () => setFilter({ tag: '' })),
      ...items,
      q && !items.length ? el('p', { class: 'px-2.5 py-1.5 text-body-sm text-slate-400', text: 'No category matches.' }) : null,
    ].filter(Boolean));
  }

  // Sticky sits on the grid items themselves: a sticky child of a cell that is only as tall
  // as the child has no room to move.
  const railCard = el('div', { class: 'card flex max-h-[calc(100vh-90px)] flex-col overflow-hidden' }, [
    el('div', { class: 'space-y-2 border-b border-line-soft px-3 pb-2.5 pt-2' }, [
      el('div', { class: 'flex items-center justify-between gap-2' }, [
        el('h2', { class: 'section-title truncate', text: `Categories (${data.tags.length})` }),
        el('button', { type: 'button', class: 'btn btn-ghost btn-sm btn-icon -mr-1.5', title: 'Hide categories', 'aria-label': 'Hide categories', onclick: () => setRailHidden(true) }, icon('left_panel_close')),
      ]),
      railFilter ? el('div', { class: 'relative' }, [icon('search', 'pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2 text-[16px] text-slate-400'), railFilter]) : null,
    ]),
    el('div', { class: 'min-h-0 flex-1 overflow-y-auto p-2' }, railList),
  ]);
  // Shown instead of the card while the categories are hidden.
  const railMini = el('button', {
    type: 'button',
    class: 'card flex w-full flex-col items-center gap-3 py-3 text-slate-500 transition-colors hover:text-ink aurora-ring',
    title: 'Show categories',
    'aria-label': 'Show categories',
    hidden: true,
    onclick: () => setRailHidden(false),
  }, [icon('left_panel_open'), el('span', { class: 'section-title [writing-mode:vertical-rl]', text: 'Categories' })]);
  const railHandle = el('div', { class: 'col-resizer -right-4', role: 'separator', 'aria-orientation': 'vertical', 'aria-label': 'Resize categories', tabindex: '0', title: 'Drag to resize · double-click to reset' });
  const rail = el('nav', { class: 'sticky top-[74px] hidden lg:block', 'aria-label': 'API categories' }, [railCard, railMini, railHandle]);

  // Below lg, or while the categories column is hidden, the tag chips stand in for it.
  const tagChipsWrap = el('div', { class: 'lg:hidden' }, tagChips);
  const filterBar = el('div', { class: 'card space-y-3 p-3' }, [
    // Wraps on the column's own width: the buttons drop below the search when it gets narrow.
    el('div', { class: 'flex flex-wrap items-center gap-x-3 gap-y-2' }, [
      el('div', { class: 'relative min-w-[260px] flex-1' }, [icon('search', 'pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-slate-400'), searchInput]),
      el('div', { class: 'flex min-w-0 flex-wrap items-center gap-1' }, [
        el('button', { type: 'button', class: 'btn btn-ghost btn-sm', onclick: () => expandAll(true) }, [icon('unfold_more'), 'Expand all']),
        el('button', { type: 'button', class: 'btn btn-ghost btn-sm', onclick: () => expandAll(false) }, [icon('unfold_less'), 'Collapse all']),
        ctx.editable
          ? el('button', { type: 'button', class: 'btn btn-secondary btn-sm ml-1', onclick: () => openEditor(ctx, null, tagNames) }, [icon('add'), 'Add endpoint'])
          : null,
      ]),
    ]),
    el('div', { class: 'space-y-2 border-t border-line-soft pt-3' }, [methodChips, tagChipsWrap]),
  ]);

  // Sections and rows

  const list = el('div', { class: 'space-y-6' });
  const empty = el('div', { class: 'card flex flex-col items-center px-6 py-14 text-center', hidden: true }, [
    el('span', { class: 'grid h-12 w-12 place-items-center rounded-full bg-slate-100 text-slate-400' }, icon('search_off')),
    el('p', { class: 'mt-3 text-headline-sm text-ink', text: 'No endpoints match' }),
    el('p', { class: 'mt-1 text-body-md text-slate-500', text: 'Try another keyword, method or tag.' }),
    el('button', { type: 'button', class: 'btn btn-secondary btn-sm mt-4', onclick: () => clearFilters() }, 'Clear filters'),
  ]);

  // Try It Out: a sticky side column on wide screens, inside each card otherwise

  const wide = window.matchMedia(WIDE_QUERY);
  const openOrder = []; // open rows, most recently opened or focused last. The last one is the active one.
  const activeRow = () => openOrder[openOrder.length - 1] || null;
  const sideEmpty = el('div', { class: 'rounded-xl border border-dashed border-line bg-canvas px-5 py-10 text-center' }, [
    el('span', { class: 'mx-auto grid h-11 w-11 place-items-center rounded-full bg-white text-indigo-600 ring-1 ring-line' }, icon('play_arrow')),
    el('p', { class: 'mt-3 text-headline-sm text-ink', text: 'Try it out' }),
    el('p', { class: 'mt-1 text-body-sm text-slate-500', text: 'Open an endpoint to send a real request with the active environment.' }),
  ]);
  const side = el('div', { class: 'max-h-[calc(100vh-90px)] overflow-y-auto rounded-xl' }, sideEmpty);
  const tryHandle = el('div', { class: 'col-resizer -left-4', role: 'separator', 'aria-orientation': 'vertical', 'aria-label': 'Resize Try it out', tabindex: '0', title: 'Drag to resize · double-click to reset' });
  const sideColumn = el('div', { class: 'sticky top-[74px] hidden min-[1360px]:block' }, [side, tryHandle]);

  function placeTryIt() {
    const active = activeRow();
    for (const row of rows) {
      if (!row.built) continue;
      row.node.classList.toggle('ring-2', wide.matches && row === active);
      row.node.classList.toggle('ring-indigo-200', wide.matches && row === active);
      if (wide.matches) {
        row.tryItSlot.hidden = true;
      } else {
        if (row.tryIt.parentNode !== row.tryItSlot) row.tryItSlot.appendChild(row.tryIt);
        row.tryItSlot.hidden = false;
      }
    }
    if (wide.matches) side.replaceChildren(active ? active.tryIt : sideEmpty);
  }

  const hooks = {
    opened(row) {
      const i = openOrder.indexOf(row);
      if (i >= 0) openOrder.splice(i, 1);
      openOrder.push(row);
      if (!hooks.quiet) placeTryIt();
    },
    closed(row) {
      const i = openOrder.indexOf(row);
      if (i >= 0) openOrder.splice(i, 1);
      if (!hooks.quiet) placeTryIt();
    },
    focused(row) {
      if (row.open && activeRow() !== row) hooks.opened(row);
    },
  };

  // A redraw replaces the previous list's listener instead of piling up another one.
  if (ctx.apiListMediaListener) ctx.apiListMediaQuery.removeEventListener('change', ctx.apiListMediaListener);
  ctx.apiListMediaQuery = wide;
  ctx.apiListMediaListener = () => placeTryIt();
  wide.addEventListener('change', ctx.apiListMediaListener);

  for (const tag of data.tags) {
    const countNode = el('span', { class: 'badge badge-neutral' });
    const section = { name: tag.name, countNode, rows: [] };
    const rowList = el('div', { class: 'space-y-2' });
    section.node = el('section', { class: 'space-y-3', 'aria-label': tag.name || 'default' }, [
      el('div', { class: 'flex items-center gap-2' }, [
        icon('folder', 'text-indigo-500'),
        el('h2', { class: 'text-headline-sm text-ink', text: tag.name || 'default' }),
        countNode,
      ]),
      rowList,
    ]);
    for (const ep of tag.endpoints) {
      const row = endpointRow(ep, ctx, tagNames, hooks);
      row.tagName = tag.name;
      rows.push(row);
      section.rows.push(row);
      rowList.appendChild(row.node);
    }
    sections.push(section);
    list.appendChild(section.node);
  }

  if (!data.total) {
    panel.replaceChildren(
      el('div', { class: 'card flex flex-col items-center px-6 py-14 text-center' }, [
        el('span', { class: 'grid h-12 w-12 place-items-center rounded-full bg-slate-100 text-slate-400' }, icon('route')),
        el('p', { class: 'mt-3 text-headline-sm text-ink', text: 'No endpoints in this project' }),
        el('p', { class: 'mt-1 text-body-md text-slate-500', text: ctx.editable ? 'Re-import the document, or add an endpoint by hand.' : 'Re-import the document to add endpoints.' }),
        ctx.editable ? el('button', { type: 'button', class: 'btn btn-primary btn-sm mt-4', onclick: () => openEditor(ctx, null, tagNames) }, [icon('add'), 'Add endpoint']) : null,
      ]),
    );
    return;
  }

  // Filtering

  function matches(row) {
    const ep = row.ep;
    if (state.method && ep.method !== state.method) return false;
    if (state.tag && row.tagName !== state.tag) return false;
    if (state.q) {
      const q = state.q.toLowerCase();
      return ep.path.toLowerCase().includes(q) || (ep.summary || '').toLowerCase().includes(q) || ep.method.toLowerCase() === q;
    }
    return true;
  }

  function applyFilters() {
    let shown = 0;
    for (const section of sections) {
      let n = 0;
      for (const row of section.rows) {
        const ok = matches(row);
        row.node.hidden = !ok;
        if (ok) n += 1;
      }
      section.node.hidden = n === 0;
      section.countNode.textContent = `${n} endpoint${n === 1 ? '' : 's'}`;
      shown += n;
    }
    empty.hidden = shown > 0;
    renderChips();
  }

  function setFilter(patch) {
    Object.assign(state, patch);
    applyFilters();
  }

  function clearFilters() {
    state.q = '';
    state.method = '';
    state.tag = '';
    searchInput.value = '';
    applyFilters();
  }

  const searchSoon = debounce(() => setFilter({ q: searchInput.value.trim() }), 120);
  searchInput.addEventListener('input', searchSoon);
  searchInput.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && searchInput.value) {
      e.stopPropagation();
      searchInput.value = '';
      setFilter({ q: '' });
    }
  });

  function expandAll(open) {
    const keep = activeRow();
    hooks.quiet = true;
    rows.forEach((row) => {
      if (!row.node.hidden) row.setOpen(open, { updateHash: false });
    });
    hooks.quiet = false;
    placeTryIt();
    // Expanding everything keeps Try It on the endpoint you were on, else the first one shown.
    if (open) {
      const target = keep && keep.open ? keep : rows.find((r) => r.open);
      if (target) hooks.opened(target);
    }
    if (!open && location.hash.startsWith('#ep-')) history.replaceState(null, '', location.pathname + location.search);
  }

  // Deep links

  function openFromHash({ scroll = true } = {}) {
    const m = /^#ep-(\d+)$/.exec(location.hash);
    if (!m) return;
    const row = rows.find((r) => String(r.ep.id) === m[1]);
    if (!row) return;
    if (!matches(row)) clearFilters();
    row.setOpen(true, { updateHash: false });
    if (scroll) requestAnimationFrame(() => row.node.scrollIntoView({ behavior: 'smooth', block: 'start' }));
    row.header.focus({ preventScroll: true });
  }
  // A redraw replaces the previous list's listener instead of piling up another one.
  if (ctx.apiListHashListener) window.removeEventListener('hashchange', ctx.apiListHashListener);
  ctx.apiListHashListener = () => openFromHash();
  window.addEventListener('hashchange', ctx.apiListHashListener);

  // Column sizes. The edges can be dragged and the categories hidden, remembered per browser.

  const grid = el('div', { class: 'grid items-start gap-5 lg:grid-cols-[var(--rail-w)_minmax(0,1fr)] min-[1360px]:grid-cols-[var(--rail-w)_minmax(0,1fr)_var(--try-w)]' }, [
    rail,
    el('div', { class: 'min-w-0 space-y-5' }, [filterBar, list, empty]),
    sideColumn,
  ]);
  const layout = loadLayout();
  let applied = { rail: 0, tryIt: 0 };

  function applyLayout() {
    const width = grid.clientWidth;
    if (!width) return;
    const threeCols = wide.matches;
    const railMax = Math.max(RAIL_MIN, Math.min(RAIL_MAX, width - GAP - CENTER_MIN - (threeCols ? TRY_MIN + GAP : 0)));
    const railW = layout.railHidden ? RAIL_HIDDEN : clamp(layout.rail ?? railDefault(), RAIL_MIN, railMax);
    const tryMax = Math.max(TRY_MIN, Math.min(TRY_MAX, width - railW - 2 * GAP - CENTER_MIN));
    const tryW = clamp(layout.tryIt ?? tryDefault(), TRY_MIN, tryMax);
    applied = { rail: railW, tryIt: tryW };
    grid.style.setProperty('--rail-w', `${railW}px`);
    grid.style.setProperty('--try-w', `${tryW}px`);
    setSeparator(railHandle, railW, RAIL_MIN, railMax);
    setSeparator(tryHandle, tryW, TRY_MIN, tryMax);
    railCard.hidden = !!layout.railHidden;
    railMini.hidden = !layout.railHidden;
    railHandle.hidden = !!layout.railHidden;
    tagChipsWrap.classList.toggle('lg:hidden', !layout.railHidden);
  }

  function setRailHidden(hidden) {
    layout.railHidden = hidden;
    saveLayout(layout);
    applyLayout();
    (hidden ? railMini : railCard.querySelector('button'))?.focus();
  }

  // which is 'rail' (left column) or 'tryIt' (right column).
  function resizable(handle, which) {
    const commit = () => {
      layout[which] = applied[which];
      saveLayout(layout);
    };
    handle.addEventListener('pointerdown', (e) => {
      if (e.button !== 0) return;
      e.preventDefault();
      handle.setPointerCapture(e.pointerId);
      document.documentElement.classList.add('is-col-resizing');
      const move = (ev) => {
        const r = grid.getBoundingClientRect();
        layout[which] = Math.round(which === 'rail' ? ev.clientX - r.left - GAP / 2 : r.right - ev.clientX - GAP / 2);
        applyLayout();
      };
      const up = () => {
        handle.removeEventListener('pointermove', move);
        handle.removeEventListener('pointerup', up);
        handle.removeEventListener('pointercancel', up);
        document.documentElement.classList.remove('is-col-resizing');
        commit();
      };
      handle.addEventListener('pointermove', move);
      handle.addEventListener('pointerup', up);
      handle.addEventListener('pointercancel', up);
    });
    handle.addEventListener('keydown', (e) => {
      // Arrows move the edge itself; Enter puts the default width back.
      const grow = which === 'rail' ? { ArrowRight: 1, ArrowLeft: -1 } : { ArrowLeft: 1, ArrowRight: -1 };
      if (e.key in grow) {
        e.preventDefault();
        layout[which] = applied[which] + grow[e.key] * 16;
      } else if (e.key === 'Enter') {
        e.preventDefault();
        delete layout[which];
      } else {
        return;
      }
      applyLayout();
      commit();
    });
    handle.addEventListener('dblclick', () => {
      delete layout[which];
      saveLayout(layout);
      applyLayout();
    });
  }
  resizable(railHandle, 'rail');
  resizable(tryHandle, 'tryIt');

  // Re-fit when the page width changes (window, sidebar collapsed). A redraw drops the old observer.
  ctx.apiListResizeObserver?.disconnect();
  ctx.apiListResizeObserver = new ResizeObserver(() => applyLayout());
  ctx.apiListResizeObserver.observe(grid);

  searchInput.value = state.q;
  panel.replaceChildren(grid);
  applyLayout();
  applyFilters();
  openFromHash();
}

// Viewport width from which Try It Out moves out of the cards into its own column.
const WIDE_QUERY = '(min-width: 1360px)';

// Column sizes in px. The middle column never gets narrower than CENTER_MIN.
const GAP = 20;
const RAIL_MIN = 160;
const RAIL_MAX = 420;
const RAIL_HIDDEN = 44;
const TRY_MIN = 300;
const TRY_MAX = 1000;
const CENTER_MIN = 360;
const LAYOUT_KEY = 'sh:api-layout';

const railDefault = () => (window.innerWidth >= 1600 ? 224 : 208);
const tryDefault = () => (window.innerWidth >= 1600 ? 440 : 360);
const clamp = (n, min, max) => Math.min(max, Math.max(min, n));

function loadLayout() {
  try {
    const v = JSON.parse(localStorage.getItem(LAYOUT_KEY) || '{}');
    const out = {};
    if (Number.isFinite(v.rail)) out.rail = v.rail;
    if (Number.isFinite(v.tryIt)) out.tryIt = v.tryIt;
    if (v.railHidden === true) out.railHidden = true;
    return out;
  } catch {
    return {};
  }
}

function saveLayout(layout) {
  try {
    localStorage.setItem(LAYOUT_KEY, JSON.stringify(layout));
  } catch {
    // Storage may be full or blocked; the layout then lasts for this page only.
  }
}

function setSeparator(handle, now, min, max) {
  handle.setAttribute('aria-valuenow', String(now));
  handle.setAttribute('aria-valuemin', String(min));
  handle.setAttribute('aria-valuemax', String(max));
}

function methodText(m) {
  return { GET: 'text-emerald-600', POST: 'text-indigo-600', PUT: 'text-violet-600', PATCH: 'text-violet-600', DELETE: 'text-rose-600' }[m] || 'text-slate-600';
}

// One endpoint

function endpointRow(ep, ctx, tagNames, hooks) {
  const id = `ep-${ep.id}`;
  const bodyId = `${id}-body`;
  const chevron = icon('expand_more', 'text-slate-400 transition-transform');
  const header = el(
    'button',
    {
      type: 'button',
      class: 'flex w-full items-center gap-3 px-4 py-3 text-left aurora-ring rounded-lg',
      'aria-expanded': 'false',
      'aria-controls': bodyId,
    },
    [
      methodBadge(ep.method),
      el('span', { class: 'min-w-0 shrink truncate font-mono text-code-lg font-medium text-ink', text: ep.path }),
      el('span', { class: 'hidden min-w-0 flex-1 truncate text-body-md text-slate-500 md:block', text: ep.summary || '' }),
      el('span', { class: 'ml-auto flex shrink-0 items-center gap-2' }, [
        ep.edited
          ? el('span', { class: 'badge badge-info hidden sm:inline-flex', title: 'Changed or added in Swagger Hub' }, [icon('edit', 'text-[13px]'), 'Edited'])
          : null,
        ep.auth
          ? el('span', { class: 'badge badge-neutral hidden sm:inline-flex', title: 'Requires authentication' }, [icon('lock', 'text-[14px]'), ep.auth.name || ep.auth.type])
          : null,
        chevron,
      ]),
    ],
  );
  const body = el('div', { id: bodyId, class: 'border-t border-line-soft', hidden: true });
  const node = el('div', { id, class: `card scroll-mt-20 overflow-hidden transition-shadow border-l-4 ${borderFor(ep.method)}` }, [header, body]);

  const row = { ep, node, header, body, built: false, open: false };
  row.setOpen = (open, { updateHash = true } = {}) => {
    if (open && !row.built) {
      row.tryIt = createTryIt(ep, ctx);
      row.tryItSlot = el('div', { class: 'min-w-0' });
      body.appendChild(endpointDetails(ep, ctx, tagNames, row.tryItSlot));
      row.built = true;
    }
    const changed = row.open !== open;
    row.open = open;
    body.hidden = !open;
    header.setAttribute('aria-expanded', String(open));
    chevron.classList.toggle('rotate-180', open);
    node.classList.toggle('shadow-hover', open);
    if (updateHash) {
      if (open) history.replaceState(null, '', `#${id}`);
      else if (location.hash === `#${id}`) history.replaceState(null, '', location.pathname + location.search);
    }
    if (open) hooks.opened(row);
    else if (changed) hooks.closed(row);
  };
  header.addEventListener('click', () => row.setOpen(!row.open));
  // Working inside an open endpoint brings its Try It Out into the side column.
  body.addEventListener('focusin', () => hooks.focused(row));
  body.addEventListener('pointerdown', () => hooks.focused(row));
  return row;
}

function borderFor(method) {
  return { GET: 'border-l-emerald-400', POST: 'border-l-indigo-400', PUT: 'border-l-violet-400', PATCH: 'border-l-violet-400', DELETE: 'border-l-rose-400' }[method] || 'border-l-slate-300';
}

function endpointDetails(ep, ctx, tagNames, tryItSlot) {
  const left = el('div', { class: 'min-w-0 space-y-6' });

  if (ctx.editable) {
    left.appendChild(
      el('div', { class: 'flex flex-wrap items-center justify-end gap-2' }, [
        ep.edited ? el('span', { class: 'mr-auto text-body-sm text-slate-500', text: 'Changed in Swagger Hub. A re-import asks whether to keep this.' }) : null,
        el('button', { type: 'button', class: 'btn btn-secondary btn-sm', onclick: () => openEditor(ctx, ep, tagNames) }, [icon('edit'), 'Edit']),
        el('button', { type: 'button', class: 'btn btn-ghost btn-sm text-rose-600 hover:!bg-rose-50 hover:!text-rose-700', onclick: () => deleteEndpoint(ctx, ep) }, [icon('delete'), 'Delete']),
      ]),
    );
  }

  if (ep.description) left.appendChild(el('p', { class: 'whitespace-pre-line text-body-md text-slate-600', text: ep.description }));
  if (ep.auth) {
    left.appendChild(
      el('p', { class: 'flex items-center gap-2 rounded-lg border border-line bg-canvas px-3 py-2 text-body-sm text-slate-600' }, [
        icon('lock', 'text-[16px] text-slate-400'),
        authText(ep.auth),
      ]),
    );
  }

  const params = [...(ep.params || []), ...(ep.headers || []).map((h) => ({ ...h, in: 'header' }))];
  for (const [where, title] of PARAM_SECTIONS) {
    const list = params.filter((p) => p.in === where);
    if (list.length) left.appendChild(paramTable(title, list));
  }
  if (!params.length) left.appendChild(el('p', { class: 'text-body-sm text-slate-500', text: 'No parameters.' }));

  if (ep.body) left.appendChild(bodySection(ep.body));
  left.appendChild(responsesSection(ep.responses || []));

  return el('div', { class: 'grid gap-6 p-4 sm:p-5' }, [left, tryItSlot]);
}

function authText(auth) {
  if (auth.type === 'bearer') return `Requires a bearer token${auth.name ? ` (${auth.name})` : ''}.`;
  if (auth.type === 'apikey') return `Requires an API key in the ${auth.in || 'header'} “${auth.name}”.`;
  if (auth.type === 'basic') return 'Requires HTTP basic authentication.';
  return `Requires ${auth.type} authentication.`;
}

function sectionTitle(text, extra) {
  return el('div', { class: 'mb-2 flex items-center justify-between gap-3' }, [el('h3', { class: 'section-title', text }), extra || null]);
}

function paramTable(title, list) {
  return el('div', {}, [
    sectionTitle(title),
    el('div', { class: 'table-wrap' }, [
      el('table', { class: 'table-base' }, [
        el('thead', {}, el('tr', {}, [el('th', { text: 'Name' }), el('th', { text: 'Type' }), el('th', { text: 'Default' }), el('th', { text: 'Description' })])),
        el(
          'tbody',
          {},
          list.map((p) =>
            el('tr', {}, [
              el('td', { class: 'whitespace-nowrap font-mono text-code-md font-medium text-ink' }, [
                p.name,
                p.required ? el('span', { class: 'ml-0.5 text-rose-500', title: 'Required', text: '*' }) : null,
              ]),
              el('td', { class: 'whitespace-nowrap font-mono text-code-sm text-slate-500', text: p.type || 'string' }),
              el('td', { class: 'max-w-[220px] truncate font-mono text-code-sm text-slate-600', title: p.default || '', text: p.default || '—' }),
              el('td', { class: 'text-body-sm text-slate-600', text: p.description || '' }),
            ]),
          ),
        ),
      ]),
    ]),
  ]);
}

function bodySection(body) {
  const hasSchema = body.schema && Object.keys(body.schema).length > 0;
  const hasExample = body.example !== undefined && body.example !== null;
  const view = el('div');
  const show = (which) => {
    view.replaceChildren(
      which === 'schema' ? renderJson(body.schema, { title: 'JSON Schema' }) : hasExample ? renderJson(body.example, { title: body.content_type || 'Example' }) : el('p', { class: 'text-body-sm text-slate-500', text: 'No example body.' }),
    );
    toggle?.querySelectorAll('button').forEach((b) => b.setAttribute('aria-pressed', String(b.dataset.view === which)));
  };
  const toggle = hasSchema
    ? el('div', { class: 'flex rounded border border-line p-0.5', role: 'group', 'aria-label': 'Body view' }, [
        el('button', { type: 'button', class: 'rounded px-2 py-0.5 text-label-sm text-slate-500 aria-pressed:bg-slate-100 aria-pressed:text-ink', dataset: { view: 'example' }, onclick: () => show('example') }, 'Example'),
        el('button', { type: 'button', class: 'rounded px-2 py-0.5 text-label-sm text-slate-500 aria-pressed:bg-slate-100 aria-pressed:text-ink', dataset: { view: 'schema' }, onclick: () => show('schema') }, 'Schema'),
      ])
    : null;
  const node = el('div', {}, [
    sectionTitle(
      'Request body',
      el('div', { class: 'flex items-center gap-2' }, [body.content_type ? el('span', { class: 'badge badge-neutral font-mono', text: body.content_type }) : null, toggle]),
    ),
    view,
  ]);
  show('example');
  return node;
}

function statusClass(status) {
  const s = String(status);
  if (s.startsWith('2')) return 'text-emerald-700';
  if (s.startsWith('3')) return 'text-sky-700';
  if (s.startsWith('4') || s.startsWith('5')) return 'text-rose-700';
  return 'text-slate-600';
}

function responsesSection(responses) {
  if (!responses.length) return el('div', {}, [sectionTitle('Responses'), el('p', { class: 'text-body-sm text-slate-500', text: 'No documented responses.' })]);
  const tabs = el('div', { class: 'flex flex-wrap gap-1.5', role: 'tablist', 'aria-label': 'Response status' });
  const view = el('div', { class: 'mt-2 space-y-2' });
  const buttons = responses.map((r, i) =>
    el(
      'button',
      {
        type: 'button',
        role: 'tab',
        class: 'chip aria-selected:border-indigo-400 aria-selected:bg-indigo-50 aria-selected:ring-1 aria-selected:ring-indigo-200',
        'aria-selected': 'false',
        onclick: () => select(i),
      },
      [el('span', { class: `dot ${dotFor(r.status)}`, 'aria-hidden': 'true' }), el('span', { class: `font-mono font-semibold ${statusClass(r.status)}`, text: r.status })],
    ),
  );
  tabs.replaceChildren(...buttons);
  function select(i) {
    const r = responses[i];
    buttons.forEach((b, j) => b.setAttribute('aria-selected', String(i === j)));
    // Native replaceChildren prints a null child as "null", so drop the missing description.
    view.replaceChildren(...[
      r.description ? el('p', { class: 'text-body-md text-slate-600', text: r.description }) : null,
      r.example !== undefined && r.example !== null
        ? renderJson(r.example, { title: r.content_type || 'Example' })
        : el('p', { class: 'text-body-sm text-slate-500', text: 'No example body.' }),
    ].filter(Boolean));
  }
  select(0);
  return el('div', {}, [sectionTitle('Responses'), tabs, view]);
}

function dotFor(status) {
  const s = String(status);
  if (s.startsWith('2')) return 'bg-emerald-500';
  if (s.startsWith('3')) return 'bg-sky-500';
  if (s.startsWith('4') || s.startsWith('5')) return 'bg-rose-500';
  return 'bg-slate-400';
}


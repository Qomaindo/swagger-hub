// Fetch wrapper for /api/v1. Every call sends X-Requested-With, which the server requires on
// state-changing requests. A 401 sends the browser to the login page, other failures throw ApiError.

const BASE = '/api/v1';

export class ApiError extends Error {
  constructor(status, body) {
    super((body && body.message) || 'Something went wrong. Please try again.');
    this.name = 'ApiError';
    this.status = status;
    this.code = (body && body.code) || 'error';
    this.fields = (body && body.fields) || {};
    this.requestId = body && body.request_id;
  }
}

function loginRedirect() {
  const next = location.pathname + location.search + location.hash;
  location.assign('/login?next=' + encodeURIComponent(next));
  // Never settles: the page is navigating away, so callers must not show an error.
  return new Promise(() => {});
}

async function request(method, path, body, { signal } = {}) {
  const init = {
    method,
    credentials: 'same-origin',
    headers: { 'X-Requested-With': 'fetch', Accept: 'application/json' },
    signal,
  };
  if (body instanceof FormData) {
    init.body = body; // the browser sets the multipart boundary
  } else if (body !== undefined) {
    init.headers['Content-Type'] = 'application/json';
    init.body = JSON.stringify(body);
  }

  let res;
  try {
    res = await fetch(BASE + path, init);
  } catch (err) {
    if (err.name === 'AbortError') throw err;
    throw new ApiError(0, { code: 'network', message: 'Could not reach Swagger Hub. Check your connection.' });
  }

  if (res.status === 401 && path !== '/auth/login') return loginRedirect();
  if (res.status === 204) return null;

  const isJSON = (res.headers.get('Content-Type') || '').includes('application/json');
  const data = isJSON ? await res.json().catch(() => null) : null;
  if (!res.ok) throw new ApiError(res.status, data && data.error);
  return data;
}

export const api = {
  get: (path, opts) => request('GET', path, undefined, opts),
  post: (path, body, opts) => request('POST', path, body, opts),
  put: (path, body, opts) => request('PUT', path, body, opts),
  patch: (path, body, opts) => request('PATCH', path, body, opts),
  del: (path, opts) => request('DELETE', path, undefined, opts),
  upload: (path, formData, opts) => request('POST', path, formData, opts),
};

// JSON the server embedded in the page: the current user and page data.
let bootCache;
export function boot() {
  if (bootCache === undefined) {
    const node = document.getElementById('boot');
    try {
      bootCache = node ? JSON.parse(node.textContent || '{}') || {} : {};
    } catch {
      bootCache = {};
    }
  }
  return bootCache;
}

export function currentUser() {
  return boot().user || null;
}

export function canEdit(user = currentUser()) {
  return !!user && (user.role === 'admin' || user.role === 'developer');
}

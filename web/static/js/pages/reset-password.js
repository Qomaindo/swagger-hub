// The reset link carries its token in the URL fragment (#token=...), which browsers never send to
// a server. The page reads it, removes it from the address bar and posts it with the new password.

import { api } from '../api.js';
import { setFieldErrors, clearFieldErrors, setBusy, toast, flash } from '../ui.js';

const form = document.getElementById('reset-form');
const invalid = document.getElementById('reset-invalid');
const password = document.getElementById('password');
const confirm = document.getElementById('confirm');
const toggle = form.querySelector('[data-action="toggle-password"]');
const submitBtn = form.querySelector('button[type="submit"]');

const token = new URLSearchParams(location.hash.slice(1)).get('token') || '';
// Keep the token out of the history and anything that reads the address bar later.
if (location.hash) history.replaceState(null, '', location.pathname);

if (/^[A-Za-z0-9_-]{20,100}$/.test(token)) {
  form.hidden = false;
  password.focus();
} else {
  invalid.hidden = false;
}

toggle.addEventListener('click', () => {
  const show = password.type === 'password';
  password.type = show ? 'text' : 'password';
  confirm.type = password.type;
  toggle.setAttribute('aria-pressed', String(show));
  toggle.setAttribute('aria-label', show ? 'Hide password' : 'Show password');
  toggle.querySelector('.material-symbols-outlined').textContent = show ? 'visibility_off' : 'visibility';
});

form.addEventListener('submit', async (e) => {
  e.preventDefault();
  if (submitBtn.disabled) return;
  clearFieldErrors(form);
  const fields = {};
  if (password.value.length < 8) fields.password = 'Use at least 8 characters.';
  else if (confirm.value !== password.value) fields.confirm = 'The two passwords are not the same.';
  if (setFieldErrors(form, fields)) return;

  const restore = setBusy(submitBtn, 'Saving…');
  try {
    await api.post('/auth/reset', { token, password: password.value });
    flash('success', 'Your password is changed. Sign in with the new one.');
    location.replace('/login');
  } catch (err) {
    restore();
    if (err.fields && Object.keys(err.fields).length) setFieldErrors(form, err.fields);
    else toast('error', err.message);
  }
});

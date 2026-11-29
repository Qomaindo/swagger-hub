import { api, boot } from '../api.js';
import { setFieldErrors, clearFieldErrors, setBusy, toast, showFlash } from '../ui.js';

showFlash();

const form = document.getElementById('login-form');
const email = document.getElementById('email');
const password = document.getElementById('password');
const toggle = form.querySelector('[data-action="toggle-password"]');
const submitBtn = form.querySelector('button[type="submit"]');

// Same-origin paths only. The server checks too.
function safeNext(next) {
  if (typeof next !== 'string' || !next.startsWith('/') || next.startsWith('//') || next.startsWith('/\\')) return '/dashboard';
  return next;
}

toggle.addEventListener('click', () => {
  const show = password.type === 'password';
  password.type = show ? 'text' : 'password';
  toggle.setAttribute('aria-pressed', String(show));
  toggle.setAttribute('aria-label', show ? 'Hide password' : 'Show password');
  toggle.querySelector('.material-symbols-outlined').textContent = show ? 'visibility_off' : 'visibility';
  password.focus();
});

// Clear a field's error as soon as the user edits it.
for (const input of [email, password]) {
  input.addEventListener('input', () => {
    const slot = form.querySelector(`[data-error-for="${input.name}"]`);
    if (slot && !slot.hidden) {
      slot.hidden = true;
      input.classList.remove('is-invalid');
      input.removeAttribute('aria-invalid');
    }
  });
}

form.addEventListener('submit', async (e) => {
  e.preventDefault();
  if (submitBtn.disabled) return;
  clearFieldErrors(form);

  const fields = {};
  const emailValue = email.value.trim();
  if (!emailValue) fields.email = 'Enter your email address.';
  else if (!/^[^\s@]+@[^\s@]+$/.test(emailValue)) fields.email = 'Enter a valid email address.';
  if (!password.value) fields.password = 'Enter your password.';
  if (setFieldErrors(form, fields)) return;

  const restore = setBusy(submitBtn, 'Signing in…');
  try {
    await api.post('/auth/login', { email: emailValue, password: password.value });
    location.replace(safeNext(boot().next));
  } catch (err) {
    restore();
    if (err.fields && Object.keys(err.fields).length) {
      setFieldErrors(form, err.fields);
      return;
    }
    toast('error', err.message);
    if (err.status === 401) {
      password.value = '';
      password.focus();
    }
  }
});

// The answer is the same whether or not the address has an account, so the page never tells
// who is registered.

import { api } from '../api.js';
import { setFieldErrors, clearFieldErrors, setBusy, toast } from '../ui.js';

const form = document.getElementById('forgot-form');
if (form) {
  const email = document.getElementById('email');
  const submitBtn = form.querySelector('button[type="submit"]');
  const sent = document.getElementById('forgot-sent');

  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    if (submitBtn.disabled) return;
    clearFieldErrors(form);
    const value = email.value.trim();
    if (!/^[^\s@]+@[^\s@]+$/.test(value)) {
      setFieldErrors(form, { email: value ? 'Enter a valid email address.' : 'Enter your email address.' });
      return;
    }
    const restore = setBusy(submitBtn, 'Sending…');
    try {
      const res = await api.post('/auth/forgot', { email: value });
      form.hidden = true;
      sent.querySelector('[data-sent-message]').textContent = res.message;
      sent.hidden = false;
    } catch (err) {
      restore();
      if (err.fields && Object.keys(err.fields).length) setFieldErrors(form, err.fields);
      else toast('error', err.message);
    }
  });
}

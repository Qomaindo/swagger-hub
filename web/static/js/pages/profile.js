// Setting Profile: three forms that save on their own. A save also updates the sidebar card and
// the shared current-user object, so JSON views rendered afterwards use the new indent without a
// reload.

import { api, currentUser } from '../api.js';
import { el, initials, toast, toastError, setBusy, setFieldErrors, clearFieldErrors, debounce } from '../ui.js';

const me = currentUser() || {};
me.preferences = me.preferences || {};

// The save button and "Unsaved changes" note are enabled only while values differ.
function trackDirty(form, snapshot) {
  const button = form.querySelector('button[type=submit]');
  const note = form.querySelector('[data-dirty-note]');
  let initial = snapshot();
  const update = () => {
    const dirty = JSON.stringify(snapshot()) !== JSON.stringify(initial);
    if (button.getAttribute('aria-busy') !== 'true') button.disabled = !dirty;
    if (note) note.hidden = !dirty;
    return dirty;
  };
  form.addEventListener('input', update);
  form.addEventListener('change', update);
  return {
    isDirty: () => JSON.stringify(snapshot()) !== JSON.stringify(initial),
    reset() {
      initial = snapshot();
      update();
    },
  };
}

// Profile

const profileForm = document.getElementById('profile-form');
const nameInput = document.getElementById('profile-name');
const emailInput = document.getElementById('profile-email');
const avatarInput = document.getElementById('profile-avatar');
const preview = document.getElementById('avatar-preview');

function avatarNode(url, name, size, textClass) {
  const fallback = () => el('span', {
    class: `grid ${size} shrink-0 place-items-center rounded-full bg-aurora-line ${textClass} font-semibold text-white`,
    'aria-hidden': 'true',
    text: initials(name),
  });
  if (!url) return fallback();
  const img = el('img', { src: url, alt: '', class: `${size} shrink-0 rounded-full object-cover ring-1 ring-line` });
  img.addEventListener('error', () => img.replaceWith(fallback()), { once: true });
  return img;
}

function isImageURL(v) {
  try {
    const u = new URL(v);
    return u.protocol === 'https:' && !!u.host;
  } catch {
    return false;
  }
}

const renderPreview = () => {
  const url = avatarInput.value.trim();
  preview.replaceChildren(avatarNode(isImageURL(url) ? url : '', nameInput.value.trim() || me.name, 'h-16 w-16', 'text-headline-sm'));
};
nameInput.addEventListener('input', debounce(renderPreview, 150));
avatarInput.addEventListener('input', debounce(renderPreview, 400));

const profileDirty = trackDirty(profileForm, () => ({
  name: nameInput.value.trim(),
  email: emailInput.value.trim(),
  avatar_url: avatarInput.value.trim(),
}));

function applyUser(user) {
  Object.assign(me, {
    name: user.name,
    email: user.email,
    avatar_url: user.avatar_url,
    preferences: user.preferences || {},
  });
  document.querySelectorAll('[data-user-name]').forEach((n) => {
    n.textContent = user.name;
  });
  document.querySelectorAll('[data-user-avatar]').forEach((n) => {
    n.replaceChildren(avatarNode(user.avatar_url, user.name, 'h-8 w-8', 'text-label-md'));
  });
}

profileForm.addEventListener('submit', async (ev) => {
  ev.preventDefault();
  clearFieldErrors(profileForm);
  const payload = { name: nameInput.value.trim(), email: emailInput.value.trim(), avatar_url: avatarInput.value.trim() };
  const local = {};
  if (!payload.name) local.name = 'Enter your name.';
  if (!payload.email) local.email = 'Enter your email address.';
  else if (!emailInput.checkValidity()) local.email = 'Enter a valid email address.';
  if (payload.avatar_url && !isImageURL(payload.avatar_url)) local.avatar_url = 'Use an https:// image link, or leave it empty.';
  if (setFieldErrors(profileForm, local)) return;

  const submit = profileForm.querySelector('button[type=submit]');
  const restore = setBusy(submit, 'Saving…');
  try {
    const user = await api.patch('/me', payload);
    applyUser(user);
    nameInput.value = user.name;
    emailInput.value = user.email;
    avatarInput.value = user.avatar_url || '';
    renderPreview();
    restore();
    profileDirty.reset();
    toast('success', 'Profile saved.');
  } catch (err) {
    restore();
    submit.disabled = false; // still dirty: allow a retry
    if (err.fields && Object.keys(err.fields).length) setFieldErrors(profileForm, err.fields);
    else if (err.status === 409) setFieldErrors(profileForm, { email: 'Another account already uses this email.' });
    else toastError(err);
  }
});

// Password

const passwordForm = document.getElementById('password-form');
const currentPw = document.getElementById('pw-current');
const newPw = document.getElementById('pw-new');
const confirmPw = document.getElementById('pw-confirm');
const bars = [...passwordForm.querySelectorAll('[data-bar]')];
const strengthText = passwordForm.querySelector('[data-strength-text]');

const STRENGTH = [
  { label: 'At least 8 characters. Longer passphrases are stronger.', color: '' },
  { label: 'Weak: add more characters.', color: 'bg-rose-500' },
  { label: 'Fair: mix in numbers, symbols or capitals, or make it longer.', color: 'bg-indigo-400' },
  { label: 'Good.', color: 'bg-emerald-500' },
  { label: 'Strong.', color: 'bg-emerald-600' },
];

// Scores 0-4. Only a hint: the server enforces just the length.
function strength(pw) {
  if (!pw) return 0;
  if (pw.length < 8) return 1;
  const classes = [/[a-z]/, /[A-Z]/, /\d/, /[^A-Za-z0-9]/].filter((re) => re.test(pw)).length;
  if (/^(.)\1+$/.test(pw)) return 1;
  if ((pw.length >= 12 && classes >= 3) || pw.length >= 16) return 4;
  if (pw.length >= 12 || classes >= 3) return 3;
  return 2;
}

function renderStrength() {
  const score = strength(newPw.value);
  const { label, color } = STRENGTH[score];
  bars.forEach((bar, i) => {
    bar.className = `h-1 flex-1 rounded-full ${i < score && color ? color : 'bg-slate-200'}`;
  });
  strengthText.textContent = label;
}
newPw.addEventListener('input', renderStrength);

passwordForm.addEventListener('submit', async (ev) => {
  ev.preventDefault();
  clearFieldErrors(passwordForm);
  const local = {};
  if (!currentPw.value) local.current_password = 'Enter your current password.';
  if (newPw.value.length < 8) local.new_password = 'Use at least 8 characters.';
  else if (newPw.value === currentPw.value) local.new_password = 'Choose a password different from the current one.';
  if (!local.new_password && confirmPw.value !== newPw.value) local.confirm_password = "The passwords don't match.";
  if (setFieldErrors(passwordForm, local)) return;

  const submit = passwordForm.querySelector('button[type=submit]');
  const restore = setBusy(submit, 'Changing…');
  try {
    await api.post('/me/password', { current_password: currentPw.value, new_password: newPw.value });
    passwordForm.reset();
    renderStrength();
    toast('success', 'Password changed.');
  } catch (err) {
    if (err.fields && Object.keys(err.fields).length) setFieldErrors(passwordForm, err.fields);
    else toastError(err);
  } finally {
    restore();
  }
});

// Preferences

const prefsForm = document.getElementById('prefs-form');
const envInput = document.getElementById('pref-env');
const indentValue = () => Number(prefsForm.querySelector('input[name=json_indent]:checked')?.value || 2);
const prefsDirty = trackDirty(prefsForm, () => ({ default_env: envInput.value.trim(), json_indent: indentValue() }));

prefsForm.addEventListener('submit', async (ev) => {
  ev.preventDefault();
  clearFieldErrors(prefsForm);
  const submit = prefsForm.querySelector('button[type=submit]');
  const restore = setBusy(submit, 'Saving…');
  try {
    const user = await api.patch('/me', { preferences: { default_env: envInput.value.trim(), json_indent: indentValue() } });
    applyUser(user);
    envInput.value = (user.preferences && user.preferences.default_env) || '';
    restore();
    prefsDirty.reset();
    toast('success', 'Preferences saved.');
  } catch (err) {
    restore();
    submit.disabled = false; // still dirty: allow a retry
    if (err.fields && Object.keys(err.fields).length) setFieldErrors(prefsForm, err.fields);
    else toastError(err);
  }
});

// Leaving with unsaved changes

window.addEventListener('beforeunload', (e) => {
  if (profileDirty.isDirty() || prefsDirty.isDirty()) {
    e.preventDefault();
    e.returnValue = '';
  }
});

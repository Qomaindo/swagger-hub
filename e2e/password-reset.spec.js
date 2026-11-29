const { test, expect } = require('@playwright/test');
const { DEVELOPER, login, readMail } = require('./fixtures');

test('forgot password: email link, new password, old sessions signed out', async ({ page, browser }) => {
  // A session from before the reset, in another browser.
  const other = await browser.newContext();
  const otherPage = await other.newPage();
  await login(otherPage, DEVELOPER);

  await page.goto('/login');
  await page.getByRole('link', { name: 'Forgot password?' }).click();
  await expect(page).toHaveURL(/\/forgot-password$/);
  await page.getByLabel('Email').fill(DEVELOPER.email);
  await page.getByRole('button', { name: 'Send reset link' }).click();
  await expect(page.getByText('Check your email')).toBeVisible();

  const mail = await readMail(DEVELOPER.email);
  const link = mail.match(/http:\/\/127\.0\.0\.1:8091\/reset-password#token=[A-Za-z0-9_-]+/);
  expect(link, mail).not.toBeNull();

  await page.goto(link[0]);
  // The token is taken out of the address bar right away.
  await expect(page).toHaveURL(/\/reset-password$/);
  const newPassword = 'e2e-new-password-2';
  await page.getByLabel('New password', { exact: true }).fill(newPassword);
  await page.getByLabel('Repeat the new password').fill(newPassword);
  await page.getByRole('button', { name: 'Save new password' }).click();
  await expect(page).toHaveURL(/\/login$/);
  await expect(page.getByText('Your password is changed')).toBeVisible();

  await login(page, { email: DEVELOPER.email, password: newPassword });

  // The other browser was signed out by the reset.
  await otherPage.goto('/dashboard');
  await expect(otherPage).toHaveURL(/\/login/);
  await other.close();

  // The link works only once.
  await page.goto(link[0]);
  await page.getByLabel('New password', { exact: true }).fill('e2e-new-password-3');
  await page.getByLabel('Repeat the new password').fill('e2e-new-password-3');
  await page.getByRole('button', { name: 'Save new password' }).click();
  await expect(page.getByText('expired or was already used')).toBeVisible();
});

test('a reset page without a token says the link is not complete', async ({ page }) => {
  await page.goto('/reset-password');
  await expect(page.getByText('This link is not complete')).toBeVisible();
});

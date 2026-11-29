const { test, expect } = require('@playwright/test');
const { ADMIN, login, petsSpec } = require('./fixtures');

test('import a spec, run Try It Out, see it in history, share it', async ({ page, browser }) => {
  await login(page, ADMIN);

  // Import by pasting JSON.
  await page.getByRole('button', { name: 'Import API (JSON)' }).click();
  const dialog = page.getByRole('dialog', { name: 'Import API' });
  await dialog.getByRole('tab', { name: /paste/i }).click();
  await dialog.locator('#import-raw').fill(petsSpec('E2E Pets'));
  const submit = dialog.locator('#import-submit');
  await expect(submit).toBeEnabled();
  await submit.click();
  await expect(page).toHaveURL(/\/projects\/\d+$/);
  await expect(page.getByRole('heading', { name: 'E2E Pets' })).toBeVisible();

  // Open GET /healthz and send it through the proxy (the e2e server answers it).
  await page.getByText('/healthz').first().click();
  const tryIt = page.getByRole('complementary', { name: 'Try GET /healthz' });
  await expect(tryIt).toBeVisible();
  await tryIt.getByRole('button', { name: 'Execute' }).click();
  await expect(tryIt.getByText('200 OK')).toBeVisible();
  await expect(tryIt.getByText('"database"').first()).toBeVisible();

  // The request is in this user's history.
  await tryIt.getByRole('button', { name: 'History' }).click();
  await expect(tryIt.getByText('Your last 1 request')).toBeVisible();

  // cURL copies the resolved request.
  await page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
  await tryIt.getByRole('button', { name: 'cURL' }).click();
  const curl = await page.evaluate(() => navigator.clipboard.readText());
  expect(curl).toContain("curl 'http://127.0.0.1:8091/healthz'");

  // Share it: the link opens without signing in.
  await tryIt.getByRole('button', { name: 'Share' }).click();
  const share = page.getByRole('dialog', { name: 'Share this response' });
  await share.getByRole('button', { name: 'Create link' }).click();
  const url = await share.locator('#share-link-0').inputValue();
  expect(url).toMatch(/^http:\/\/127\.0\.0\.1:8091\/s\/[A-Za-z0-9_-]+$/);

  const anon = await browser.newContext();
  const anonPage = await anon.newPage();
  await anonPage.goto(url);
  await expect(anonPage.getByText('200').first()).toBeVisible();
  await expect(anonPage.getByText('"database"').first()).toBeVisible();
  // A share link gives no access to anything else.
  await anonPage.goto('/dashboard');
  await expect(anonPage).toHaveURL(/\/login/);
  await anon.close();
  await share.getByRole('button', { name: 'Close' }).click();
  await expect(share).toBeHidden();

  // The Changes and Activity tabs record the import.
  await page.getByRole('tab', { name: 'Changes' }).click();
  await expect(page.getByText('First import')).toBeVisible();
  await page.getByRole('tab', { name: 'Activity' }).click();
  await expect(page.getByText('created the project from an import')).toBeVisible();
  await expect(page.getByText('shared a response')).toBeVisible();
});

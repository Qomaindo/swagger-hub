const { test, expect } = require('@playwright/test');
const { ADMIN, VIEWER, login, apiAs, petsSpec } = require('./fixtures');

test('a viewer reads docs and uses Try It Out, but cannot edit', async ({ page }) => {
  await login(page, VIEWER);
  // Everyone sees the User List, but only admins manage it.
  await page.goto('/users');
  await expect(page.getByRole('heading', { name: 'User List' }).first()).toBeVisible();
  await expect(page.getByRole('button', { name: /add user/i })).toHaveCount(0);

  await page.goto('/projects');
  await page.getByRole('link', { name: 'Core Payment API' }).first().click();
  await expect(page.getByRole('heading', { name: 'Core Payment API' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Re-import' })).toHaveCount(0);

  // Try It Out is there for viewers.
  await page.locator('[id^="ep-"]').first().click();
  await expect(page.getByRole('button', { name: 'Execute' }).first()).toBeVisible();

  // Environments are read-only.
  await page.getByRole('tab', { name: 'Env Setting' }).click();
  await expect(page.getByText('You have read-only access')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Save Environment' })).toHaveCount(0);
});

test('a viewer cannot open a project they are not a member of', async ({ page }) => {
  const admin = await apiAs(ADMIN);
  const res = await admin.post('/api/v1/projects/import', { data: { raw: petsSpec('E2E Private') } });
  expect(res.status()).toBe(201);
  const { id } = await res.json();
  await admin.dispose();

  await login(page, VIEWER);
  await page.goto('/projects');
  await expect(page.getByText('E2E Private')).toHaveCount(0);
  await page.goto(`/projects/${id}`);
  await expect(page.getByText(/not found|doesn.t exist|no access/i).first()).toBeVisible();
});

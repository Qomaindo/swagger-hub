// Shared values and helpers for the browser tests.
//
// PASSWORD is a test-only value: cmd/e2eserver seeds the demo users with it in a throwaway
// test_e2e_ schema that is dropped after the run. It is not used anywhere else.

const fs = require('fs');
const path = require('path');
const { expect, request } = require('@playwright/test');

const BASE_URL = 'http://127.0.0.1:8091';
const PASSWORD = 'e2e-demo-password-1';
const ADMIN = { email: 'admin@swaggerhub.local', password: PASSWORD };
const DEVELOPER = { email: 'dev@swaggerhub.local', password: PASSWORD };
const VIEWER = { email: 'viewer@swaggerhub.local', password: PASSWORD };
const MAIL_DIR = path.join(__dirname, '.mail');

async function login(page, user) {
  await page.goto('/login');
  await page.getByLabel('Email').fill(user.email);
  await page.locator('#password').fill(user.password);
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page).toHaveURL(/\/dashboard$/);
}

// An API client signed in as user, cookies kept, for test setup.
async function apiAs(user) {
  const api = await request.newContext({ baseURL: BASE_URL, extraHTTPHeaders: { 'X-Requested-With': 'fetch' } });
  const res = await api.post('/api/v1/auth/login', { data: user });
  expect(res.status(), 'API login').toBe(200);
  return api;
}

// The spec's server is the e2e server itself, so Try It works offline.
function petsSpec(title) {
  return JSON.stringify({
    openapi: '3.0.0',
    info: { title, version: '1.0.0' },
    servers: [{ url: BASE_URL }],
    paths: {
      '/healthz': { get: { summary: 'Health check', tags: ['ops'], responses: { 200: { description: 'ok' } } } },
      '/pets': { get: { summary: 'List pets', tags: ['pets'], responses: { 200: { description: 'ok' } } } },
    },
  });
}

// Waits for the email the e2e server wrote for address and returns its text.
async function readMail(address, { timeout = 10_000 } = {}) {
  const file = path.join(MAIL_DIR, address.toLowerCase().replace('@', '_at_') + '.txt');
  const until = Date.now() + timeout;
  while (Date.now() < until) {
    if (fs.existsSync(file)) return fs.readFileSync(file, 'utf8');
    await new Promise((r) => setTimeout(r, 200));
  }
  throw new Error(`no email for ${address}`);
}

module.exports = { BASE_URL, PASSWORD, ADMIN, DEVELOPER, VIEWER, login, apiAs, petsSpec, readMail };

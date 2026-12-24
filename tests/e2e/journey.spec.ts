import { expect, test } from '@playwright/test';

// Phase 1 UI journey (login → shell) + productization navigation check.
// The API-level journey — enroll → dispatch → audit — is scripts/e2e-journey.sh.
const NAME_INPUT = 'form input:not([type=password])';
const PASS_INPUT = 'form input[type=password]';
const LOGIN_BUTTON = 'button[type=submit]';

test.describe('login and shell', () => {
  test('login page renders the form', async ({ page }) => {
    await page.goto('/');
    await expect(page.getByRole('heading', { name: 'Vesper' })).toBeVisible();
    await expect(page.locator(NAME_INPUT)).toBeVisible();
    await expect(page.locator(PASS_INPUT)).toBeVisible();
    await expect(page.locator(LOGIN_BUTTON)).toHaveText(/登录/);
  });

  test('wrong password shows an error', async ({ page }) => {
    await page.goto('/');
    await page.locator(NAME_INPUT).fill('admin');
    await page.locator(PASS_INPUT).fill('definitely-wrong');
    await page.locator(LOGIN_BUTTON).click();
    await expect(page.locator('p.text-destructive')).toBeVisible({ timeout: 10_000 });
  });

  test('admin login lands on the overview, nav reaches servers', async ({ page }) => {
    const name = process.env.VESPER_E2E_USER ?? 'admin';
    const password = process.env.VESPER_E2E_PASSWORD ?? 'admin';
    await page.goto('/');
    await page.locator(NAME_INPUT).fill(name);
    await page.locator(PASS_INPUT).fill(password);
    await page.locator(LOGIN_BUTTON).click();
    // Productization: the landing page is the overview, not /servers.
    // Scoped to <main>: the header also carries the page title h1.
    await expect(page).toHaveURL(/\/$/);
    await expect(page.getByRole('main').getByRole('heading', { name: '总览' })).toBeVisible();
    // Sidebar navigation is client-side (no full page reload).
    await page.getByRole('navigation').getByRole('link', { name: '服务器' }).click();
    await expect(page).toHaveURL(/\/servers$/);
    await expect(page.getByRole('main').getByRole('heading', { name: '服务器' })).toBeVisible();
  });
});
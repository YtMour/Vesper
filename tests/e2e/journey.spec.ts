import { expect, test } from '@playwright/test';

// Phase 1 UI journey (login → shell). The API-level journey —
// enroll → dispatch → audit — is scripts/e2e-journey.sh.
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

  test('admin login lands on the servers page', async ({ page }) => {
    const name = process.env.VESPER_E2E_USER ?? 'admin';
    const password = process.env.VESPER_E2E_PASSWORD ?? 'admin';
    await page.goto('/');
    await page.locator(NAME_INPUT).fill(name);
    await page.locator(PASS_INPUT).fill(password);
    await page.locator(LOGIN_BUTTON).click();
    await expect(page).toHaveURL(/\/servers/);
    await expect(page.getByRole('heading', { name: '服务器' })).toBeVisible();
  });
});
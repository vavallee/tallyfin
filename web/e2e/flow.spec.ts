// The built binary against the fake Jellyfin: setup, a server, a play that
// appears by itself, and a stop. Run by scripts/ci/e2e.sh.
import { expect, test } from '@playwright/test';

const control = process.env.E2E_CONTROL ?? 'http://127.0.0.1:58200';

test('setup, add a server, see a play and ask it to stop', async ({ page, request }) => {
  const errors: string[] = [];
  page.on('pageerror', (e) => errors.push(e.message));
  page.on('console', (m) => {
    // A refused request is logged by the browser; /me before setup is one.
    if (m.type() === 'error' && !m.text().startsWith('Failed to load resource')) errors.push(m.text());
  });
  const server = (await (await request.get(`${control}/server`)).json()) as { url: string; apiKey: string };

  await page.goto('/');
  await expect(page).toHaveURL(/\/welcome$/);
  await page.getByLabel('Setup token').fill(process.env.E2E_SETUP_TOKEN ?? '');
  await page.getByLabel('Username').fill('owner');
  await page.getByLabel('Password').fill('an end to end password');
  await page.getByRole('button', { name: 'Create the owner account' }).click();

  await page.getByLabel('Server address').fill(server.url);
  await page.getByLabel('API key').fill(server.apiKey);
  await page.getByRole('button', { name: 'Test and add the server' }).click();
  await expect(page.getByText(/^Connected to /)).toBeVisible();
  await page.getByRole('link', { name: 'Go to activity' }).click();
  await expect(page.getByText('Nothing is playing.')).toBeVisible();

  // The page is not loaded again: the play arrives as an event. The server's
  // connection is made in the background, so the play is repeated until read.
  const card = page.getByRole('article');
  await expect(async () => {
    await request.post(`${control}/play`);
    await expect(card).toBeVisible({ timeout: 2000 });
  }).toPass({ timeout: 60_000 });
  await expect(card.getByRole('heading')).toHaveText('An end-to-end film');
  await expect(page).toHaveTitle('(1) Tallyfin');

  await card.getByRole('button', { name: 'Stop' }).click();
  await page.getByRole('button', { name: 'Request stop' }).click();
  await expect(page.getByRole('status')).toContainText('Stop requested');

  expect(errors).toEqual([]);
});

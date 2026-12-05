import { test, expect } from '@playwright/test';

test.describe('Orpheus browser smoke', () => {
  test('loads library, filters songs, and requests audio on play', async ({
    page,
  }) => {
    const audioResponses: number[] = [];
    page.on('response', (resp) => {
      if (resp.url().includes('/api/songs/') && resp.url().endsWith('/audio')) {
        audioResponses.push(resp.status());
      }
    });

    await page.goto('/home');
    await expect(
      page.getByRole('button', { name: /After the rain/i }).first(),
    ).toBeVisible();

    const search = page
      .getByRole('searchbox')
      .or(page.locator('input[type="search"], input[placeholder*="Search"]'))
      .first();
    await search.fill('Blue hour');
    await expect(
      page.getByRole('button', { name: /Blue hour/i }).first(),
    ).toBeVisible();
    await expect(
      page.getByRole('button', { name: /After the rain/i }),
    ).toHaveCount(0);

    await search.fill('');
    await page
      .getByRole('button', { name: /After the rain/i })
      .first()
      .click();

    await expect
      .poll(
        () => audioResponses.some((status) => status === 200 || status === 206),
        {
          timeout: 10_000,
        },
      )
      .toBe(true);
  });

  test('navigates to discovery and opens review workspace', async ({
    page,
  }) => {
    await page.goto('/home');
    await page
      .getByRole('link', { name: /Add songs/i })
      .first()
      .click();
    await expect(page).toHaveURL(/\/discover/);

    const input = page.getByRole('searchbox', {
      name: /Song title and artist/i,
    });
    await input.fill('After the rain Sora');
    await input.press('Enter');

    await expect(page).toHaveURL(/\/discover\/review/);
    await expect(
      page.getByRole('button', { name: /Save/i }).first(),
    ).toBeVisible();
  });

  test('renders cleanly on mobile viewport without horizontal overflow', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto('/home');
    await expect(
      page.getByRole('button', { name: /After the rain/i }).first(),
    ).toBeVisible();

    const overflow = await page.evaluate(
      () =>
        document.documentElement.scrollWidth -
        document.documentElement.clientWidth,
    );
    expect(overflow).toBeLessThanOrEqual(1);
  });
});

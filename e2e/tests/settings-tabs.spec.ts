import { devices, expect, test, type Page } from '@playwright/test';

// Headless Chromium hides scrollbars unless told not to; here they must take up space.
const { defaultBrowserType: _, ...chrome } = devices['Desktop Chrome'];
test.use({ ...chrome, launchOptions: { ignoreDefaultArgs: ['--hide-scrollbars'] } });

const tabs = ['accounts', 'runs', 'skills', 'project', 'notifications', 'appearance'];

/** Opens each tab from the top of the page and checks that nothing moved sideways. */
async function expectSteady(page: Page) {
  const seen: Record<string, unknown> = {};
  const scrolls: Record<string, boolean> = {};
  for (const tab of tabs) {
    await page.evaluate(() => scrollTo(0, 0));
    const link = page.locator(`.settings .tabs a[href*="settings/${tab}"]`);
    await link.click();
    await expect(link).toHaveClass(/\bon\b/);
    await expect(page.locator('.panes')).not.toBeEmpty();
    const now = await page.evaluate(() => {
      const across = (selector: string) => {
        const { left, width } = document.querySelector(selector)!.getBoundingClientRect();
        return { left, width };
      };
      return {
        scrolls: document.documentElement.scrollHeight > innerHeight,
        boxes: { heading: across('.settings h1'), tabs: across('.settings .tabs'), content: across('.panes') },
      };
    });
    scrolls[tab] = now.scrolls;
    seen[tab] = now.boxes;
  }
  // A long tab has a scrollbar, a short one still has none.
  expect(scrolls).toMatchObject({ runs: true, appearance: false });
  expect(seen).toEqual(Object.fromEntries(tabs.map((tab) => [tab, seen.accounts])));
}

for (const [width, height] of [
  [1440, 900],
  [1000, 800],
  [390, 844],
] as const) {
  test(`changing tabs in Settings moves nothing sideways at ${width}x${height}`, async ({ page }) => {
    await page.setViewportSize({ width, height });
    await page.goto('/?mock#/settings/accounts');
    await expectSteady(page);
  });
}

test('changing tabs in Settings moves nothing sideways next to the Manager panel', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto('/?mock#/settings/accounts');
  await page.locator('button.ask').click();
  await expect(page.locator('.manager-panel')).toBeVisible();
  await expectSteady(page);
});

import { devices, expect, test, type Page } from '@playwright/test';

// Headless Chromium hides scrollbars unless told not to; here they must take up space.
const { defaultBrowserType: _, ...chrome } = devices['Desktop Chrome'];
test.use({ ...chrome, launchOptions: { ignoreDefaultArgs: ['--hide-scrollbars'] } });

/** Opens a popup of the page and measures it at set moments of its opening animation, which is held still. */
async function opening(page: Page, button: string) {
  await page.addStyleTag({ content: 'dialog, dialog * { animation-play-state: paused !important }' });
  await page.locator(button).click();
  const dialog = page.locator('dialog[open]');
  await expect(dialog.locator('.body')).toBeVisible();
  return dialog.evaluate((dialog: HTMLDialogElement) => {
    const panel = dialog.querySelector('.sheet')!;
    const body = dialog.querySelector<HTMLElement>('.body')!;
    const animations = dialog.getAnimations({ subtree: true });
    return [0, 60, 120, 180].map((ms) => {
      for (const a of animations) a.currentTime = ms;
      return {
        top: panel.getBoundingClientRect().top,
        opacity: +getComputedStyle(dialog).opacity * +getComputedStyle(panel).opacity,
        scrollbar: dialog.offsetWidth - dialog.clientWidth,
        bodyScrollbar: body.offsetWidth - body.clientWidth,
        // The Stop button of Read aloud, which moves into the popup.
        stop: dialog.querySelector('.read-aloud')?.getBoundingClientRect().toJSON(),
      };
    });
  });
}

for (const [width, height] of [
  [1280, 800],
  [390, 844],
] as const) {
  for (const [name, button] of [
    ['Projects', 'button.switcher'],
    ['New ticket', 'button.fab'],
    ['More', 'button.dots'],
  ] as const) {
    // The dots are on phones only.
    if (name === 'More' && width > 390) continue;
    test(`${name} opens without a scrollbar at ${width}x${height}`, async ({ page }) => {
      await page.setViewportSize({ width, height });
      await page.goto('/?mock#/p/1');
      const frames = await opening(page, button);
      const [first, , late, last] = frames;
      expect(frames.map((f) => f.scrollbar)).toEqual([0, 0, 0, 0]);
      // A form too tall for the screen scrolls in the body, from the first frame to the last.
      expect(frames.map((f) => f.bodyScrollbar)).toEqual(frames.map(() => (name === 'New ticket' ? last.bodyScrollbar : 0)));
      // It still rises 24px while it fades in, over 0.18 seconds.
      expect(first.top - last.top).toBeCloseTo(24, 0);
      expect(first.opacity).toBeCloseTo(0.6);
      expect(late.opacity).toBeLessThan(1);
      expect(last.opacity).toBe(1);
    });
  }

  test(`Stop stays in place when a popup opens while reading aloud at ${width}x${height}`, async ({ page }) => {
    await page.setViewportSize({ width, height });
    // A voice that never finishes.
    await page.addInitScript(() => {
      Object.defineProperty(window, 'speechSynthesis', { value: { speak() {}, cancel() {}, resume() {}, getVoices: () => [] } });
    });
    await page.goto('/?mock#/p/1');
    await page.locator('main h1, main h2').first().selectText();
    await page.keyboard.press('Alt+O');
    const stop = page.getByRole('button', { name: 'Stop', exact: true });
    await expect(stop).toBeVisible();
    const before = await stop.evaluate((e) => e.getBoundingClientRect().toJSON());
    const frames = await opening(page, 'button.switcher');
    expect(frames.map((f) => f.stop)).toEqual(frames.map(() => before));
    expect(frames.map((f) => f.scrollbar)).toEqual([0, 0, 0, 0]);
    await stop.click(); // fails when the popup covers it or cuts it off
    await expect(stop).toHaveCount(0);
  });

  test(`a long project list scrolls inside its popup at ${width}x${height}`, async ({ page }) => {
    await page.setViewportSize({ width, height });
    await page.goto('/?mock#/p/1');
    await page.locator('button.switcher').click();
    const dialog = page.getByRole('dialog', { name: 'Projects' });
    await dialog.locator('.list').evaluate((list) => {
      for (let i = 0; i < 40; i++) list.append(list.firstElementChild!.cloneNode(true));
    });
    const last = dialog.locator('.list li').last();
    await expect(last).not.toBeInViewport();
    await dialog.locator('.body').hover();
    await page.mouse.wheel(0, 10_000);
    await expect(last).toBeInViewport({ ratio: 1 });
    await expect(dialog.getByRole('heading', { name: 'Projects' })).toBeInViewport({ ratio: 1 });
    expect(await dialog.evaluate((d) => d.scrollHeight - d.clientHeight)).toBe(0);
  });
}

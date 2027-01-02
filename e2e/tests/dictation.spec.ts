import { devices, expect, test, type Locator, type Page } from '@playwright/test';

// Dictation with a made-up speech recognition: the real one needs a microphone
// and the speech service of the browser's maker.

type Words = [text: string, final?: boolean][];
declare global {
  interface Window {
    /** What the page hears: every phrase since the recognizer started. */
    hear(...words: Words): void;
    /** Ends the recognizer, as the browser does after a pause or an error. */
    hush(error?: string): void;
    recognizers: { lang: string; continuous: boolean; running: boolean }[];
  }
}

const { defaultBrowserType: _, ...desktop } = devices['Desktop Chrome'];

async function fakeSpeech(page: Page) {
  await page.addInitScript(() => {
    window.recognizers = [];
    class FakeRecognition {
      lang = '';
      continuous = false;
      interimResults = false;
      running = false;
      onresult?: (e: object) => void;
      onerror?: (e: object) => void;
      onend?: () => void;
      start() {
        this.running = true;
        window.recognizers.push(this);
      }
      stop() {
        setTimeout(() => this.end());
      }
      abort() {
        this.running = false;
      }
      end() {
        this.running = false;
        this.onend?.();
      }
    }
    const last = () => window.recognizers.at(-1) as FakeRecognition;
    window.hear = (...words) =>
      last().onresult?.({ results: words.map(([transcript, isFinal = false]) => ({ isFinal, 0: { transcript, confidence: isFinal ? 0.9 : 0 } })) });
    window.hush = (error) => {
      if (error) last().onerror?.({ error });
      last().end();
    };
    Object.assign(window, { SpeechRecognition: FakeRecognition, webkitSpeechRecognition: FakeRecognition });
  });
}

const hear = (page: Page, ...words: Words) => page.evaluate((w) => window.hear(...w), words);
const hush = (page: Page, error?: string) => page.evaluate((e) => window.hush(e), error);
const running = (page: Page) => page.evaluate(() => window.recognizers.filter((r) => r.running).length);

/** The mic of a text box: the button in the same frame. */
const micOf = (box: Locator) => box.locator('xpath=ancestor::*[contains(@class, "inside")][1]').getByRole('button');

async function text(box: Locator): Promise<string> {
  return box.evaluate((el) => {
    if (el instanceof HTMLTextAreaElement || el instanceof HTMLInputElement) return el.value;
    return el.querySelector('.cm-placeholder') ? '' : (el as HTMLElement).innerText.replace(/\n$/, '');
  });
}

/** Loads a screen of the mock data anew and presses buttons. */
async function open(page: Page, hash: string, ...press: string[]) {
  await page.goto('about:blank');
  await page.goto(`/?mock${hash}`);
  for (const p of press) await page.locator(p).first().click();
}

const BOXES: [name: string, hash: string, press: string[]][] = [
  ['Ask the Manager', '#/p/1/manager', []],
  ['Message the Manager', '#/p/1/manager', ['aside button.open']],
  ['Message the agent', '#/p/1/t/102/log', []],
  ['Rough idea', '#/p/1/board', ['.fab']],
  ['Title', '#/p/1/t/104/requirement', ['button:text("Edit")']],
  ['Idea', '#/p/1/t/104/requirement', ['button:text("Edit")']],
  ['Reason (optional)', '#/p/1/t/104/requirement', ['button:text("Won\'t do")']],
  ['What should change? (required)', '#/p/1/t/107/pr', ['button:text("Request changes…")']],
  ['Name', '#/p/1/schedules', ['button:text("New job")']],
  ['Prompt', '#/p/1/schedules', ['button:text("New job")']],
  ['Description (optional)', '#/p/1/board', ['.switcher', 'dialog[open] button:text("New project")']],
];

test.describe('dictation', () => {
  test.beforeEach(({ page }) => fakeSpeech(page));

  for (const [device, use] of [
    ['a phone', {}],
    ['a computer', desktop],
  ] as const) {
    test.describe(`on ${device}`, () => {
      test.use(use);

      for (const [name, hash, press] of BOXES) {
        test(`works in “${name}”`, async ({ page }) => {
          await open(page, hash, ...press);
          const box = page.getByRole('textbox', { name, exact: true });
          const mic = micOf(box);
          await expect(mic).toHaveAccessibleName('Dictate');
          const typed = await text(box);
          const before = typed && `${typed} `;
          await mic.click();
          await expect(mic).toHaveAccessibleName('Stop dictating');
          // The press took no focus, which would open a phone's keyboard.
          await expect(box).not.toBeFocused();
          expect(await page.evaluate(() => window.recognizers[0])).toMatchObject({ lang: 'en-US', continuous: device === 'a computer' });

          await hear(page, ['I scream']);
          await expect.poll(() => text(box)).toBe(`${before}I scream`);
          await hear(page, ['ice cream', true]);
          await hush(page);
          await hear(page, ['is good']);
          await expect.poll(() => text(box)).toBe(`${before}ice cream is good`);
          await mic.click();
          await expect(mic).toHaveAccessibleName('Dictate');
          expect(await running(page)).toBe(0);
          expect(await text(box)).toBe(`${before}ice cream is good`);

          // The button is inside the box and the text keeps clear of it.
          const [b, m] = [(await box.boundingBox())!, (await mic.boundingBox())!];
          expect(m.x).toBeGreaterThan(b.x);
          expect(m.x + m.width).toBeLessThanOrEqual(b.x + b.width + 1);
          expect(m.y).toBeGreaterThanOrEqual(b.y - 1);
          expect(m.y + m.height).toBeLessThanOrEqual(b.y + b.height + 1);
          expect(await box.evaluate((el) => parseFloat(getComputedStyle(el).paddingRight))).toBeGreaterThanOrEqual(42);
        });
      }
    });
  }

  test('works in the answers to questions, and does not submit the round', async ({ page }) => {
    await open(page, '#/p/1/t/101/questions');
    await page.locator('.round label', { hasText: 'Other…' }).first().click();
    const box = page.locator('.round').getByRole('textbox').first();
    const question = page.locator('.round fieldset').filter({ has: page.getByRole('textbox') }).first();
    await micOf(box).click();
    await hear(page, ['something else', true]);
    await expect.poll(() => text(box)).toBe('something else');
    await expect(question.getByText('✓ Answered')).toBeVisible();
    await expect(micOf(box)).toHaveAccessibleName('Stop dictating');
    await expect(page.getByText(/Round \d+ is complete/)).toHaveCount(0);
    // Picking an option instead closes the box.
    await question.getByRole('radio').first().click();
    await expect(box).toHaveCount(0);
    expect(await running(page)).toBe(0);
  });

  test('boxes for exact values have no mic', async ({ page }) => {
    for (const [hash, ...press] of [
      ['#/settings/accounts'],
      ['#/settings/project/1', 'button:text("Add MCP server")'],
      ['#/settings/project/1', 'button:text("Delete project")'],
      ['#/p/1/board', '.switcher', 'dialog[open] button:text("Add project")'],
      ['#/p/1/t/101/questions', 'button.summary'],
    ]) {
      await open(page, hash, ...press);
      await expect(page.locator('input:visible').first()).toBeVisible();
      await expect(page.locator('main, dialog[open]').getByRole('button', { name: 'Dictate' }), hash).toHaveCount(0);
    }
    // Forms with both kinds: only the boxes listed above.
    await open(page, '#/p/1/schedules', 'button:text("New job")');
    await expect(page.getByRole('dialog').getByRole('button', { name: 'Dictate' })).toHaveCount(2);
    await open(page, '#/p/1/board', '.switcher', 'dialog[open] button:text("New project")');
    await expect(page.getByRole('dialog').getByRole('button', { name: 'Dictate' })).toHaveCount(1);
  });

  for (const [kind, hash, press, name] of [
    ['a plain box', '#/p/1/manager', [], 'Ask the Manager'],
    ['the markdown box', '#/p/1/board', ['.fab'], 'Rough idea'],
  ] as const) {
    test(`in ${kind}, goes in at the cursor and keeps what is typed meanwhile`, async ({ page }) => {
      await open(page, hash, ...press);
      const box = page.getByRole('textbox', { name, exact: true });
      await box.fill('before after');
      await box.press('Home');
      for (let i = 0; i < 6; i++) await box.press('Shift+ArrowRight');
      await micOf(box).click();
      await expect(box).toBeFocused();
      await hear(page, ['hello']);
      await expect.poll(() => text(box)).toBe('before hello after');
      await box.press('End');
      await page.keyboard.type(' all!');
      await hear(page, ['hello world', true]);
      await expect.poll(() => text(box)).toBe('before hello world after all!');
      await page.keyboard.type('?');
      await hear(page, ['hello world', true], ['again']);
      await expect.poll(() => text(box)).toBe('before hello world again after all!?');
      // Changing the phrase that is being corrected keeps the change.
      await box.fill('mine');
      await hear(page, ['hello world', true], ['again and again']);
      expect(await text(box)).toBe('mine');
      await expect(micOf(box)).toHaveAccessibleName('Stop dictating');
    });
  }

  test('sending empties the box and turns the mic off', async ({ page }) => {
    await open(page, '#/p/1/manager', 'aside button.open');
    const box = page.getByRole('textbox', { name: 'Message the Manager' });
    await micOf(box).click();
    await hear(page, ['what is next']);
    await expect(page.locator('.msgs .user', { hasText: 'what is next' })).toHaveCount(0);
    // Grab it first: a real recognizer can still be about to report.
    await page.evaluate(() => Object.assign(window, { late: (window.recognizers.at(-1) as unknown as { onresult: unknown }).onresult }));
    await page.getByRole('button', { name: 'Send' }).click();
    await expect(page.locator('aside').getByText('what is next')).toBeVisible();
    await expect(micOf(box)).toHaveAccessibleName('Dictate');
    expect(await running(page)).toBe(0);
    await hear(page, ['what is next week', true]);
    expect(await text(box)).toBe('');
  });

  test('closing the box, leaving the app and starting another mic turn it off', async ({ page }) => {
    await open(page, '#/p/1/schedules', 'button:text("New job")');
    const dialog = page.getByRole('dialog');
    const [name, prompt] = ['Name', 'Prompt'].map((n) => dialog.getByRole('textbox', { name: n, exact: true }));
    await micOf(name).click();
    await micOf(prompt).click();
    await expect(micOf(name)).toHaveAccessibleName('Dictate');
    await expect(micOf(prompt)).toHaveAccessibleName('Stop dictating');
    expect(await running(page)).toBe(1);

    await page.evaluate(() => {
      Object.defineProperty(document, 'hidden', { value: true, configurable: true });
      document.dispatchEvent(new Event('visibilitychange'));
    });
    await expect(micOf(prompt)).toHaveAccessibleName('Dictate');
    expect(await running(page)).toBe(0);

    await micOf(prompt).click();
    expect(await running(page)).toBe(1);
    await dialog.getByRole('button', { name: 'Close' }).click();
    await expect.poll(() => running(page)).toBe(0);
  });

  test('dictation and read-aloud stop each other', async ({ page }) => {
    await page.addInitScript(() => {
      Object.defineProperty(window, 'speechSynthesis', { value: { speak() {}, cancel() {}, resume() {}, getVoices: () => [] } });
    });
    await open(page, '#/p/1/manager');
    const box = page.getByRole('textbox', { name: 'Ask the Manager' });
    const reading = page.locator('.read-aloud', { hasText: 'Stop' });
    await page.locator('aside h2').first().selectText();
    await page.keyboard.press('Alt+O');
    await expect(reading).toBeVisible();
    await micOf(box).click();
    await expect(reading).toHaveCount(0);
    await expect(micOf(box)).toHaveAccessibleName('Stop dictating');
    await page.locator('aside h2').first().selectText();
    await page.keyboard.press('Alt+O');
    await expect(reading).toBeVisible();
    await expect(micOf(box)).toHaveAccessibleName('Dictate');
    expect(await running(page)).toBe(0);
  });

  test('says next to the box why it failed, and keeps the words', async ({ page }) => {
    for (const [hash, press, name] of [
      ['#/p/1/board', ['.fab'], 'Rough idea'],
      ['#/p/1/manager', ['aside button.open'], 'Message the Manager'],
    ] as const) {
      await open(page, hash, ...press);
      const box = page.getByRole('textbox', { name, exact: true });
      await box.fill('kept');
      for (const [error, why] of [
        ['not-allowed', 'The microphone is blocked. Allow it'],
        ['network', 'No connection to the speech service'],
      ]) {
        await micOf(box).click();
        await expect(page.getByRole('alert')).toHaveCount(0);
        await hush(page, error);
        await expect(page.getByRole('alert')).toContainText(why);
        await expect(page.getByRole('alert')).toBeInViewport({ ratio: 1 });
        await expect(micOf(box)).toHaveAccessibleName('Dictate');
        expect(await text(box)).toBe('kept');
      }
    }
  });
});

test('no mic in a browser without speech recognition', async ({ page }) => {
  await page.addInitScript(() => {
    for (const name of ['SpeechRecognition', 'webkitSpeechRecognition']) Reflect.deleteProperty(window, name);
  });
  await open(page, '#/p/1/manager');
  await expect(page.getByRole('textbox', { name: 'Ask the Manager' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Dictate' })).toHaveCount(0);
});

test.describe('on an iPhone', () => {
  test.use({ userAgent: devices['iPhone 15'].userAgent });
  test('no mic, although the browser offers speech recognition', async ({ page }) => {
    await fakeSpeech(page);
    await open(page, '#/p/1/manager');
    await expect(page.getByRole('textbox', { name: 'Ask the Manager' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Dictate' })).toHaveCount(0);
  });
});

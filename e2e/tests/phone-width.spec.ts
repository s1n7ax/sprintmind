import { expect, test, type Page } from '@playwright/test';

// No screen is wider than the phone, whatever agents and the user wrote: each
// one is opened on the app's mock data with a word wider than any phone in every
// text (?mock=long, web/src/lib/longText.ts), and some on the data as it is.
// Main screens, tabs, skills and conversations are found on the page, so a new
// one is checked without editing this file.

// A failure lists every box that is too wide; a trace of this many screens only costs time.
test.use({ trace: 'off' });

const WIDTHS = [360, 390];

/** Ticket states that show different things; every tab of each is opened. */
const TICKETS = [
  '#/p/1/t/101', // open questions, prototypes, links, images
  '#/p/1/t/102', // working: a live log
  '#/p/1/t/104', // backlog: still editable
  '#/p/1/t/107', // in review: a proof by test, a PR with checks
  '#/p/1/t/108', // failed: an older proof, a red PR
  '#/p/1/t/112', // won't do
  '#/p/1/t/114', // a job's planned wait with its handover note
  '#/p/2/t/206', // a round with an attached file
];

/** What opens each sheet: where, then the buttons to press. */
const SHEETS: [string, ...string[]][] = [
  ['#/p/1/board', '.fab'], // New ticket
  ['#/p/1/board', '.switcher'],
  ['#/p/1/board', '.switcher', 'dialog[open] button:text("Add project")'],
  ['#/p/1/board', '.switcher', 'dialog[open] button:text("New project")'],
  ['#/p/1/board', '.topbar .count'],
  ['#/p/1/board', '.bottomnav .dots'],
  ['#/p/1/schedules', 'button:text("New job")'],
  ['#/p/1/schedules', 'main .job button.name'],
  ['#/p/1/t/101/questions', 'button.summary'],
  ['#/p/1/t/104/requirement', 'button:text("Edit")'],
  ['#/p/1/t/104/requirement', 'button:text("Reschedule")'],
  ['#/p/1/t/104/requirement', 'button:text("Won\'t do")'],
  ['#/p/1/t/107/pr', 'button:text("Merge…")'],
  ['#/p/1/t/107/pr', 'button:text("Request changes…")'],
  ['#/settings/project/1', 'button:text("Add MCP server")'],
  ['#/settings/project/1', 'button:text("Review the change")'],
  ['#/settings/project/1', 'button:text("Delete project")'],
];

/** Waits until nothing is loading and no box has changed its size for three looks. */
async function settled(page: Page, where: string) {
  const still = await page.evaluate(async () => {
    await document.fonts.ready;
    const look = () => {
      const main = document.querySelector('main');
      if (!main?.children.length || /Loading|Reading the/.test(document.body.innerText)) return null;
      return [...document.querySelectorAll('main *, .topbar *, dialog[open] *, aside *')]
        .map((el) => el.getBoundingClientRect())
        .map((r) => `${Math.round(r.width)}x${Math.round(r.height)}`)
        .join();
    };
    let last: string | null = null;
    for (let same = 0, end = Date.now() + 10_000; Date.now() < end; ) {
      await new Promise((r) => setTimeout(r, 60));
      const now = look();
      same = now !== null && now === last ? same + 1 : 0;
      if (same === 3) return true;
      last = now;
    }
    return false;
  });
  expect(still, `${where} settles`).toBe(true);
}

/** What is wider than the phone on screen now: the page, the header, or a box that sticks out, is cut off or scrolls sideways. */
function tooWide(page: Page, width: number): Promise<string[]> {
  return page.evaluate((width) => {
    // innerWidth is no measure here: a phone zooms out to fit a page that is too wide.
    const wrong: string[] = [];
    const scroll = document.documentElement.scrollWidth;
    if (scroll !== width) wrong.push(`page is ${scroll}px`);
    const header = document.querySelector('.topbar')!.getBoundingClientRect().width;
    if (header !== width) wrong.push(`header is ${header}px`);

    for (const d of document.querySelectorAll('details')) d.open = true;
    /** Made to scroll sideways, or a text field, which scrolls by itself. */
    const scrolls = 'pre, table, .tabs, [role=tablist], .columns, nav.files, input, textarea, select, .cm-scroller';
    const name = (el: Element) => {
      const classes = [...el.classList].filter((c) => !c.startsWith('svelte-')).map((c) => `.${c}`);
      return `${el.tagName.toLowerCase()}${classes.join('')} "${el.textContent!.trim().slice(0, 30)}"`;
    };
    for (const el of document.querySelectorAll<HTMLElement>('body *')) {
      const r = el.getBoundingClientRect();
      const css = getComputedStyle(el);
      const parent = el.parentElement!;
      // A 1px box is text for screen readers only; a line shortened with "…" hides its end on purpose.
      if (r.width <= 1 || r.height <= 1 || getComputedStyle(parent).textOverflow === 'ellipsis') continue;
      if (!parent.closest(scrolls) && (r.left < -1 || r.right > width + 1)) wrong.push(`${name(el)} spans ${Math.round(r.left)} to ${Math.round(r.right)}`);
      // A column of the board scrolls into view whole, so its cards must fit it.
      const holds = css.overflowX !== 'visible' || parent.matches('.columns');
      if (holds && css.textOverflow !== 'ellipsis' && !el.matches(scrolls) && el.scrollWidth > el.clientWidth + 1)
        wrong.push(`${name(el)} holds ${el.scrollWidth}px in ${el.clientWidth}px`);
    }
    return wrong;
  }, width);
}

/** Opens screens one after the other and collects what is too wide on them. */
class Scan {
  readonly wrong: string[] = [];

  constructor(
    private page: Page,
    private mock: string,
  ) {}

  /** Goes to a screen; the app is loaded only once. */
  async open(hash: string) {
    await this.page.goto(`/?${this.mock}${hash}`);
    await settled(this.page, hash);
  }

  async openAll(hashes: string[]) {
    for (const hash of hashes) {
      await this.open(hash);
      await this.check(hash);
    }
  }

  /** Loads a screen anew, with nothing open on it, and presses buttons. */
  async press(hash: string, ...buttons: string[]) {
    await this.page.goto('about:blank');
    await this.open(hash);
    for (const b of buttons) await this.page.locator(b).first().click();
    const where = [hash, ...buttons].join(' → ');
    await settled(this.page, where);
    await this.check(where);
  }

  private async check(where: string) {
    for (const width of WIDTHS) {
      await this.page.setViewportSize({ width, height: 800 });
      await this.page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
      for (const w of await tooWide(this.page, width)) this.wrong.push(`${where} at ${width}px: ${w}`);
    }
  }

  /** The addresses that links on a screen lead to. */
  async links(hash: string, selector: string): Promise<string[]> {
    await this.open(hash);
    const hashes = await this.page.locator(selector).evaluateAll((els) => els.map((el) => (el as HTMLAnchorElement).hash));
    expect(hashes, selector).not.toEqual([]);
    return [...new Set(hashes)];
  }
}

function scan(title: string, mock: string, run: (s: Scan, page: Page) => Promise<void>) {
  test(`${title} fit a phone`, async ({ page }) => {
    const s = new Scan(page, mock);
    await run(s, page);
    expect(s.wrong).toEqual([]);
  });
}

const mainScreens = (s: Scan) => s.links('#/p/1/board', '.topnav a');
const settingsTabs = (s: Scan) => s.links('#/settings', '.settings .tabs a');

// The long words only add to what is on a screen, so a few screens are enough here.
scan('with ordinary data, the main screens, Settings and New ticket', 'mock', async (s) => {
  await s.openAll([...(await mainScreens(s)), ...(await settingsTabs(s))]);
  await s.press(...SHEETS[0]);
});

scan('with long words, the main screens and the Manager', 'mock=long', async (s, page) => {
  await s.openAll([...(await mainScreens(s)), '#/p/1/manager']);
  const conversations = await page.locator('aside button.open').count();
  expect(conversations).toBeGreaterThan(0);
  for (let i = 0; i < conversations; i++) await s.press('#/p/1/manager', `aside button.open >> nth=${i}`);
});

scan('with long words, every tab of every kind of ticket', 'mock=long', async (s) => {
  for (const t of TICKETS) await s.openAll(await s.links(t, 'nav[aria-label="Ticket sections"] a'));
});

scan('with long words, every Settings tab and the page of every skill', 'mock=long', async (s) => {
  await s.openAll([...(await settingsTabs(s)), ...(await s.links('#/settings/skills', '.skills .list a'))]);
});

scan('with long words, the sheets', 'mock=long', async (s) => {
  for (const sheet of SHEETS) await s.press(...sheet);
});

test('the long words are on the screen', async ({ page }) => {
  await page.goto('/?mock=long#/p/1/t/101/questions');
  // A question's title, an option's label and its description.
  for (const text of ['How', 'Snap', 'scroll-snap'])
    await expect(page.locator('.round').getByText(new RegExp(`${text}.* ?Averylongunbreakable_`)).first()).toBeVisible();
});

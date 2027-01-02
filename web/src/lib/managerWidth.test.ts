import { describe, expect, it } from 'vitest';
import { shownWidth, maxWidth } from './managerWidth';

describe('shownWidth', () => {
  it('leaves a width within the limits alone, in whole pixels', () => {
    expect(shownWidth(700, 1440)).toBe(700);
    expect(shownWidth(409.8, 1366)).toBe(410);
  });

  it('is 30% of the window between 340 and 440 px until the user chooses', () => {
    expect([900, 1280, 1440, 1920].map((w) => shownWidth(null, w))).toEqual([340, 384, 432, 440]);
  });

  it('keeps the panel at 320 px or more', () => {
    expect(shownWidth(100, 1440)).toBe(320);
    expect(shownWidth(-50, 1440)).toBe(320);
  });

  it('leaves the page at 560 px or more', () => {
    expect(shownWidth(2000, 1440)).toBe(880);
    expect(shownWidth(700, 1000)).toBe(440);
    expect(shownWidth(700, 900)).toBe(340);
  });
});

describe('maxWidth', () => {
  it('never falls below the least width of the panel', () => {
    expect(maxWidth(1440)).toBe(880);
    expect(maxWidth(600)).toBe(320);
  });
});

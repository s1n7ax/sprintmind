import { describe, expect, it } from 'vitest';
import { diskAmounts, diskPercent, load, missed, nearest, NO_SAMPLE, pct, segments, spoken, usedOf, withReading } from './system';

const GB = 1024 ** 3;

describe('server load readout', () => {
  it('colours amber from 75 % and red from 90 %', () => {
    expect(load(0)).toBe('ok');
    expect(load(74.9)).toBe('ok');
    expect(load(75)).toBe('warn');
    expect(load(89)).toBe('warn');
    expect(load(90)).toBe('high');
    expect(load(100)).toBe('high');
    expect(load(null)).toBe('ok');
  });

  it('shows a percentage, or a dash when unknown', () => {
    expect(pct(12)).toBe('12%');
    expect(pct(null)).toBe('–');
  });

  it('shows amounts in GB', () => {
    expect(usedOf(1.28 * GB, 2 * GB)).toBe('1.3 of 2 GB');
    expect(usedOf(16.2 * GB, 24.5 * GB)).toBe('16 of 25 GB');
    expect(usedOf(800 * GB, 1536 * GB)).toBe('800 GB of 1.5 TB');
    expect(usedOf(null, null)).toBe('');
    expect(usedOf(1, 0)).toBe('');
    expect(diskAmounts({ ...NO_SAMPLE, diskUsed: 16 * GB, diskTotal: 25 * GB })).toBe('16 of 25 GB, 9 GB free');
    expect(diskAmounts(NO_SAMPLE)).toBe('');
  });

  it('measures the disk by the share used, as a whole percentage', () => {
    expect(diskPercent({ ...NO_SAMPLE, diskUsed: 90, diskTotal: 100 })).toBe(90);
    // Shown as 75%, so it counts as 75 % for the colour too.
    expect(diskPercent({ ...NO_SAMPLE, diskUsed: 746, diskTotal: 1000 })).toBe(75);
    expect(diskPercent(NO_SAMPLE)).toBeNull();
  });

  it('says the three values, or unknown', () => {
    expect(spoken({ ...NO_SAMPLE, cpu: 0, ram: 64 })).toBe('CPU 0%, RAM 64%, disk unknown');
  });
});

describe('server load readings', () => {
  const at = (s: number, cpu: number | null = 1) => ({ ...NO_SAMPLE, at: 1_700_000_000_000 + s * 1000, cpu });

  it('adds a new reading and drops the ones over an hour old', () => {
    const h = [at(0), at(10), at(20)];
    expect(withReading(h, at(30))).toHaveLength(4);
    expect(withReading(h, at(3610)).map((x) => x.at)).toEqual([at(10).at, at(20).at, at(3610).at]);
    expect(withReading([], at(0))).toEqual([at(0)]);
  });

  it('replaces the newest reading when the disk was read again', () => {
    expect(withReading([at(0), at(10, 1)], at(10, 2))).toEqual([at(0), at(10, 2)]);
  });

  it('ignores an older reading and one without a time', () => {
    const h = [at(0), at(10)];
    expect(withReading(h, at(5))).toBe(h);
    expect(withReading(h, NO_SAMPLE)).toBe(h);
  });

  it('notices missing readings', () => {
    expect(missed([at(0)], at(10))).toBe(false);
    expect(missed([at(0)], at(0))).toBe(false);
    expect(missed([at(0)], at(20))).toBe(true);
    expect(missed([at(20)], at(10))).toBe(true); // the server's clock was set back
    expect(missed([], at(10))).toBe(false);
  });

  it('breaks the line at unreadable values and missing readings', () => {
    const p = (s: number, value: number | null) => ({ at: s * 1000, value });
    const got = segments([p(0, null), p(10, 1), p(20, 0), p(30, null), p(40, 3), p(90, 4), p(100, 5)]);
    expect(got.map((g) => g.map((x) => x.value))).toEqual([[1, 0], [3], [4, 5]]);
  });

  it('finds the reading closest to a time, unreadable ones included', () => {
    const p = [{ at: 0, value: 1 }, { at: 10, value: null }, { at: 20, value: 3 }];
    expect(nearest(p, -5)?.value).toBe(1);
    expect(nearest(p, 11)?.value).toBeNull();
    expect(nearest(p, 99)?.value).toBe(3);
    expect(nearest([], 1)).toBeUndefined();
  });
});

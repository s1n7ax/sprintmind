// The server load: its numbers in words, and the readings behind its graphs.

import type { SystemSample } from './types';

/** A sample with every value unreadable. */
export const NO_SAMPLE: SystemSample = { at: 0, cpu: null, ram: null, ramUsed: null, ramTotal: null, diskUsed: null, diskTotal: null };

/** Shown for a value that could not be read. */
export const DASH = '–';

/** How loaded a percentage is: amber from 75 %, red from 90 %. */
export type Load = 'ok' | 'warn' | 'high';

export function load(percent: number | null): Load {
  if (percent === null || !Number.isFinite(percent)) return 'ok';
  return percent >= 90 ? 'high' : percent >= 75 ? 'warn' : 'ok';
}

/** "12%", or a dash when unknown. */
export function pct(percent: number | null): string {
  return percent === null ? DASH : `${Math.round(percent)}%`;
}

/** The share of the disk in use, a whole percentage like the server's CPU and RAM; null when unknown. */
export function diskPercent(s: SystemSample): number | null {
  return s.diskUsed === null || s.diskTotal === null || s.diskTotal <= 0 ? null : Math.round((s.diskUsed / s.diskTotal) * 100);
}

const GB = 1024 ** 3;

/** Size in GB (1024³ bytes, as `df -h` counts), or TB from 1000 GB: whole numbers from 10, one decimal below. */
function size(bytes: number): { n: string; unit: 'GB' | 'TB' } {
  let v = bytes / GB;
  let unit: 'GB' | 'TB' = 'GB';
  if (v >= 1000) {
    v /= 1024;
    unit = 'TB';
  }
  return { n: v >= 10 ? String(Math.round(v)) : v.toFixed(1).replace(/\.0$/, ''), unit };
}

/** "16 of 25 GB" (or "800 GB of 1.5 TB"); empty when unknown. */
export function usedOf(used: number | null, total: number | null): string {
  if (used === null || total === null || total <= 0) return '';
  const u = size(used);
  const t = size(total);
  return u.unit === t.unit ? `${u.n} of ${t.n} ${t.unit}` : `${u.n} ${u.unit} of ${t.n} ${t.unit}`;
}

/** "16 of 25 GB, 9 GB free"; empty when unknown. */
export function diskAmounts(s: SystemSample): string {
  const amounts = usedOf(s.diskUsed, s.diskTotal);
  if (!amounts) return '';
  const free = size(s.diskTotal! - s.diskUsed!);
  return `${amounts}, ${free.n} ${free.unit} free`;
}

/** The three shares in words, for screen readers: "CPU 12%, RAM 64%, disk unknown". */
export function spoken(s: SystemSample): string {
  const say = (p: number | null) => (p === null ? 'unknown' : pct(p));
  return `CPU ${say(s.cpu)}, RAM ${say(s.ram)}, disk ${say(diskPercent(s))}`;
}

/** How far back the graphs go. */
export const SPAN_MS = 3600_000;

// Readings come every 10 s: two further apart than this have some missing between them.
const MISSED_MS = 15_000;

/** Whether readings are missing between the history and the reading that just came. */
export function missed(history: SystemSample[], s: SystemSample): boolean {
  const last = history.at(-1);
  return !!last && (s.at < last.at || s.at - last.at > MISSED_MS);
}

/** The history with a new reading, or with the newest one changed (a disk reading between ticks), and nothing older than SPAN_MS. */
export function withReading(history: SystemSample[], s: SystemSample): SystemSample[] {
  const last = history.at(-1);
  if (!s.at || (last && s.at < last.at)) return history;
  return [...history.filter((h) => h.at >= s.at - SPAN_MS && h.at < s.at), s];
}

/** One reading of one value; null when it could not be read. */
export interface Point {
  at: number;
  value: number | null;
}

/** The runs of points to join with a line: split where a value or readings are missing. */
export function segments(points: Point[]): { at: number; value: number }[][] {
  const out: { at: number; value: number }[][] = [];
  let prev: Point | undefined;
  for (const { at, value } of points) {
    if (value !== null) {
      if (!prev || prev.value === null || at - prev.at > MISSED_MS) out.push([]);
      out.at(-1)!.push({ at, value });
    }
    prev = { at, value };
  }
  return out;
}

/** The point closest in time to `at`. */
export function nearest(points: Point[], at: number): Point | undefined {
  let best: Point | undefined;
  for (const p of points) if (!best || Math.abs(p.at - at) < Math.abs(best.at - at)) best = p;
  return best;
}

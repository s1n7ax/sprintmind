<script lang="ts">
  import { load, nearest, pct, segments, SPAN_MS, type Point } from '../lib/system';

  /** One value of the server load: its number now, and its last hour as a line from 0% to 100%. Without points only the number shows. */
  let { label, now, amounts, points }: { label: string; now: number | null; amounts: string; points?: Point[] } = $props();

  const end = $derived(points?.at(-1)?.at ?? 0);
  const start = $derived(end - SPAN_MS);
  const x = (at: number) => ((at - start) / SPAN_MS) * 100;
  // A lone reading is a line of no length, which its round ends draw as a dot.
  const line = $derived(
    segments(points ?? [])
      .map((seg) => 'M' + (seg.length > 1 ? seg : [seg[0], seg[0]]).map((p) => `${x(p.at).toFixed(3)} ${100 - p.value}`).join('L'))
      .join(''),
  );

  /** When the reading the pointer picked was taken; the pick stays on it while the graph moves on. */
  let picked = $state<number | null>(null);
  const shown = $derived(points?.find((p) => p.at === picked));

  function pick(e: PointerEvent & { currentTarget: HTMLElement }) {
    const box = e.currentTarget.getBoundingClientRect();
    const at = start + ((e.clientX - box.left) / box.width) * SPAN_MS;
    picked = nearest(points ?? [], at)?.at ?? null;
  }

  const time = (at: number, second?: '2-digit') => new Date(at).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit', second });
</script>

<section aria-label={label}>
  <p class="now">
    <span class="k">{label}</span>
    <strong class={load(now)}>{pct(now)}</strong>
    <span class="amounts">{amounts}</span>
  </p>
  {#if points?.length}
    <div class="graph">
      <div class="scale" aria-hidden="true"><span>100%</span><span>50%</span><span>0%</span></div>
      <!-- A mouse leaving clears the reading; after a touch it stays, or a tap would show nothing. -->
      <div
        class="plot"
        role="img"
        aria-label="{label} over the last hour"
        onpointerdown={pick}
        onpointermove={pick}
        onpointerleave={(e) => e.pointerType === 'mouse' && (picked = null)}
      >
        <svg viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">
          <path class="grid" d="M0 0H100M0 50H100M0 100H100" />
          <path class="line" d={line} />
        </svg>
        {#if shown}
          <span class="cursor" style:left="{x(shown.at)}%"></span>
          {#if shown.value !== null}<span class="dot" style:left="{x(shown.at)}%" style:top="{100 - shown.value}%"></span>{/if}
          <!-- Shifted by its own share of the width, so it never leaves the graph; on the half the line is not in. -->
          <span class={['tip', { low: (shown.value ?? 0) > 50 }]} style:left="{x(shown.at)}%" style:translate="{-x(shown.at)}% 0">
            <strong>{pct(shown.value)}</strong> at {time(shown.at, '2-digit')}
          </span>
        {/if}
      </div>
      <div class="times" aria-hidden="true"><span>{time(start)}</span><span>{time(end)}</span></div>
    </div>
  {:else if points}
    <p class="muted">No readings yet.</p>
  {/if}
</section>

<style>
  section {
    display: grid;
    gap: 8px;
  }
  p {
    margin: 0;
  }
  .now {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 2px 8px;
    font-variant-numeric: tabular-nums;
  }
  .k {
    font-weight: 500;
  }
  .now strong {
    font-size: 1.25rem;
    font-weight: 600;
  }
  .now .warn {
    color: var(--attention-ink);
  }
  .now .high {
    color: var(--bad);
  }
  .amounts {
    color: var(--ink-2);
    font-size: 0.9rem;
  }
  .graph {
    display: grid;
    grid-template-columns: auto 1fr;
    gap: 4px 8px;
    font-size: 0.72rem;
    font-variant-numeric: tabular-nums;
    color: var(--ink-2);
  }
  .scale {
    display: flex;
    flex-direction: column;
    justify-content: space-between;
    text-align: right;
    /* Each label is centred on its line. */
    margin: -0.5lh 0;
  }
  .plot {
    position: relative;
    height: 88px;
    cursor: crosshair;
    /* Dragging along the graph reads it; dragging up or down still scrolls the panel. */
    touch-action: pan-y;
    user-select: none;
  }
  svg {
    display: block;
    width: 100%;
    height: 100%;
    overflow: visible;
  }
  path {
    fill: none;
    vector-effect: non-scaling-stroke;
  }
  .grid {
    stroke: var(--line);
  }
  .line {
    stroke: var(--primary);
    stroke-width: 2;
    stroke-linecap: round;
    stroke-linejoin: round;
  }
  .cursor,
  .dot,
  .tip {
    position: absolute;
    pointer-events: none;
  }
  .cursor {
    top: 0;
    bottom: 0;
    border-left: 1px solid var(--line-strong);
  }
  .dot {
    width: 8px;
    height: 8px;
    margin: -4px;
    border-radius: 50%;
    background: var(--primary);
    box-shadow: 0 0 0 2px var(--surface);
  }
  .tip {
    top: 4px;
    padding: 2px 8px;
    border-radius: var(--r-s);
    background: var(--ink);
    color: var(--bg);
    font-size: 0.8rem;
    white-space: nowrap;
  }
  .tip.low {
    top: auto;
    bottom: 4px;
  }
  .times {
    grid-column: 2;
    display: flex;
    justify-content: space-between;
  }
</style>

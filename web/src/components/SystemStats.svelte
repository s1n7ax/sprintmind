<script lang="ts">
  import { diskPercent, load, spoken } from '../lib/system';
  import type { SystemSample } from '../lib/types';
  import LoadDetail from './LoadDetail.svelte';
  import Sheet from './Sheet.svelte';

  /** The server load in the top bar: three bars that open the numbers and graphs. The label is over the bar on phones, beside it on wide screens. */
  let { sample }: { sample: SystemSample } = $props();
  let open = $state(false);

  const bars = $derived([
    { label: 'CPU', value: sample.cpu },
    { label: 'RAM', value: sample.ram },
    { label: 'Disk', value: diskPercent(sample) },
  ]);
</script>

<button class="stats" type="button" onclick={() => (open = true)} aria-haspopup="dialog" aria-label="Server load: {spoken(sample)}" title="Server load">
  {#each bars as b (b.label)}
    <span class="stat">
      <span class="k">{b.label}</span>
      <span class="bar"><span class="fill {load(b.value)}" style:width="{b.value ?? 0}%"></span></span>
    </span>
  {/each}
</button>

<Sheet bind:open title="Server load"><LoadDetail {sample} /></Sheet>

<style>
  .stats {
    display: flex;
    align-items: center;
    gap: 8px;
    flex: none;
    height: 40px;
    margin-left: auto;
    padding: 0 6px;
    border: 0;
    border-radius: var(--r-m);
    background: transparent;
    color: var(--ink-2);
    font: inherit;
    white-space: nowrap;
    cursor: pointer;
  }
  .stats:hover {
    background: var(--sunken);
  }
  /* Phones: a small label over each bar. */
  .stat {
    display: inline-flex;
    flex-direction: column;
    align-items: center;
    gap: 4px;
  }
  .k {
    font-size: 0.62rem;
    font-weight: 600;
    line-height: 1;
    letter-spacing: 0.03em;
    text-transform: uppercase;
  }
  .bar {
    width: 28px;
    height: 6px;
    border-radius: 3px;
    overflow: hidden;
    background: var(--line-strong);
  }
  .fill {
    display: block;
    height: 100%;
    background: var(--primary);
  }
  .fill.warn {
    background: var(--attention);
  }
  .fill.high {
    background: var(--bad);
  }
  @media (min-width: 900px) {
    .stats {
      gap: 12px;
    }
    .stat {
      flex-direction: row;
      gap: 6px;
    }
    .k {
      font-size: 0.75rem;
      font-weight: 500;
      letter-spacing: 0;
      text-transform: none;
    }
    .bar {
      width: 36px;
    }
  }
</style>

<script lang="ts">
  import { untrack } from 'svelte';
  import { api } from '../lib/api';
  import { errorText } from '../lib/format';
  import { diskAmounts, diskPercent, missed, usedOf, withReading } from '../lib/system';
  import type { SystemSample } from '../lib/types';
  import LoadGraph from './LoadGraph.svelte';

  /** The server load in numbers, with a graph of the last hour for each value. */
  let { sample }: { sample: SystemSample } = $props();

  let history = $state.raw<SystemSample[] | null>(null);
  let error = $state('');
  let loading = false;
  // The history must be loaded: at first, after a failure, and after readings
  // were missed (the phone slept, the connection dropped).
  let stale = true;

  async function load() {
    if (loading) return;
    loading = true;
    try {
      const past = await api.systemHistory();
      stale = false;
      history = withReading(past, sample); // the newest reading may have come meanwhile
      error = '';
    } catch (e) {
      error = errorText(e);
    } finally {
      loading = false;
    }
  }

  // Each new reading goes into the graphs, and is the moment to try a failed load again.
  $effect(() => {
    const s = sample;
    untrack(() => {
      if (history) {
        stale ||= missed(history, s);
        history = withReading(history, s);
      }
      if (stale) void load();
    });
  });

  const values = $derived([
    { label: 'CPU', now: sample.cpu, amounts: '', of: (s: SystemSample) => s.cpu },
    { label: 'RAM', now: sample.ram, amounts: usedOf(sample.ramUsed, sample.ramTotal), of: (s: SystemSample) => s.ram },
    { label: 'Disk', now: diskPercent(sample), amounts: diskAmounts(sample), of: diskPercent },
  ]);
</script>

{#if error}<p class="error" role="status">The graphs of the last hour could not be loaded: {error}</p>{/if}
{#each values as v (v.label)}
  <LoadGraph label={v.label} now={v.now} amounts={v.amounts} points={history?.map((s) => ({ at: s.at, value: v.of(s) }))} />
{/each}

<style>
  .error {
    margin: 0;
    color: var(--bad);
    font-size: 0.9rem;
  }
</style>

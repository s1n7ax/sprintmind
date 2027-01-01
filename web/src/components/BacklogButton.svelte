<script lang="ts">
  import { api } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import { canMoveToBacklog, canStartOver, startOverLoss } from '../lib/backlog';
  import type { Ticket, TicketDetail } from '../lib/types';
  import Icon from './Icon.svelte';
  import Sheet from './Sheet.svelte';

  // Move to backlog, and Start over on a ticket already there. The sheet asks
  // whether the work is kept; a ticket without work, or a job, moves at once.
  let { detail, disabled = false, onmoved }: { detail: TicketDetail; disabled?: boolean; onmoved: (t: Ticket) => void } = $props();

  let open = $state(false);
  let busy = $state(false);
  let startOver = $state(false);
  const moves = $derived(canMoveToBacklog(detail.ticket));
  const redoable = $derived(canStartOver(detail));
  const loss = $derived(startOverLoss(detail));

  function press() {
    if (!redoable) {
      send(false);
      return;
    }
    startOver = !moves;
    open = true;
  }

  async function send(over: boolean) {
    busy = true;
    const res = await app.attempt(() => api.moveToBacklog(detail.ticket.id, over), over ? 'Started over' : 'Moved to backlog');
    busy = false;
    open = false;
    if (res) onmoved(res);
  }
</script>

{#snippet option(over: boolean, label: string, desc: string)}
  <label class={['opt', { on: startOver === over }]}>
    <input type="radio" name="backlog-work" checked={startOver === over} onchange={() => (startOver = over)} />
    <span class="text">
      <span class="label">{label}</span>
      <span class="small muted">{desc}</span>
    </span>
  </label>
{/snippet}

{#if moves}
  <button class="btn" type="button" disabled={disabled || busy} onclick={press}><Icon name="backlog" size={16} /> Move to backlog</button>
{:else if redoable}
  <button class="btn danger" type="button" disabled={disabled || busy} onclick={press}><Icon name="retry" size={16} /> Start over</button>
{/if}

<Sheet bind:open title={moves ? 'Move to backlog' : 'Start over'}>
  {#if moves}
    <p>Nothing works on the ticket until you start it again. A run that is working is stopped.</p>
    <div class="options" role="radiogroup" aria-label="The ticket's work">
      {@render option(false, 'Keep the work', 'Start continues where the ticket is now.')}
      {@render option(true, 'Start over', 'Start reads the idea again from the beginning and asks new questions.')}
    </div>
  {:else}
    <p>The ticket stays in the backlog. Start then reads the idea again from the beginning and asks new questions.</p>
  {/if}
  {#if startOver}
    <div>
      <p class="lose-head">This throws away:</p>
      <ul class="lose">
        {#each loss as l (l)}<li>{l}</li>{/each}
      </ul>
      <p class="small muted">The title, idea, images, links and run log stay. You can edit the title and idea until you start the ticket again.</p>
    </div>
  {/if}
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (open = false)}>Cancel</button>
    <button class={['btn grow', startOver ? 'danger solid' : 'primary']} type="button" disabled={busy} onclick={() => send(startOver)}>
      {startOver ? 'Throw away and start over' : 'Move to backlog'}
    </button>
  {/snippet}
</Sheet>

<style>
  p {
    margin: 0;
  }
  .options {
    display: grid;
    gap: 8px;
  }
  .opt {
    display: flex;
    gap: 12px;
    align-items: flex-start;
    padding: 12px;
    border: 1px solid var(--line-strong);
    border-radius: var(--r-m);
    background: var(--raised);
    cursor: pointer;
  }
  .opt.on {
    border-color: var(--primary);
    background: color-mix(in srgb, var(--primary-soft) 55%, var(--raised));
    box-shadow: inset 0 0 0 1px var(--primary);
  }
  .opt input {
    width: 20px;
    height: 20px;
    margin: 1px 0 0;
    flex: none;
    accent-color: var(--primary);
  }
  .text {
    display: grid;
    gap: 2px;
  }
  .label,
  .lose-head {
    font-weight: 500;
  }
  .lose {
    margin: 4px 0 10px;
    padding-left: 20px;
    color: var(--danger, #c0392b);
  }
</style>

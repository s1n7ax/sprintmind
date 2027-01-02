<script lang="ts">
  import { isWaiting, newestVersion } from '../lib/manager';
  import { href } from '../lib/router.svelte';
  import type { Project, TicketDraft } from '../lib/types';

  // Where the Manager drafted a ticket, in the messages; the draft itself is in the draft list.
  let { project, draft, drafts, onopen }: { project: Project; draft: TicketDraft; drafts: TicketDraft[]; onopen: (id: number) => void } = $props();

  const newest = $derived(newestVersion(drafts, draft));
</script>

<p class="draft-line">
  <span class="muted">Draft:</span>
  {#if isWaiting(newest)}
    <button type="button" onclick={() => onopen(newest.id)}>{draft.title}</button>
  {:else}
    <span class="title">{draft.title}</span>
  {/if}
  {#if draft.replacedBy && !draft.ticketId}<span class="state">Redone</span>{/if}
  {#if newest.ticketId}
    <span class="state">Created <a href={href({ name: 'ticket', projectId: project.id, ticketId: newest.ticketId, tab: '' })}>#{newest.ticketId}</a></span>
  {/if}
</p>

<style>
  p {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
    min-height: 44px;
    margin: 0;
    padding: 0 12px;
    border-left: 3px solid var(--primary);
    border-radius: var(--r-m);
    background: var(--surface);
  }
  button,
  .title {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  button {
    min-height: 44px;
    padding: 0;
    border: 0;
    background: none;
    color: var(--primary);
    font: inherit;
    font-weight: 600;
    text-align: left;
    cursor: pointer;
  }
  .state {
    flex: none;
    font-size: 0.84rem;
    color: var(--ink-2);
  }
</style>

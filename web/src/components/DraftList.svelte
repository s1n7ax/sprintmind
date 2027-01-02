<script lang="ts">
  import { tick } from 'svelte';
  import type { Project, TicketDraft } from '../lib/types';
  import DraftCard from './DraftCard.svelte';
  import Icon from './Icon.svelte';

  // The open conversation's waiting drafts, pinned above the message box:
  // titles only, one of them expanded at a time.
  let { project, drafts, oncreate }: { project: Project; drafts: TicketDraft[]; oncreate: (d: TicketDraft, start: boolean) => Promise<void> } = $props();

  let folded = $state(false);
  let expanded = $state<number | null>(null);
  let list = $state<HTMLElement>();
  /** The drafts being created, by id: with Create & start (true) or Create (false). */
  let creating = $state<Record<number, boolean>>({});

  /** Expands a draft, also when the list is folded away, and moves to its title. */
  export async function open(id: number) {
    folded = false;
    expanded = id;
    await tick();
    const title = list?.querySelector<HTMLElement>(`#draft-${id}`);
    if (!list || !title) return;
    title.focus({ preventScroll: true });
    list.scrollTop += title.getBoundingClientRect().top - list.getBoundingClientRect().top;
  }

  function toggle(id: number) {
    if (expanded === id) expanded = null;
    else void open(id);
  }

  async function create(d: TicketDraft, start: boolean) {
    creating[d.id] = start;
    await oncreate(d, start);
    delete creating[d.id];
    // Failed: back up to its error, which a long idea has scrolled away.
    if (expanded === d.id && !folded) void open(d.id);
  }
</script>

<section aria-label="Ticket drafts">
  <button class="fold" type="button" aria-expanded={!folded} onclick={() => (folded = !folded)}>
    <span>Ticket drafts</span>
    <span class="badge primary">{drafts.length}</span>
    <span class={['chevron', { turned: folded }]}><Icon name="chevron" size={18} /></span>
  </button>
  {#if !folded}
    <ul bind:this={list}>
      {#each drafts as d (d.id)}
        <li>
          <button id="draft-{d.id}" class="title" type="button" aria-expanded={expanded === d.id} onclick={() => toggle(d.id)}>
            <span class="name">{d.title}</span>
            {#if d.error && expanded !== d.id}<span class="badge bad">failed</span>{/if}
            <span class={['chevron', { turned: expanded !== d.id }]}><Icon name="chevron" size={16} /></span>
          </button>
          {#if expanded === d.id}<DraftCard {project} draft={d} creating={creating[d.id]} oncreate={(start) => void create(d, start)} />{/if}
        </li>
      {/each}
    </ul>
  {/if}
</section>

<style>
  /* At most half of the conversation, and less when a phone's keyboard leaves no room: the message box stays on screen. */
  section {
    flex: 0 1 auto;
    min-height: 0;
    max-height: 50%;
    display: flex;
    flex-direction: column;
    margin: 0 16px;
    border: 1px solid var(--primary);
    border-radius: 14px;
    background: var(--surface);
    overflow: hidden;
  }
  button {
    display: flex;
    align-items: center;
    gap: 8px;
    width: 100%;
    min-height: 44px;
    padding: 6px 12px;
    border: 0;
    background: none;
    color: inherit;
    font: inherit;
    text-align: left;
    cursor: pointer;
  }
  button:focus-visible {
    outline-offset: -2px;
  }
  .fold {
    flex: none;
    font-size: 0.84rem;
    font-weight: 600;
    color: var(--ink-2);
  }
  .chevron {
    flex: none;
    display: flex;
    margin-left: auto;
  }
  .turned {
    transform: rotate(-90deg);
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    min-height: 0;
    overflow-y: auto;
    overscroll-behavior: contain;
  }
  li {
    border-top: 1px solid var(--line);
  }
  .title {
    font-size: 0.92rem;
  }
  .name {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .title[aria-expanded='true'] .name {
    font-weight: 600;
    white-space: normal;
    overflow-wrap: anywhere;
  }
</style>

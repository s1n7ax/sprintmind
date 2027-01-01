<script lang="ts">
  import { app } from '../lib/app.svelte';
  import { linkTickets } from '../lib/markdown';
  import { href } from '../lib/router.svelte';
  import { LINK_LABEL, STATUS_LABEL, type Project, type TicketDraft } from '../lib/types';
  import Markdown from './Markdown.svelte';

  let { project, draft, oncreate }: { project: Project; draft: TicketDraft; oncreate: (start: boolean) => Promise<void> } = $props();

  /** The button being created with: Create & start (true) or Create (false); null when idle. */
  let busy = $state<boolean | null>(null);

  /** The settings the Manager set that differ from the project's defaults. */
  const settings = $derived(
    [
      draft.agent && draft.agent !== project.agent ? (app.agent(draft.agent)?.label ?? draft.agent) : '',
      draft.model && draft.model !== project.model ? app.modelLabel(draft.agent || project.agent, draft.model) : '',
      draft.effort && draft.effort !== project.effort ? `effort ${draft.effort}` : '',
      draft.prototypes ? 'prototypes' : '',
    ].filter(Boolean),
  );

  const links = $derived(draft.links ?? []);
  /** Drafts this one depends on that are not tickets yet: they must be created first. */
  const first = $derived(links.filter((l) => l.kind === 'depends_on' && l.draftId));

  async function create(start: boolean) {
    busy = start;
    try {
      await oncreate(start);
    } finally {
      busy = null;
    }
  }
</script>

<article class="draft" aria-label="Ticket draft">
  <div class="idea"><Markdown src={linkTickets(draft.idea, project.id)} /></div>
  {#if settings.length}
    <div class="row wrap meta">
      {#each settings as s (s)}<span class="badge">{s}</span>{/each}
    </div>
  {/if}
  {#if links.length}
    <ul class="links" aria-label="Links">
      {#each links as l (`${l.kind}:${l.ticketId ?? ''}:${l.draftId ?? ''}`)}
        <li style:--lamp="var(--lamp-{l.status ?? 'backlog'})">
          <span class="kind">{LINK_LABEL[l.kind]}</span>
          {#if l.draftId}
            <span class="target"><span class="muted">draft:</span> {l.title}</span>
          {:else if l.deleted}
            <span class="target"><span class="ref">#{l.ticketId}</span> {l.title}</span>
            <span class="badge bad">deleted</span>
          {:else}
            <a class="target" href={href({ name: 'ticket', projectId: project.id, ticketId: l.ticketId!, tab: '' })}>
              <span class="ref">#{l.ticketId}</span> {l.title}
            </a>
            {#if l.status}<span class="badge status"><span class="lamp"></span>{STATUS_LABEL[l.status]}</span>{/if}
          {/if}
        </li>
      {/each}
    </ul>
  {/if}
  {#if draft.error}<p class="error">{draft.error}</p>{/if}
  {#if first.length}
    <p class="muted small" role="status">Create {first.map((l) => `“${l.title}”`).join(' and ')} first: this ticket depends on it.</p>
  {/if}
  <div class="row wrap actions">
    <button class="btn" type="button" disabled={busy !== null || first.length > 0} onclick={() => create(false)}>{busy === false ? 'Creating…' : 'Create'}</button>
    <button class="btn primary" type="button" disabled={busy !== null || first.length > 0} onclick={() => create(true)}
      >{busy === true ? 'Creating…' : 'Create & start'}</button
    >
  </div>
</article>

<style>
  .draft {
    padding: 0 12px;
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 6px;
    font-size: 0.92rem;
    overflow-wrap: anywhere;
  }
  .meta {
    gap: 6px;
  }
  .error {
    margin: 0;
    background: var(--bad-soft);
    color: var(--bad);
    padding: 6px 8px;
    border-radius: var(--r-s);
    font-size: 0.84rem;
  }
  .links {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 4px;
  }
  .links li {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 36px;
    padding: 0 8px;
    border-left: 3px solid var(--lamp);
    background: var(--raised);
    border-radius: var(--r-m);
    font-size: 0.86rem;
  }
  .kind {
    flex: none;
    color: var(--ink-2);
    font-weight: 600;
  }
  .target {
    flex: 1;
    min-width: 0;
    color: inherit;
    text-decoration: none;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .ref {
    font-weight: 600;
  }
  .status {
    gap: 6px;
  }
  .lamp {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: var(--lamp);
  }
  .badge.bad {
    color: var(--bad);
  }
  /* In view however long the idea is: it scrolls behind them. */
  .actions {
    position: sticky;
    bottom: 0;
    gap: 8px;
    padding: 8px 0;
    background: var(--surface);
  }
</style>

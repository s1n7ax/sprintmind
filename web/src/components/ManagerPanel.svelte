<script lang="ts">
  import { onMount } from 'svelte';
  import { api, subscribe } from '../lib/api';
  import { managerPanel } from '../lib/managerPanel.svelte';
  import { maxWidth, MIN_WIDTH, shownWidth } from '../lib/managerWidth';
  import type { Project, Ticket } from '../lib/types';
  import Conversation from './Conversation.svelte';
  import Icon from './Icon.svelte';
  import ManagerList from './ManagerList.svelte';

  // The Manager beside the page on a computer, or in a sheet over it on a
  // phone. ticketId is the ticket on screen, which messages carry.
  let { project, ticketId }: { project: Project; ticketId?: number } = $props();

  const shown = $derived(managerPanel.shown(project.id));

  let loaded = $state<Ticket | null>(null);
  // Not a ticket of this project, or gone: no message can be about it.
  let unknown = $state<number | null>(null);
  $effect(() => {
    const id = ticketId;
    const projectId = project.id;
    if (id === undefined) return;
    api.ticket(id).then(
      ({ ticket }) => {
        if (ticket.projectId === projectId) loaded = ticket;
        else unknown = id;
      },
      () => (unknown = id),
    );
  });
  onMount(() =>
    subscribe((ev) => {
      if (ev.type === 'ticket' && ev.ticketId === ticketId) loaded = ev.data;
    }),
  );
  // Known by its ID at once, so a message sent before its title loaded carries it too.
  const ticket = $derived(ticketId === undefined || ticketId === unknown ? null : loaded?.id === ticketId ? loaded : { id: ticketId });

  // How much of the page's bottom a phone's keyboard covers: it does not
  // resize the page, so the sheet has to move above it.
  let keyboard = $state(0);
  onMount(() => {
    const vv = window.visualViewport;
    if (!vv) return;
    const fit = () => {
      // Zoomed in, the smaller viewport says nothing about a keyboard.
      const covered = vv.scale > 1.01 ? 0 : document.documentElement.clientHeight - vv.height - vv.offsetTop;
      keyboard = Math.max(0, Math.round(covered));
    };
    vv.addEventListener('resize', fit);
    vv.addEventListener('scroll', fit);
    fit();
    return () => {
      vv.removeEventListener('resize', fit);
      vv.removeEventListener('scroll', fit);
    };
  });

  // The left edge, on a computer: dragged, moved with the arrow keys, or double-clicked for the default width.
  const STEP = 16;
  let windowWidth = $state(window.innerWidth);
  // Worked out like the CSS does, not measured: a measured width can lag behind a quick second key press.
  const width = $derived(shownWidth(managerPanel.width, windowWidth));
  /** Where the pointer took the edge, and the panel's width then. */
  let drag = $state.raw<{ x: number; width: number } | null>(null);

  // Before the panel renders, so its content never measures itself at the default width.
  $effect.pre(() => document.documentElement.style.setProperty('--manager-chosen', managerPanel.width === null ? null : `${managerPanel.width}px`));

  function resize(to: number) {
    const next = shownWidth(to, windowWidth);
    // Pushing against a limit changes nothing, so a small window does not overwrite a wider choice.
    if (next !== width) managerPanel.width = next;
  }
  function startDrag(e: PointerEvent & { currentTarget: HTMLElement }) {
    if (e.button || !e.isPrimary) return;
    e.currentTarget.setPointerCapture(e.pointerId);
    drag = { x: e.clientX, width };
  }
  function endDrag() {
    drag = null;
    managerPanel.saveWidth();
  }
  function onEdgeKey(e: KeyboardEvent) {
    if (e.altKey || e.ctrlKey || e.metaKey || (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight')) return;
    e.preventDefault();
    resize(width + (e.key === 'ArrowLeft' ? STEP : -STEP));
    managerPanel.saveWidth();
  }
  function resetWidth() {
    managerPanel.width = null;
    managerPanel.saveWidth();
  }

  const close = () => managerPanel.set(false);
</script>

<svelte:window bind:innerWidth={windowWidth} />

<div class="shade" aria-hidden="true" onclick={close}></div>
<aside id="manager-panel" class="manager-panel" style:--keyboard="{keyboard}px" aria-label="Manager">
  <!-- A separator that takes focus is a control, which the rules below do not know. -->
  <!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions -->
  <div
    class={['edge', { dragging: drag }]}
    role="separator"
    tabindex="0"
    title="Drag to resize, double-click to reset"
    aria-label="Resize the Manager"
    aria-orientation="vertical"
    aria-controls="manager-panel"
    aria-valuenow={width}
    aria-valuemin={MIN_WIDTH}
    aria-valuemax={maxWidth(windowWidth)}
    aria-valuetext="{width} pixels"
    onpointerdown={startDrag}
    onpointermove={(e) => drag && resize(drag.width + drag.x - e.clientX)}
    onlostpointercapture={endDrag}
    onkeydown={onEdgeKey}
    ondblclick={resetWidth}
  ></div>
  <header>
    <Icon name="chat" size={18} />
    <h2>Manager</h2>
    <button class="icon-btn" type="button" aria-label="Close the Manager" onclick={close}><Icon name="close" /></button>
  </header>
  {#key project.id}
    {#if shown.conversationId !== undefined || shown.conversationKey !== undefined}
      <!-- Known by its key for as long as it is shown, so getting an id does not remount it. -->
      {#key shown.conversationKey ?? shown.conversationId}<Conversation {project} {...shown} {ticket} />{/key}
    {:else}
      <ManagerList {project} {ticket} />
    {/if}
  {/key}
</aside>

<style>
  aside {
    position: fixed;
    z-index: 21;
    display: flex;
    flex-direction: column;
    background: var(--bg);
    /* Phones: a sheet over almost the whole screen; a strip of the page stays visible above it. */
    inset: 44px 0 var(--keyboard) 0;
    border-radius: var(--r-l) var(--r-l) 0 0;
    box-shadow: var(--shadow-sheet);
    animation: rise 0.2s ease-out;
  }
  .shade {
    position: fixed;
    inset: 0;
    z-index: 20;
    background: rgb(8 12 20 / 45%);
  }
  .edge {
    display: none;
  }
  header {
    flex: none;
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 4px 6px 4px 16px;
  }
  h2 {
    flex: 1;
  }
  @keyframes rise {
    from {
      transform: translateY(40%);
      opacity: 0.4;
    }
  }
  @keyframes slide {
    from {
      transform: translateX(30%);
      opacity: 0.4;
    }
  }
  /* The page under the sheet stays where it was. */
  @media (max-width: 899.98px) {
    :global(:root:has(.manager-panel)) {
      overflow: hidden;
    }
  }
  /* Computers: a full-height sidebar; the page makes room for it. The limits are those of lib/managerWidth.ts. */
  :global(:root:has(.manager-panel)) {
    --manager-w: clamp(320px, var(--manager-chosen, clamp(340px, 30vw, 440px)), 100vw - 560px);
  }
  @media (min-width: 900px) {
    .shade {
      display: none;
    }
    aside {
      inset: var(--topbar-h) 0 0 auto;
      width: var(--manager-w);
      z-index: 9;
      border-radius: 0;
      border-left: 1px solid var(--line);
      box-shadow: none;
      animation-name: slide;
    }
    .edge {
      display: block;
      position: absolute;
      inset: 0 auto 0 -5px;
      width: 9px;
      z-index: 1;
      cursor: col-resize;
      touch-action: none;
      user-select: none;
    }
    /* The line below shows the focus; forced colors still paint the outline. */
    .edge:focus-visible {
      outline-color: transparent;
    }
    .edge::after {
      content: '';
      position: absolute;
      inset: 0 3px;
    }
    .edge:hover::after,
    .edge:focus-visible::after,
    .edge.dragging::after {
      background: var(--primary);
    }
    /* The New ticket button follows the edge at once, not a moment later. */
    :global(:root:has(.manager-panel > .dragging) .fab) {
      transition: none;
    }
  }
</style>

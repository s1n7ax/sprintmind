<script lang="ts">
  // Puts a mic button inside a text box: a plain text field as the child, or
  // any other editor that is also passed as `box`. Where the browser has no
  // usable speech recognition, only the text box shows.
  import { onMount, type Snippet } from 'svelte';
  import type { TextBox } from '../lib/dictation';
  import dictation, { canDictate, dictating } from '../lib/dictation.svelte';
  import { nativeBox } from '../lib/nativeBox';
  import Icon from './Icon.svelte';

  let {
    value,
    box,
    messageAbove = false,
    children,
  }: {
    /** The text the page holds for the box; a change not made in the box turns the mic off. */
    value: string | undefined;
    box?: TextBox;
    /** Shows a failure above the box, for a box at the bottom of the screen. */
    messageAbove?: boolean;
    children: Snippet;
  } = $props();

  let inside = $state<HTMLDivElement>();
  let native = $state.raw<TextBox>();
  /** Whether the user ever put a cursor in the box. */
  let placed = false;

  const target = $derived.by((): TextBox | undefined => {
    const b = box ?? native;
    return b && { ...b, caret: () => (placed ? b.caret() : b.text().length) };
  });
  const on = $derived(target !== undefined && dictating.listening === target);
  const why = $derived(target && dictating.failed?.box === target ? dictating.failed.why : undefined);

  onMount(() => {
    const field = inside?.querySelector<HTMLTextAreaElement | HTMLInputElement>('textarea, input');
    if (field) native = nativeBox(field);
  });

  $effect(() => {
    const t = target;
    return () => t && dictation.leave(t);
  });
  $effect(() => {
    if (target) dictation.sync(target, value ?? '');
  });
</script>

<div class={['dictated', { above: messageAbove, mic: canDictate }]}>
  <div class="inside" bind:this={inside} onfocusin={(e) => (placed ||= !(e.target as Element).closest('.mic-btn'))}>
    {@render children()}
    {#if canDictate}
      <!-- The press keeps the focus where it is: the cursor stays, and a phone's keyboard does not open. -->
      <button
        class={['mic-btn', { on }]}
        type="button"
        aria-label={on ? 'Stop dictating' : 'Dictate'}
        title={on ? 'Stop dictating' : 'Dictate'}
        disabled={!target}
        onpointerdown={(e) => e.preventDefault()}
        onclick={() => (on ? dictation.stop() : target && dictation.start(target))}><Icon name={on ? 'stop' : 'mic'} size={18} /></button>
    {/if}
  </div>
  {#if why}<p class="why small" role="alert">{why}</p>{/if}
</div>

<style>
  .dictated {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 6px;
    min-width: 0;
  }
  .inside {
    position: relative;
    display: grid;
    grid-template-columns: minmax(0, 1fr);
  }
  /* The text keeps clear of the button. */
  .mic {
    --mic-room: 46px;
  }
  .mic :global(:is(textarea, input)) {
    padding-right: var(--mic-room);
  }
  .mic-btn {
    position: absolute;
    right: 2px;
    bottom: 2px;
    display: grid;
    place-items: center;
    width: 40px;
    height: 40px;
    padding: 0;
    border: 0;
    border-radius: 50%;
    background: transparent;
    color: var(--ink-2);
    cursor: pointer;
  }
  .mic-btn:disabled {
    opacity: 0.5;
    cursor: default;
  }
  .mic-btn.on {
    background: var(--bad);
    color: var(--raised);
    animation: listening 1.4s ease-out infinite;
  }
  .why {
    margin: 0;
    color: var(--bad);
    font-weight: 400;
  }
  .above .why {
    order: -1;
  }
  @keyframes listening {
    from {
      box-shadow: 0 0 0 0 color-mix(in srgb, var(--bad) 55%, transparent);
    }
    to {
      box-shadow: 0 0 0 9px transparent;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .mic-btn.on {
      animation: none;
    }
  }
</style>

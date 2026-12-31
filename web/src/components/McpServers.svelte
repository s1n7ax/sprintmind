<script lang="ts">
  import { onMount, tick } from 'svelte';
  import Chips from './Chips.svelte';
  import Icon from './Icon.svelte';
  import Sheet from './Sheet.svelte';
  import { api, ApiError } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import { errorText } from '../lib/format';
  import { href } from '../lib/router.svelte';
  import { approvalForm, kindLabel, MCP_KINDS, mcpFileStatus, mcpFileSummary, mcpForm, mcpInput, mcpStatus, mcpSummary, type McpForm, type SecretRow } from '../lib/mcp';
  import type { AddedMcpServer, McpFileEntry, McpFileServer, McpKind, McpServerList, Project, ProjectMcpList } from '../lib/types';

  // With a project: its own servers and those of its repository's .mcp.json. Without: the global ones.
  let { project }: { project?: Project } = $props();

  let list = $state<McpServerList | null>(null);
  let own = $state<ProjectMcpList | null>(null);
  let loadError = $state('');
  let open = $state(false);
  // The server being edited; null while adding a new one.
  let editing = $state<AddedMcpServer | null>(null);
  // The server of .mcp.json being approved, as the file has it.
  let approving = $state<McpFileEntry | null>(null);
  // What the file decides cannot be changed here.
  const fixed = $derived(!!approving || editing?.source === 'file');
  const kinds = $derived(fixed ? MCP_KINDS.filter((k) => k.value !== 'command') : MCP_KINDS);
  let form = $state<McpForm>(mcpForm());
  let busy = $state(false);
  // Why the last save was refused. The sheet is a modal dialog that covers the
  // app's toasts, so the reason is shown inside the sheet instead.
  let failed = $state('');
  let failedEl = $state<HTMLElement>();
  let signingIn = $state('');

  const redirectURL = `${location.origin}/api/mcp/oauth/callback`;
  const badgeClass = { ok: 'ok', warn: 'attention', bad: 'bad' } as const;

  async function load() {
    loadError = '';
    try {
      if (project) own = await api.projectMcpServers(project.id);
      else list = await api.mcpServers();
    } catch (e) {
      loadError = errorText(e);
    }
  }
  onMount(load);

  function openAdd() {
    editing = approving = null;
    form = mcpForm();
    failed = '';
    open = true;
  }

  function openEdit(s: AddedMcpServer) {
    editing = s;
    approving = null;
    form = mcpForm(s);
    failed = '';
    open = true;
  }

  function openApprove(e: McpFileEntry) {
    editing = null;
    approving = e;
    form = approvalForm(e);
    failed = '';
    open = true;
  }

  /** The file changed while its old version was on screen: show the one it has now. */
  async function showNewVersion(name: string, why: string) {
    await load();
    const now = own?.file.find((e) => e.name === name);
    if (now?.file && !now.file.reason && now.status !== 'approved') {
      openApprove(now);
      failed = why;
    } else {
      open = false;
      app.notify(why, 'error');
    }
  }

  async function save(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    failed = '';
    const input = mcpInput(form);
    const was = editing;
    const asked = approving;
    try {
      if (asked && project) await api.approveMcpServer(project.id, asked.name, asked.file!.hash, input);
      else if (was) await api.updateMcpServer(was.name, input, project?.id, was.source);
      else await api.addMcpServer(input, project?.id);
    } catch (err) {
      if (asked && err instanceof ApiError && err.status === 409) await showNewVersion(asked.name, errorText(err));
      else failed = errorText(err);
      // A long form may be scrolled away from the reason; bring it into view.
      await tick();
      failedEl?.scrollIntoView({ block: 'nearest' });
      return;
    } finally {
      busy = false;
    }
    if (asked) app.notify(`${asked.name} approved; ${input.kind === 'sign_in' ? 'runs get it once you signed in' : 'runs that start now get it'}`);
    else app.notify(was ? `${was.name} saved; runs that start now get the change` : `${input.name} added; runs that start now get it`);
    open = false;
    await load();
  }

  async function remove(s: AddedMcpServer) {
    const what = s.source === 'file' ? `Take back the approval of “${s.name}”` : `Remove the MCP server “${s.name}”`;
    if (!confirm(`${what}? Its saved secrets${project ? ' and its folder' : ''} are deleted. Runs already working keep it until they end.`)) return;
    const ok = await app.attempt(() => api.deleteMcpServer(s.name, project?.id, s.source), `${s.name} removed`);
    if (ok) await load();
  }

  async function signIn(s: AddedMcpServer) {
    signingIn = key(s);
    const res = await app.attempt(() => api.signInMcpServer(s.name, project?.id, s.source));
    signingIn = '';
    // The provider sends the browser back to Settings when the sign-in is done.
    if (res) location.assign(res.url);
  }

  // A server added in the app and one of the file may share a name.
  const key = (s: AddedMcpServer) => `${s.source ?? ''}/${s.name}`;

  function addRow(rows: SecretRow[]) {
    rows.push({ name: '', value: '', stored: false, replace: false });
  }

  function removeRow(rows: SecretRow[], i: number) {
    rows.splice(i, 1);
  }
</script>

{#snippet secretRows(rows: SecretRow[], what: string, namePlaceholder: string, valuePlaceholder: string)}
  <div class="secrets">
    {#each rows as row, i (i)}
      <div class="secret">
        {#if row.stored}
          <code class="grow">{row.name}</code>
          {#if row.replace}
            <input type="password" bind:value={row.value} autocomplete="off" placeholder="New value" aria-label="New value of {row.name}" />
          {:else}
            <span class="badge ok">set</span>
            <button class="btn small" type="button" onclick={() => (row.replace = true)}>Replace</button>
          {/if}
        {:else}
          <input type="text" bind:value={row.name} placeholder={namePlaceholder} autocomplete="off" autocapitalize="off" spellcheck="false" aria-label="{what} name" />
          <input type="password" bind:value={row.value} autocomplete="off" placeholder={valuePlaceholder} required={!!approving} aria-label="{row.name || what} value" />
        {/if}
        <button class="icon-btn" type="button" aria-label="Remove {row.name || what}" onclick={() => removeRow(rows, i)}><Icon name="trash" size={18} /></button>
      </div>
    {/each}
    <button class="btn small" type="button" onclick={() => addRow(rows)}><Icon name="plus" size={16} /> Add {what}</button>
  </div>
{/snippet}

{#snippet signInButton(s: AddedMcpServer)}
  {#if s.kind === 'sign_in'}
    <button class="btn small" type="button" disabled={signingIn === key(s)} onclick={() => signIn(s)}>
      {signingIn === key(s) ? 'Opening…' : s.signIn === 'signed_in' ? 'Sign in again' : 'Sign in'}
    </button>
  {/if}
{/snippet}

{#snippet ops(s: AddedMcpServer)}
  <div class="ops">
    <button class="icon-btn" type="button" aria-label="Edit {s.name}" onclick={() => openEdit(s)}><Icon name="settings" size={18} /></button>
    <button class="icon-btn" type="button" aria-label="Remove {s.name}" onclick={() => remove(s)}><Icon name="trash" size={18} /></button>
  </div>
{/snippet}

{#snippet addedServer(s: AddedMcpServer)}
  {@const st = mcpStatus(s)}
  <li>
    <div class="grow">
      <strong>{s.name}</strong>
      <span class={['badge', badgeClass[st.tone]]}>{st.label}</span>
      {#if s.browser}<span class="badge">Browser</span>{/if}
      <p class="muted small summary">{kindLabel(s.kind)} · <code>{mcpSummary(s)}</code></p>
      {#if own?.global.includes(s.name)}<p class="muted small">Used here instead of the global server of this name.</p>{/if}
      {#if s.signInError}<p class="small bad">{s.signInError}</p>{/if}
      {@render signInButton(s)}
    </div>
    {@render ops(s)}
  </li>
{/snippet}

{#snippet version(f: McpFileServer)}
  <p class="small summary"><code>{mcpFileSummary(f)}</code></p>
  {#if f.env.length}<p class="muted small">Environment values: {f.env.join(', ')}</p>{/if}
  {#if f.headers.length}<p class="muted small">Headers: {f.headers.join(', ')}</p>{/if}
{/snippet}

{#snippet fileServer(e: McpFileEntry)}
  {@const st = mcpFileStatus(e)}
  {@const a = e.approved}
  <li>
    <div class="grow">
      <strong>{e.name}</strong>
      <span class={['badge', badgeClass[st.tone]]}>{st.label}</span>
      {#if a && a.kind === 'sign_in' && e.status !== 'gone'}
        {@const login = mcpStatus(a)}
        <span class={['badge', badgeClass[login.tone]]}>{login.label}</span>
      {/if}
      {#if a?.browser}<span class="badge">Browser</span>{/if}
      {#if e.status === 'changed' && e.approvedFile && e.file}
        <p class="small label">Approved, what runs get</p>
        {@render version(e.approvedFile)}
        <p class="small label">In the file now</p>
        {@render version(e.file)}
      {:else}
        {@const f = e.file ?? e.approvedFile}
        {#if f}{@render version(f)}{/if}
      {/if}
      {#if e.file?.reason}<p class="small bad">The app cannot use {e.status === 'changed' ? 'the new version' : 'it'}: {e.file.reason}.</p>{/if}
      {#if e.status === 'gone'}<p class="small">No new run gets it, nor a global server of its name, until you remove it here or it comes back to the file.</p>{/if}
      {#if e.overridden}<p class="small">Runs get the server of this name added in the app, not this one.</p>{/if}
      {#if a?.signInError}<p class="small bad">{a.signInError}</p>{/if}
      <div class="row wrap">
        {#if (e.status === 'waiting' || e.status === 'changed') && !e.file?.reason}
          <button class="btn small primary" type="button" onclick={() => openApprove(e)}>{e.status === 'changed' ? 'Review the change' : 'Review and approve'}</button>
        {/if}
        {#if a && e.status !== 'gone'}{@render signInButton(a)}{/if}
      </div>
    </div>
    {#if a}{@render ops(a)}{/if}
  </li>
{/snippet}

<section class="panel">
  <h2>MCP servers</h2>
  {#if project}
    <p class="muted small">
      Only {project.name}'s runs and its Manager get these servers, next to the <a href={href({ name: 'settings', tab: 'runs' })}>global ones</a>{#if own?.global.length}{' '}({own.global.join(', ')}){/if}. One with the name of a
      global server is used instead of it. Saved keys and sign-ins stay in the app: runs never see them, and this screen never shows them again. A change applies to runs that start after it.
    </p>
  {:else}
    <p class="muted small">
      Every run in every project, and every project's Manager, gets these servers; a server for one project only is added on the <a href={href({ name: 'settings', tab: 'project' })}>Project tab</a>. Saved keys, headers, environment values and sign-ins stay in the app: runs reach the servers
      through the app and never see them, and this screen never shows them again. A change applies to runs that start after it.
    </p>
  {/if}
  {#if loadError}
    <p class="bad small">{loadError}</p>
    <button class="btn small" type="button" onclick={load}>Try again</button>
  {/if}
  {#if list || own}
    <ul class="servers">
      {#each list?.configured ?? [] as c (c.name)}
        <li>
          <div class="grow">
            <strong>{c.name}</strong>
            <span class="badge">Server config</span>
            {#if c.browser}<span class="badge">Browser</span>{/if}
            <p class="muted small">{kindLabel(c.kind)} · set in the NixOS module; change it there.</p>
          </div>
        </li>
      {/each}
      {#each (own ?? list)?.added ?? [] as s (s.name)}
        {@render addedServer(s)}
      {:else}
        <li class="muted small">No servers added yet.</li>
      {/each}
    </ul>
    <div class="row wrap">
      <button class="btn" type="button" onclick={openAdd}><Icon name="plus" size={18} /> Add MCP server</button>
    </div>
  {:else if !loadError}
    <p class="muted small">{project ? 'Reading the servers and the repository…' : 'Loading…'}</p>
  {/if}
  {#if project && own}
    <h3>From <code>.mcp.json</code> in the repository</h3>
    <p class="muted small">
      The app reads the file on {project.defaultBranch}. No run gets a server of it before you approve it here, and a changed one stays as you approved it until you approve the change. Values written in the file are not used.
    </p>
    {#if own.fileError}<p class="bad small" role="status">{own.fileError}</p>{/if}
    <ul class="servers">
      {#each own.file as e (e.name)}
        {@render fileServer(e)}
      {:else}
        <li class="muted small">The file {own.fileError ? 'gave no servers so far' : 'has no servers, or there is none'}.</li>
      {/each}
    </ul>
  {/if}
</section>

<Sheet bind:open title={approving ? `Approve ${approving.name}` : editing ? `Edit ${editing.name}` : 'Add MCP server'}>
  <form id="mcp-form" class="form" onsubmit={save}>
    {#if approving?.file}
      {#if approving.approvedFile}
        <div>
          <p class="small label">Approved, what runs get</p>
          {@render version(approving.approvedFile)}
        </div>
      {/if}
      <div>
        <p class="small label">In the file now</p>
        {@render version(approving.file)}
      </div>
      {#if approving.approved && !approving.keepsSecrets}
        <p class="small warn">The address changed, so the saved keys and sign-in do not go with it: enter them again.</p>
      {:else if approving.approved && form.env.some((r) => r.stored)}
        <p class="small warn">The saved values below are kept: the new command gets them.</p>
      {/if}
    {:else if editing?.source === 'file'}
      <p class="small summary"><code>{mcpSummary(editing)}</code></p>
      <p class="muted small">The file in the repository decides the command or the URL.</p>
    {:else}
      <label class="field">
        Name
        <input type="text" bind:value={form.name} disabled={!!editing} required placeholder="sentry" autocomplete="off" autocapitalize="off" spellcheck="false" />
        <span class="muted small">Lowercase letters, digits and dashes. Tools show up as mcp__{form.name || 'name'}__tool.{#if editing}{' '}To rename, remove it and add it again.{/if}</span>
      </label>
    {/if}
    {#if !fixed || form.kind !== 'command'}
      <Chips label="Kind" options={kinds} value={form.kind} onchange={(k: McpKind) => (form.kind = k)} />
    {/if}

    {#if form.kind === 'command'}
      {#if !fixed}
        <label class="field">
          Command
          <input type="text" bind:value={form.command} required placeholder="npx" autocomplete="off" autocapitalize="off" spellcheck="false" />
          <span class="muted small">Looked up on the sandbox PATH (Node’s npx and uv’s uvx are there). It may download its package when a run starts; the package cache is kept between runs.</span>
        </label>
        <label class="field">
          Arguments, one per line
          <textarea rows="3" bind:value={form.args} placeholder={'-y\n@sentry/mcp-server'} autocapitalize="off" spellcheck="false"></textarea>
        </label>
      {/if}
      <div class="field">
        Environment values
        {@render secretRows(form.env, 'environment value', 'API_KEY', 'Value')}
      </div>
      <p class="muted small">The app starts it for each run in a sandbox of its own: it has the network, but not the ticket’s files.</p>
    {:else if !fixed}
      <label class="field">
        URL
        <input type="url" bind:value={form.url} required placeholder="https://mcp.example.com/mcp" autocomplete="off" autocapitalize="off" spellcheck="false" />
      </label>
    {/if}

    {#if form.kind === 'remote'}
      <div class="field">
        Headers
        {@render secretRows(form.headers, 'header', 'Authorization', 'Bearer …')}
      </div>
    {/if}

    {#if form.kind === 'sign_in'}
      <p class="muted small">After {approving ? 'approving' : 'saving'}, tap Sign in. Most providers register the app on their own; for one that does not, register an OAuth client with the redirect URL <code>{redirectURL}</code> and enter it here.</p>
      <label class="field">
        Client ID (optional)
        <input type="text" bind:value={form.clientId} autocomplete="off" autocapitalize="off" spellcheck="false" />
      </label>
      {#if form.clientId.trim()}
        <div class="field">
          Client secret (optional)
          {#if form.clientSecretSet && form.clientSecret === 'keep'}
            <div class="secret">
              <span class="badge ok grow">set</span>
              <button class="btn small" type="button" onclick={() => (form.clientSecret = 'replace')}>Replace</button>
              <button class="btn small" type="button" onclick={() => (form.clientSecret = 'remove')}>Remove</button>
            </div>
          {:else if form.clientSecret === 'remove'}
            <p class="muted small">Removed when you save. <button class="btn small" type="button" onclick={() => (form.clientSecret = 'keep')}>Undo</button></p>
          {:else}
            <input type="password" bind:value={form.clientSecretValue} autocomplete="off" />
          {/if}
        </div>
      {/if}
      {#if editing}<p class="muted small">Changing {fixed ? '' : 'the URL or '}the client signs the server out.</p>{/if}
    {/if}

    <label class="toggle">
      <input type="checkbox" bind:checked={form.browser} />
      <span>Drives a browser. Only the run holding the browser (verify, jobs, prototypes) gets it.</span>
    </label>
  </form>
  {#if failed}<p class="bad small" role="alert" bind:this={failedEl}>{approving ? 'Not approved' : 'Not saved'}: {failed}</p>{/if}
  {#snippet footer()}
    <button class="btn" type="button" onclick={() => (open = false)}>Cancel</button>
    <button class="btn primary" type="submit" form="mcp-form" disabled={busy}>{busy ? 'Saving…' : approving ? 'Approve' : editing ? 'Save' : 'Add'}</button>
  {/snippet}
</Sheet>

<style>
  .servers {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 2px;
  }
  .servers > li {
    display: flex;
    align-items: flex-start;
    gap: 10px;
    padding: 8px 0;
    border-bottom: 1px solid var(--line);
  }
  .servers .badge {
    margin-left: 6px;
  }
  .summary code {
    word-break: break-all;
  }
  .bad {
    color: var(--bad);
  }
  .warn {
    color: var(--attention-ink);
  }
  .label {
    font-weight: 600;
    margin-top: 6px;
  }
  .ops {
    display: flex;
  }
  .ops .icon-btn {
    width: 36px;
  }
  .form {
    display: grid;
    gap: 14px;
  }
  .secrets {
    display: grid;
    gap: 8px;
    margin-top: 4px;
  }
  .secret {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .secret input {
    flex: 1;
    min-width: 0;
  }
  .secret .badge {
    justify-self: start;
    flex: none;
  }
  .toggle {
    display: flex;
    gap: 10px;
    align-items: flex-start;
  }
</style>

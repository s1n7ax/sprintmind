import { expect, test, type Page } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { mkdtempSync, writeFileSync } from 'node:fs';
import { createServer, type Server } from 'node:http';
import type { AddressInfo } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

// A project's own MCP servers in Settings: a browser sign-in that comes back
// to its project, and servers from .mcp.json that wait for an approval.
// Runs after smoke.spec.ts, whose first tests need a server without projects.

const token = 'e2e-login-token'; // written by start.sh
const headers = { 'X-Requested-With': 'sprintmind', Authorization: `Bearer ${token}` };

let provider: Server;
let url: string;

// An MCP server behind OAuth, with a consent page.
test.beforeAll(async () => {
  provider = createServer((req, res) => {
    const u = new URL(req.url!, url);
    const json = (body: unknown) => res.setHeader('Content-Type', 'application/json').end(JSON.stringify(body));
    if (u.pathname === '/mcp') res.writeHead(401, { 'WWW-Authenticate': `Bearer resource_metadata="${url}/.well-known/oauth-protected-resource/mcp"` }).end();
    else if (u.pathname === '/.well-known/oauth-protected-resource/mcp') json({ resource: `${url}/mcp`, authorization_servers: [url] });
    else if (u.pathname === '/.well-known/oauth-authorization-server')
      json({ issuer: url, authorization_endpoint: `${url}/authorize`, token_endpoint: `${url}/token`, response_types_supported: ['code'], code_challenge_methods_supported: ['S256'] });
    else if (u.pathname === '/token') json({ access_token: 'access-e2e-secret', token_type: 'Bearer', expires_in: 3600 });
    else if (u.pathname === '/authorize') {
      const back = `${u.searchParams.get('redirect_uri')}?code=c&state=${encodeURIComponent(u.searchParams.get('state')!)}`;
      res.setHeader('Content-Type', 'text/html').end(`<a href="${back.replaceAll('&', '&amp;')}">Allow</a>`);
    } else res.writeHead(404).end();
  });
  await new Promise<void>((done) => provider.listen(0, '127.0.0.1', done));
  url = `http://127.0.0.1:${(provider.address() as AddressInfo).port}`;
});
test.afterAll(() => void provider.close());

/** Commits content as .mcp.json to the default branch of e2e/tools. */
function pushFile(content: string) {
  const dir = mkdtempSync(join(tmpdir(), 'mcp-file-'));
  const git = (...args: string[]) => execFileSync('git', ['-C', dir, '-c', 'user.name=e2e', '-c', 'user.email=e2e@localhost', ...args]);
  git('clone', '-q', join(process.env.E2E_DIR!, 'repos/e2e/tools.git'), '.');
  writeFileSync(join(dir, '.mcp.json'), content);
  git('add', '.mcp.json');
  git('commit', '-qm', 'mcp file');
  git('push', '-q', 'origin', 'HEAD:main');
}

const row = (page: Page, name: string) => page.locator('.servers > li').filter({ has: page.locator('strong', { hasText: new RegExp(`^${name}$`) }) });

test("a project's own MCP servers", async ({ page, request, context }) => {
  const projects = (await (await request.get('/api/projects', { headers })).json()) as { id: number; name: string; repo: string }[];
  const add = async (repo: string) =>
    projects.find((p) => p.repo === repo) ?? ((await (await request.post('/api/projects', { headers, data: { repo, agent: 'fake' } })).json()) as { id: number; name: string });
  const project = await add('e2e/tools');
  const another = await add('e2e/demo');
  await page.goto(`/#/login?token=${token}`);
  await expect(page.locator('.pname')).not.toHaveText('Sprintmind');
  await page.goto(`/#/settings/project/${project.id}`);
  await expect(page.locator('.pname')).toHaveText(project.name);

  await test.step('signing in comes back to the project, though another one was opened meanwhile', async () => {
    await page.getByRole('button', { name: 'Add MCP server' }).click();
    const sheet = page.getByRole('dialog', { name: 'Add MCP server' });
    await sheet.getByLabel('Name', { exact: false }).first().fill('sprintmind');
    await sheet.getByText('Remote, browser sign-in').click();
    await sheet.getByLabel('URL').fill(`${url}/mcp`);
    await sheet.getByLabel('Client ID').fill('cid');
    await sheet.getByRole('button', { name: 'Add', exact: true }).click();
    await expect(sheet.getByRole('alert')).toContainText("the app's own MCP server");
    await sheet.getByLabel('Name', { exact: false }).first().fill('tracker');
    await sheet.getByRole('button', { name: 'Add', exact: true }).click();
    await expect(row(page, 'tracker')).toContainText('Needs sign-in');
    await row(page, 'tracker').getByRole('button', { name: 'Sign in' }).click();
    const allow = page.getByRole('link', { name: 'Allow' });
    await expect(allow).toBeVisible();
    const other = await context.newPage();
    await other.goto(`/#/p/${another.id}/board`);
    await expect(other.locator('.pname')).toHaveText(another.name);
    await other.close();
    await allow.click();
    await expect(page).toHaveURL(new RegExp(`#/settings/project/${project.id}$`));
    await expect(page.locator('.pname')).toHaveText(project.name);
    await expect(row(page, 'tracker')).toContainText('Signed in');
  });

  await test.step('a server in .mcp.json waits for the approval of what is on screen', async () => {
    const file = (server: unknown) => JSON.stringify({ mcpServers: { docs: server, old: { type: 'sse', url: 'https://old.example/sse' } } });
    const v1 = { command: 'npx', args: ['-y', 'docs@1'], env: { DOCS_KEY: 'written-in-the-file' } };
    pushFile(file(v1));
    await page.reload();
    await expect(row(page, 'docs')).toContainText('Waiting for approval');
    await expect(row(page, 'old')).toContainText('its transport is "sse"');
    await row(page, 'docs').getByRole('button', { name: 'Review and approve' }).click();
    const sheet = page.getByRole('dialog', { name: 'Approve docs' });
    await expect(sheet).toContainText('npx -y docs@1');

    // The file changes while the sheet is open.
    pushFile(file({ ...v1, args: ['-y', 'docs@2'] }));
    await sheet.getByLabel('DOCS_KEY value').fill('k1');
    await sheet.getByRole('button', { name: 'Approve' }).click();
    await expect(sheet.getByRole('alert')).toContainText('Not approved');
    await expect(sheet).toContainText('npx -y docs@2');
    await page.screenshot({ path: test.info().outputPath('approve.png') });
    await sheet.getByLabel('DOCS_KEY value').fill('k1');
    await sheet.getByRole('button', { name: 'Approve' }).click();
    await expect(row(page, 'docs')).toContainText('Approved');

    // Only the arguments change: the saved value is kept, and the sheet says so.
    pushFile(file({ ...v1, args: ['-y', 'docs@3'] }));
    await page.reload();
    await expect(row(page, 'docs')).toContainText('Changed in the file');
    await row(page, 'docs').getByRole('button', { name: 'Review the change' }).click();
    await expect(sheet).toContainText('npx -y docs@2');
    await expect(sheet).toContainText('npx -y docs@3');
    await expect(sheet).toContainText('the new command gets them');
    await page.screenshot({ path: test.info().outputPath('kept.png') });
    await sheet.getByRole('button', { name: 'Approve' }).click();
    await expect(row(page, 'docs')).toContainText('Approved');
    await expect(row(page, 'docs')).not.toContainText('docs@2');

    // Then only the header names, at the same URL.
    const http = { type: 'http', url: 'https://docs.example/mcp', headers: { Authorization: 'x' } };
    pushFile(JSON.stringify({ mcpServers: { api: http } }));
    await page.reload();
    await row(page, 'api').getByRole('button', { name: 'Review and approve' }).click();
    const api = page.getByRole('dialog', { name: 'Approve api' });
    await api.getByLabel('Authorization value').fill('k1');
    await api.getByRole('button', { name: 'Approve' }).click();
    await expect(row(page, 'api')).toContainText('Approved');
    pushFile(JSON.stringify({ mcpServers: { api: { ...http, headers: { Authorization: 'x', 'X-Team': 'x' } } } }));
    await page.reload();
    await row(page, 'api').getByRole('button', { name: 'Review the change' }).click();
    await api.getByLabel('X-Team value').fill('k1');
    await api.getByRole('button', { name: 'Approve' }).click();
    await expect(row(page, 'api')).not.toContainText('Changed in the file');
    page.once('dialog', (d) => void d.accept());
    await row(page, 'api').getByRole('button', { name: 'Remove api' }).click();
    await expect(row(page, 'api')).toContainText('Waiting for approval');

    pushFile(file(http));
    await page.reload();
    await expect(row(page, 'docs')).toContainText('Changed in the file');
    await expect(row(page, 'docs')).toContainText('npx -y docs@3');
    await expect(row(page, 'docs')).toContainText('https://docs.example/mcp');
    await page.screenshot({ path: test.info().outputPath('list.png'), fullPage: true });
    await row(page, 'docs').getByRole('button', { name: 'Review the change' }).click();
    await expect(sheet).toContainText('enter them again');
    await page.screenshot({ path: test.info().outputPath('changed.png') });
    await page.getByRole('button', { name: 'Cancel' }).click();

    pushFile('{');
    await page.reload();
    await expect(page.getByText(/not valid JSON/)).toBeVisible();
    const body = await (await request.get(`/api/projects/${project.id}/mcp/servers`, { headers })).text();
    expect(body).not.toMatch(/written-in-the-file|access-e2e-secret|k1/);
  });

  await test.step('deleting the project says how many servers go with it', async () => {
    await page.getByRole('button', { name: 'Delete project' }).click();
    const sheet = page.getByRole('dialog', { name: `Delete ${project.name}?` });
    await expect(sheet).toContainText('2 MCP servers of its own');
    await sheet.getByRole('textbox').fill(project.name);
    await sheet.getByRole('button', { name: 'Delete project' }).click();
    await expect(page.locator('.pname')).not.toHaveText(project.name);
    expect((await request.get(`/api/projects/${project.id}/mcp/servers`, { headers })).status()).toBe(404);
  });
});

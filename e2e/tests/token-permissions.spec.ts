import { expect, test, type APIRequestContext } from '@playwright/test';

// A private repository with a fine-grained token: GitHub refuses the check
// runs, so the app reads CI from GitHub Actions and the commit statuses.
// Runs after smoke.spec.ts, whose first tests need a server without projects.

const GH = 'http://127.0.0.1:17800';
const token = 'e2e-login-token'; // written by start.sh
const headers = { 'X-Requested-With': 'sprintmind', Authorization: `Bearer ${token}` };
const note = /Checks from services other than GitHub Actions cannot be seen/;

async function setCI(request: APIRequestContext, conclusion: string, deny: string[]) {
  expect((await request.post(`${GH}/_control/ci`, { data: { repo: 'e2e/demo', conclusion, deny } })).ok()).toBeTruthy();
}

test('a ticket passes CI with a token that cannot read check runs', async ({ page, request }) => {
  await setCI(request, 'pending', ['checks', 'actions']);
  const projects = (await (await request.get('/api/projects', { headers })).json()) as { id: number; repo: string }[];
  const project = projects.find((p) => p.repo === 'e2e/demo') ?? (await (await request.post('/api/projects', { headers, data: { repo: 'e2e/demo', agent: 'fake' } })).json());
  const { id } = await (await request.post(`/api/projects/${project.id}/tickets`, { headers, data: { idea: 'Read CI from Actions', agent: 'fake' } })).json();
  const ticket = async () => (await (await request.get(`/api/tickets/${id}`, { headers })).json()).ticket;
  const answer = async (n: number, answers: Record<string, string>) => {
    await expect.poll(async () => (await (await request.get(`/api/tickets/${id}`, { headers })).json()).rounds?.length ?? 0, { timeout: 30_000 }).toBe(n);
    for (const [q, option] of Object.entries(answers)) {
      expect((await request.put(`/api/tickets/${id}/rounds/${n}/answers/${q}`, { headers, data: { optionIds: [option] } })).ok()).toBeTruthy();
    }
    expect((await request.post(`/api/tickets/${id}/rounds/${n}/submit`, { headers })).ok()).toBeTruthy();
  };
  expect((await request.post(`/api/tickets/${id}/start`, { headers })).ok()).toBeTruthy();
  await answer(1, { where: 'readme', tone: 'casual' });
  await answer(2, { ok: 'yes' });

  // Actions is refused too: the ticket waits and names the token and the permission.
  await expect.poll(async () => (await ticket()).statusNote, { timeout: 45_000 }).toMatch(/githubTokenFile.* lacks the permission Actions: read/);
  expect(await ticket()).toMatchObject({ status: 'waiting', stage: 'ci' });

  // Granted, the running job keeps it waiting, and the PR shows the note.
  await setCI(request, 'pending', ['checks']);
  await expect.poll(async () => (await ticket()).statusNote).toBe('waiting for CI');
  await page.goto(`/#/login?token=${token}`);
  await page.goto(`/#/p/${project.id}/t/${id}/pr`);
  await expect(page.getByText(note)).toBeVisible();

  // A failed job goes to fix with its log; then a green one to verify and review.
  await setCI(request, 'failure', ['checks']);
  await expect.poll(async () => (await ticket()).fixRounds).toBe(1);
  await setCI(request, 'success', ['checks']);
  await expect.poll(async () => (await ticket()).status, { timeout: 45_000 }).toBe('in_review');

  // With check runs readable, there is no note.
  await setCI(request, 'success', []);
  await page.reload();
  await expect(page.getByRole('link', { name: 'ci', exact: true })).toBeVisible();
  await expect(page.getByText(note)).toHaveCount(0);
});

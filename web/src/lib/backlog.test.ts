import { describe, expect, it } from 'vitest';
import { canMoveToBacklog, canStartOver, startOverLoss } from './backlog';
import { STATUSES, type Round, type Run, type Ticket, type TicketDetail } from './types';

const run = (id: number, extra: Partial<Run> = {}): Run =>
  ({ id, ticketId: 1, stage: 'build', agent: 'claude', model: '', effort: '', status: 'succeeded', costUsd: 0, startedAt: '2026-12-01T00:00:00Z', createdAt: '2026-12-01T00:00:00Z', ...extra });

const detail = (ticket: Partial<Ticket> = {}, extra: Partial<TicketDetail> = {}): TicketDetail => ({
  ticket: { id: 1, projectId: 1, kind: 'ticket', title: 't', idea: 'i', status: 'in_review', stage: 'verify', ...ticket } as Ticket,
  rounds: [],
  runs: [run(3)],
  prototypes: [],
  links: [],
  images: [],
  changeRequests: [],
  editable: false,
  ...extra,
});

describe('canMoveToBacklog', () => {
  it('allows every status but Backlog and Done', () => {
    const allowed = STATUSES.filter((status) => canMoveToBacklog(detail({ status }).ticket));
    expect(allowed).toEqual(['needs_input', 'ready', 'working', 'waiting', 'in_review', 'failed']);
  });
});

describe('canStartOver', () => {
  it('needs a run that started since the last start over', () => {
    expect(canStartOver(detail())).toBe(true);
    expect(canStartOver(detail({ status: 'backlog' }))).toBe(true);
    expect(canStartOver(detail({}, { runs: [] }))).toBe(false);
    expect(canStartOver(detail({}, { runs: [run(3, { status: 'failed', startedAt: undefined })] }))).toBe(false);
    expect(canStartOver(detail({ freshAfterRun: 3 }))).toBe(false);
    expect(canStartOver(detail({ freshAfterRun: 3 }, { runs: [run(3), run(4)] }))).toBe(true);
  });

  it('refuses jobs and tickets in Done', () => {
    expect(canStartOver(detail({ kind: 'job' }))).toBe(false);
    expect(canStartOver(detail({ status: 'done' }))).toBe(false);
  });
});

describe('startOverLoss', () => {
  it('names all the work there is', () => {
    const d = detail(
      { requirement: 'r', decisions: 'd', pr: 12, plannedWait: {} as Ticket['plannedWait'] },
      {
        rounds: [{ n: 1 }, { n: 2 }] as Round[],
        runs: [run(3), run(4, { status: 'running', stage: 'fix' })],
        prototypes: [{ name: 'a' }] as TicketDetail['prototypes'],
        proof: {} as TicketDetail['proof'],
        changeRequests: [{ n: 1 }] as TicketDetail['changeRequests'],
      },
    );
    expect(startOverLoss(d)).toEqual([
      'The fix run that is working now (it is stopped)',
      'All 2 question rounds and their answers',
      'The requirement',
      'The design decisions',
      'The prototypes and their preview',
      'The proof',
      'The change requests',
      'The handover note',
      'The code written so far',
      'PR #12: it is closed without merging, and the ticket later opens a new one',
    ]);
  });

  it('leaves out what the ticket does not have', () => {
    expect(startOverLoss(detail())).toEqual(['The code written so far']);
  });
});

import type { Run, Ticket, TicketDetail } from './types';

/** Returns the ticket's runs since it last started over: all of them on a ticket that never did. */
export function currentRuns(d: TicketDetail): Run[] {
  return d.runs.filter((r) => r.id > (d.ticket.freshAfterRun ?? 0));
}

/** Reports whether the ticket can go back to the backlog: any that is not there yet, and not done. */
export function canMoveToBacklog(t: Ticket): boolean {
  return t.status !== 'backlog' && t.status !== 'done';
}

/** Reports whether the ticket can start over: a run has started on it since its last beginning. A job has only its prompt, so it never can. */
export function canStartOver(d: TicketDetail): boolean {
  // A run refused before it began (failed, without a start time) made nothing.
  return d.ticket.kind === 'ticket' && d.ticket.status !== 'done' && currentRuns(d).some((r) => r.startedAt || r.status !== 'failed');
}

/** Lists, in the user's words, what starting the ticket over throws away. */
export function startOverLoss(d: TicketDetail): string[] {
  const t = d.ticket;
  const out: string[] = [];
  const live = d.runs.find((r) => ['queued', 'running', 'paused'].includes(r.status));
  if (live) out.push(`The ${live.stage} run that is working now (it is stopped)`);
  if (d.rounds.length === 1) out.push('The question round and its answers');
  else if (d.rounds.length) out.push(`All ${d.rounds.length} question rounds and their answers`);
  if (t.requirement) out.push('The requirement');
  if (t.decisions) out.push('The design decisions');
  if (d.prototypes.length) out.push('The prototypes and their preview');
  if (d.proof) out.push('The proof');
  if (d.changeRequests.length) out.push('The change requests');
  if (t.plannedWait) out.push('The handover note');
  out.push('The code written so far');
  if (t.pr) out.push(`PR #${t.pr}: it is closed without merging, and the ticket later opens a new one`);
  return out;
}

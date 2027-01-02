# A ticket can start over at any time, on a new branch

When the user moves a ticket back to Backlog, they can have it start over from its idea, also once its build has started or its pull request is in review. ADR 0011 still holds for a rewind: changing one round's answers ends when the build starts. Starting over is the way out after that, because it reuses nothing: every round, the requirement, the decisions, the proof, the change requests and the ticket clone go, and an open pull request is closed without merging.

The ticket keeps its issue but gets a new goal branch. The app never force-pushes, so new work cannot replace the old commits on the old branch, and a ticket clone made while that branch is on GitHub would start from the old code. The old branch stays on GitHub, as it does when a ticket is deleted, so the closed pull request can still be read and reopened by hand.

## Considered Options

- Start over only until the build starts, like a rewind. Rejected by the user: a wrong direction often shows only once the code is there.
- Always keep the work. Rejected by the user: they choose each time.
- Force-push or delete the old branch. Rejected: it would destroy the only copy of the given-up code, and the app would need a way to rewrite branches, which it does not have on purpose.

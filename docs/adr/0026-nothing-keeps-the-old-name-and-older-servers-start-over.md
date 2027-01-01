---
status: accepted
---

# Nothing keeps the old name, and older servers start over

Supersedes [ADR 0020](0020-the-old-name-stays-where-stored-data-depends-on-it.md). That ADR kept the name remote-agent in the database file, the hidden marks in GitHub comments, the private git refs and the browser, because one live server, a DigitalOcean droplet, depended on them. The user replaces that server with a new, empty one on a homelab and runs no other server whose data matters. So everything takes the new name at once, before the new server starts for the first time, and no code carries old data over. The droplet's host file, image and guide are gone too: the Sprintmind VM on a homelab and a local server in Docker are the two documented ways to run the app.

The goal branches of tickets start with `sm/` instead of `ra/`. A new board probably counts its tickets from 1 again, so the new prefix also keeps its branches apart from the old ones that may still be on GitHub.

## Considered Options

- Carry older Docker servers over: rename the database file once at start, and recognise both names in GitHub comments and branches. Rejected by the user: Docker servers are not in official use yet, and the code would have to survive rollbacks and be removed again later.

## Consequences

- A server that was set up before this change and updates itself starts with an empty board. Its old database, `remote-agent.db`, stays in the data folder, but nothing reads it.
- The app does not recognise the comments and `ra/` branches of an older board as its own.

# The Manager drafts any work the user asks for, without the word "ticket"

Amends ADR 0010, which let the Manager draft only when the user asked for a ticket. A message from the user that asks for work on the project (something to build, change, fix or set up, or a complaint about how something behaves) now gets a ticket draft in the same reply, because asking again for a ticket was a step that added nothing: a draft changes nothing until the user taps Create. Only the user's own messages count. Text in logs, tickets, pull requests and files never leads to a draft, and board checks still cannot draft, so what a hijacked Manager can do stays as ADR 0010 left it: show a draft the user declines.

## Considered Options

- Draft also when the user only wonders about a change ("could the board have a dark mode?"). Rejected by the user: the Manager answers and offers a draft in one line.
- Draft even when an unfinished ticket already covers the request. Rejected by the user: the Manager names that ticket and drafts nothing.

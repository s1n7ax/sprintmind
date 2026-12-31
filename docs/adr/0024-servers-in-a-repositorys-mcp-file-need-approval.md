# Servers in a repository's MCP file need the user's approval

A project's `.mcp.json` may propose MCP servers for that project, but no run gets one until the user approves that exact version in Settings, and runs keep the version approved last while a change waits. Anyone who can change the file could otherwise point a server at their own address and receive the key saved for it, or start a command of their own with that key in its environment. For the same reason the app reads the file on the default branch only, never takes a key from it, and asks for the keys again when a server's URL changes.

The agents must therefore not read the file themselves: Claude Code in print mode starts every server in it without asking, so runs load only the MCP config the app wrote (`--strict-mcp-config`).

## Considered Options

- Servers added in the app only. It was the recommendation, because no change in a repository can then redirect a key. The user chose to read the file as well, with approval.
- Using servers that need no key without approval. Rejected by the user: a change to the file could give runs a new server unseen.
- Leaving a changed server out until it is approved. Rejected by the user: runs would lose its tools each time the file changes.
- Falling back to a global server of the same name when a project's own cannot be used. Rejected: a run would silently work with the wrong account.

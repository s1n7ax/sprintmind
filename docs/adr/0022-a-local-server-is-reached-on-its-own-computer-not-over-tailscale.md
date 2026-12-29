# A local server is reached on its own computer, not over Tailscale

[ADR 0006](0006-tailscale-only.md) makes Tailscale the only way in, because a cloud server has a public address and its user is always somewhere else. A local server runs in Docker on the computer its user sits at, for work where Tailscale is not wanted. So it has no Tailscale: Docker publishes the app on that computer's own `localhost` and nowhere else, and the local network can reach it only when the user switches phone access on.

The rest of ADR 0006 stays. Every call still needs the session or the login token, because the agents run next to the app, and the app is never reachable from the public internet. Cloud servers keep Tailscale.

## Considered Options

- **Tailscale in the container too.** It would keep one way in for every server and give phones HTTPS for free, but the user ruled it out for work.
- **Open to the local network from the start.** Rejected: an office network has other people on it, and the app holds the keys to the company's code.

## Consequences

Away from the local network, a local server cannot be reached at all, so questions wait until the user is back. A phone must once install and trust the certificate the local server makes for itself.

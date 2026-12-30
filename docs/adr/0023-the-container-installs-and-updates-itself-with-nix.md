# The container installs and updates itself with Nix

A local server is one `compose.yaml`. Its container starts from the plain `nixos/nix` image, builds the app and every tool from this repository's flake into a volume, and later replaces them the same way: it switches a Nix profile, checks the app's health and goes back to the previous version when that fails. So a local server gets the same tools, the same updates and the same rollback as a NixOS server, and nothing has to be published for it.

Agents keep their own bubblewrap sandbox inside the container ([ADR 0003](0003-bubblewrap-per-run.md)), because the container also holds the app's database and tokens. Docker's default confinement forbids what bubblewrap needs, so the container runs with `seccomp`, `apparmor` and `systempaths` unconfined. It gets no extra capability but the one of [ADR 0024](0024-the-app-starts-under-ubuntus-podman-profile.md), it is not privileged, and the app and its agents run in it as an ordinary user without capabilities.

## Considered Options

- **A published image, replaced by an updater.** The usual way, and a faster first start. But only something that controls Docker can replace a container, and on a work computer that means control over every other container there.
- **Only the container around the agents, with Docker's defaults.** Rejected: an agent could read the GitHub tokens and merge.
- **`privileged: true`.** Rejected: it gives far more than bubblewrap needs.

## Consequences

The first start takes a while, because the app is built on the user's computer. `compose.yaml` itself does not update; it is kept small for that reason. An agent that breaks out of bubblewrap meets a weaker wall in the container than Docker's default one; on a Mac, Docker's own virtual machine is still around it.

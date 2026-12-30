# The app starts under Ubuntu's Podman profile where Ubuntu blocks its sandbox

Ubuntu 24.04 and later let an unprivileged program use a user namespace only when a loaded AppArmor profile allows it. bubblewrap needs one for every agent ([ADR 0003](0003-bubblewrap-per-run.md)), so no agent starts in a local server on such a Linux, which is what Colima and Lima run Docker in on a Mac. Ubuntu itself has a profile for Podman that allows user namespaces and restricts nothing else.

`sprintmind-serve` first tries a sandbox. Only where that fails, it starts the app under the `podman` profile, and where that fails too, the app says which command helps. From Ubuntu 25.10 on, a second setting lets a program change to such a profile only with the capability `MAC_OVERRIDE`, so `compose.yaml` adds it to the container. That changes [ADR 0023](0023-the-container-installs-and-updates-itself-with-nix.md), which gave it no extra capability. `sprintmind-serve` is the only part that needs it: it drops every capability before the app starts, and the updater runs without this one.

## Considered Options

- **Tell the user to switch the limit off.** It is lifted for every program on that Linux, and on a Mac again after every restart of Docker's virtual machine. It stays as the last resort.
- **Switch the limit off from a container.** Rejected: it needs `MAC_ADMIN` or `privileged`, and the app must not weaken the computer it runs on.
- **Load a profile of our own.** Rejected: it needs `MAC_ADMIN`, and the profile would stay on the computer.
- **Agents without a sandbox.** Rejected by ADR 0003.

## Consequences

The app depends on a profile that Ubuntu made for another program. When Ubuntu removes or narrows it, agents stop starting there and the app shows the command instead. The container's root user could use `MAC_OVERRIDE` to leave AppArmor's limits, but `compose.yaml` already runs the container without any. `compose.yaml` does not update itself, so a server from before this change needs the new one on Ubuntu 25.10 and later, but not on 24.04.

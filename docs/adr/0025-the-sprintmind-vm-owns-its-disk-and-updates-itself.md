# The Sprintmind VM owns its disk and updates itself

The homelab host builds a disk image of the Sprintmind VM from this flake and copies it once, when the VM has no disk yet. From then on the VM owns that disk: it updates itself from `main` with the same auto-deploy as every other NixOS server, and a restart starts the version on its disk. A rebuild of the homelab host never replaces the disk, even when the host's flake input has moved on. Otherwise a restart could bring back an old version and lose the data.

So the user's own values (SSH keys, the Tailscale key, sizes) cannot be part of the VM's configuration: the VM's next update, which knows only this repository, would remove them. The host hands them to the VM at every start through QEMU's `fw_cfg`, and the VM reads them from there.

## Considered Options

- **A VM built by the host at every rebuild (microvm.nix).** The usual way on NixOS, and the values would simply be configuration. Rejected: the app would be updated only when the user rebuilds the homelab, without waiting for agents, checking health or rolling back. It also usually shares the host's `/nix/store`.
- **A folder shared with the host for the values.** Rejected: the VM shares no folder with the host.

## Consequences

- What the host and the VM agree on is an interface between versions of different ages: the names of the `fw_cfg` entries and the VM's network addresses. A change there must keep working with VMs that were installed earlier and with hosts that have not been rebuilt.
- A change to the disk layout or to the hardware settings of the VM reaches an existing VM only as far as its own updates can make it.

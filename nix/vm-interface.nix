# What the homelab host (homelab.nix) and the Sprintmind VM (hosts/vm.nix) agree
# on. The two are updated apart, so a VM and a host of different ages must keep
# understanding each other: add to this file, never change or remove what it has
# (docs/adr/0025-*.md).
{
  # The network between the two: nothing else is on it.
  hostAddress = "10.213.77.1";
  vmAddress = "10.213.77.2";
  prefixLength = 30;

  # Names of the values the host hands to the VM through QEMU's fw_cfg. A value
  # that is not set has no entry.
  fwCfgPrefix = "opt/sprintmind";
  sshKeys = "ssh-keys";
  tailscaleAuthKey = "tailscale-auth-key";
  openrouterKey = "openrouter-key";
}

# The Sprintmind VM: Sprintmind in a virtual machine of its own on a homelab
# host, which creates and runs it (nix/homelab.nix, docs/homelab.md).
#
# The VM updates itself from this file, so nothing of its owner can be in here:
# the SSH keys and the secrets come from the host at every start
# (docs/adr/0025-*.md).
{
  config,
  lib,
  pkgs,
  modulesPath,
  ...
}:
let
  interface = import ../vm-interface.nix;
  cfg = config.services.sprintmind;
  configFile = "${cfg.dataDir}/config.json";

  # The host's values, written at every start.
  valuesDir = "/run/sprintmind-vm";
  # The VM's own web address, as settings of the app.
  addressFile = "/var/lib/sprintmind-vm/address.json";

  readValues = pkgs.writeShellApplication {
    name = "sprintmind-vm-values";
    runtimeInputs = [ pkgs.coreutils ];
    text = ''
      cd /sys/firmware/qemu_fw_cfg/by_name
      for name in ${interface.sshKeys} ${interface.tailscaleAuthKey} ${interface.openrouterKey}; do
        value=${interface.fwCfgPrefix}/$name/raw
        # The units that use a value need its file, also when it is not set.
        if [ ! -e "$value" ]; then value=/dev/null; fi
        cat "$value" >"${valuesDir}/$name"
      done
    '';
  };

  findAddress = pkgs.writeShellApplication {
    name = "sprintmind-vm-address";
    runtimeInputs = [
      config.services.tailscale.package
      config.systemd.package
      pkgs.coreutils
      pkgs.jq
    ];
    text = ''
      while true; do
        name=$(tailscale status --json --peers=false |
          jq -r 'select(.BackendState == "Running") | .Self.DNSName | rtrimstr(".")') || name=""
        if [ -n "$name" ]; then break; fi
        echo "waiting for tailscale to be up"
        sleep 10
      done
      address=$(jq -n --arg url "https://$name" '{
        publicURL: $url,
        previewURL: "\($url):${toString cfg.tailscale.previewHttpsPort}"
      }')
      if [ "$address" = "$(cat ${addressFile} 2>/dev/null)" ]; then exit 0; fi
      echo "the app is at https://$name"
      printf '%s\n' "$address" >${addressFile}.new
      mv ${addressFile}.new ${addressFile}
      systemctl try-restart sprintmind.service
    '';
  };

  addAddress = pkgs.writeShellApplication {
    name = "sprintmind-add-address";
    runtimeInputs = [ pkgs.jq ];
    text = ''
      if [ ! -e ${addressFile} ]; then exit 0; fi
      merged=$(jq -s add ${configFile} ${addressFile})
      printf '%s\n' "$merged" >${configFile}
    '';
  };

  signIn = pkgs.writeShellApplication {
    name = "sprintmind-sign-in";
    runtimeInputs = [
      pkgs.coreutils
      pkgs.jq
    ];
    text = ''
      if ! url=$(jq -er .publicURL ${configFile}); then
        echo "The VM has not joined your tailnet yet. This says why:" >&2
        echo "  journalctl -u tailscaled-autoconnect" >&2
        exit 1
      fi
      echo "$url/#/login?token=$(cat ${cfg.dataDir}/login-token)"
    '';
  };
in
{
  imports = [ "${modulesPath}/profiles/qemu-guest.nix" ];

  system.stateVersion = "26.11";
  nixpkgs.config.allowUnfreePredicate = pkg: lib.getName pkg == "claude-code";

  services.sprintmind = {
    enable = true;
    # The size of the VM is the owner's choice, so the limit follows it.
    memoryHigh = "75%";
    openrouterKeyFile = "${valuesDir}/${interface.openrouterKey}";
    tailscale.authKeyFile = "${valuesDir}/${interface.tailscaleAuthKey}";
    autoDeploy = {
      enable = true;
      flake = "github:s1n7ax/sprintmind#vm";
    };
  };

  # The tailnet's DNS settings can point into the home network, which the VM
  # cannot reach. `up` refuses to run when it does not name a changed setting.
  services.tailscale = {
    extraUpFlags = [ "--accept-dns=false" ];
    extraSetFlags = [ "--accept-dns=false" ];
  };

  networking = {
    hostName = "sprintmind";
    useDHCP = false;
    enableIPv6 = false;
    usePredictableInterfaceNames = false;
    interfaces.eth0.ipv4.addresses = [
      {
        address = interface.vmAddress;
        inherit (interface) prefixLength;
      }
    ];
    defaultGateway = interface.hostAddress;
    nameservers = [
      "1.1.1.1"
      "9.9.9.9"
    ];
    firewall.interfaces.${config.services.tailscale.interfaceName}.allowedTCPPorts = [ 22 ];
  };

  services.openssh = {
    enable = true;
    openFirewall = false;
    # The host's config is the only place for keys.
    authorizedKeysInHomedir = false;
    authorizedKeysFiles = [ "${valuesDir}/${interface.sshKeys}" ];
    settings = {
      PasswordAuthentication = false;
      KbdInteractiveAuthentication = false;
      PermitRootLogin = "prohibit-password";
    };
  };

  # The console is a socket on the host that only root there can open, and root
  # there can read the VM's disk anyway.
  services.getty.autologinUser = "root";

  boot = {
    # Restart after a kernel panic instead of standing still.
    kernelParams = [
      "console=ttyS0"
      "panic=10"
    ];
    kernelModules = [ "qemu_fw_cfg" ];
    # Not left to udev, which comes to the disk only after hundreds of other
    # devices. With too little CPU that took longer than the wait for the disk.
    initrd.kernelModules = [ "virtio_blk" ];
    growPartition = true;
    loader.timeout = 2;
    loader.grub = {
      device = "/dev/vda";
      configurationLimit = 10;
      # The VM has no screen.
      font = null;
      splashImage = null;
    };
  };
  fileSystems."/" = {
    device = "/dev/disk/by-label/nixos";
    fsType = "ext4";
    autoResize = true;
  };

  # The VM comes last on a busy host, so it can start slowly. By default, systemd
  # gives up on a device after 90 seconds. Without its disk the VM stands still
  # for good, and the console is the way in when Tailscale does not work.
  systemd.settings.Manager.DefaultDeviceTimeoutSec = 1200;
  boot.initrd.systemd.settings.Manager.DefaultDeviceTimeoutSec = 1200;

  systemd.services = {
    sprintmind-vm-values = {
      description = "Read the SSH keys and secrets the homelab host hands to this VM";
      wantedBy = [ "multi-user.target" ];
      before = [
        "sshd.service"
        "sprintmind.service"
        "tailscaled-autoconnect.service"
      ];
      serviceConfig = {
        Type = "oneshot";
        RemainAfterExit = true;
        RuntimeDirectory = "sprintmind-vm";
        RuntimeDirectoryPreserve = true;
        UMask = "0077";
        ExecStart = lib.getExe readValues;
      };
    };

    sprintmind-vm-address = {
      description = "Tell Sprintmind its web address on the tailnet";
      wantedBy = [ "multi-user.target" ];
      after = [ "tailscaled.service" ];
      wants = [ "tailscaled.service" ];
      serviceConfig = {
        Type = "exec";
        RemainAfterExit = true;
        StateDirectory = "sprintmind-vm";
        ExecStart = lib.getExe findAddress;
        Restart = "on-failure";
        RestartSec = 30;
      };
    };

    # After the module's own command, which writes the file anew.
    sprintmind.serviceConfig.ExecStartPre = lib.mkAfter [ (lib.getExe addAddress) ];
  };

  environment.systemPackages = [ signIn ];

  # Compressed swap absorbs the peaks of agents and of the VM's own updates.
  zramSwap = {
    enable = true;
    memoryPercent = 100;
    algorithm = "zstd";
  };
  # One build at a time, next to the agents.
  nix.settings.max-jobs = 1;
  # Auto-deploy deletes old versions by count, never by age; this removes only
  # store files nothing uses.
  nix.gc = {
    automatic = true;
    dates = "weekly";
  };

  # What the host copies to the VM's disk, once.
  system.build.vmImage = import "${modulesPath}/../lib/make-disk-image.nix" {
    inherit config lib pkgs;
    name = "sprintmind-vm-image";
    baseName = "sprintmind";
    format = "qcow2-compressed";
    partitionTableType = "legacy";
    copyChannel = false;
    additionalSpace = "1G";
  };
}

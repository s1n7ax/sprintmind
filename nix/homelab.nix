# NixOS module for a homelab host: runs the Sprintmind VM (hosts/vm.nix), an
# ordinary virtual machine with its own disk that reaches the internet and
# nothing at home. Imported by the flake as
# nixosModules.homelab = import ./nix/homelab.nix self;
self:
{
  config,
  lib,
  pkgs,
  ...
}:
let
  cfg = config.services.sprintmind-vm;
  inherit (lib) mkOption types;
  interface = import ./vm-interface.nix;

  user = "sprintmind-vm";
  tap = "tap-sprintmind";
  runtimeDir = "/run/sprintmind-vm";
  sshKeysFile = pkgs.writeText "sprintmind-vm-ssh-keys" (
    lib.concatMapStrings (key: "${key}\n") cfg.sshKeys
  );

  # Every rule names the VM's interface, so the traffic of the host's other
  # services passes through untouched. A drop here is final, whatever the host's
  # own firewall says, and also when there is none.
  firewallTable = ''
    chain input {
      type filter hook input priority -10; policy accept;
      iifname "${tap}" drop
    }
    chain output {
      type filter hook output priority -10; policy accept;
      # Errors about the VM's own connections, such as a packet too big.
      oifname "${tap}" icmp type { destination-unreachable, time-exceeded } accept
      oifname "${tap}" drop
    }
    chain forward {
      type filter hook forward priority -10; policy accept;
      iifname "${tap}" jump from-vm
      oifname "${tap}" ct state established,related accept
      oifname "${tap}" drop
    }
    chain from-vm {
      ip saddr != ${interface.vmAddress} drop
      meta nfproto != ipv4 drop
      # Every private or special range: home network, containers, tailnet.
      ip daddr {
        0.0.0.0/8, 10.0.0.0/8, 100.64.0.0/10, 127.0.0.0/8, 169.254.0.0/16,
        172.16.0.0/12, 192.0.0.0/24, 192.168.0.0/16, 198.18.0.0/15, 224.0.0.0/3
      } drop
    }
    chain postrouting {
      type nat hook postrouting priority 100; policy accept;
      iifname "${tap}" masquerade
    }
  '';
  # Replaces the table in one step, so the VM is never without it.
  rules = pkgs.writeText "sprintmind-vm.nft" ''
    table inet sprintmind-vm
    delete table inet sprintmind-vm
    table inet sprintmind-vm {
    ${firewallTable}
    }
  '';

  # Also run again on a reload, with the VM running.
  networkUp = pkgs.writeShellApplication {
    name = "sprintmind-vm-network-up";
    runtimeInputs = [
      pkgs.iproute2
      pkgs.nftables
    ];
    text = ''
      nft -f ${rules}
      if ! ip link show dev ${tap} >/dev/null 2>&1; then
        ip tuntap add dev ${tap} mode tap user ${user}
      fi
      ip address replace ${interface.hostAddress}/${toString interface.prefixLength} dev ${tap}
      ip link set dev ${tap} up
    '';
  };
  networkDown = pkgs.writeShellApplication {
    name = "sprintmind-vm-network-down";
    runtimeInputs = [
      pkgs.iproute2
      pkgs.nftables
    ];
    text = ''
      ip link delete dev ${tap}
      nft delete table inet sprintmind-vm
    '';
  };

  prepareDisk = pkgs.writeShellApplication {
    name = "sprintmind-vm-disk";
    runtimeInputs = [
      pkgs.coreutils
      pkgs.jq
      pkgs.qemu-utils
    ];
    text = ''
      cd "$STATE_DIRECTORY"
      image=${cfg.image}/sprintmind.qcow2
      gib=$((1024 * 1024 * 1024))
      want=$((${toString cfg.diskGiB} * gib))

      if [ -e disk.qcow2 ]; then from=disk.qcow2; else from=$image; fi
      have=$(qemu-img info --output=json "$from" | jq '."virtual-size"')
      if ((want < have)); then
        echo "services.sprintmind-vm.diskGiB = ${toString cfg.diskGiB} is too small: the disk has $(((have + gib - 1) / gib)) GiB, and it can only grow. Nothing was changed." >&2
        exit 1
      fi

      if [ -e disk.qcow2 ]; then
        if ((want > have)); then qemu-img resize -f qcow2 disk.qcow2 "$want"; fi
        exit 0
      fi
      # The name says that the disk is complete.
      qemu-img convert -f qcow2 -O qcow2 "$image" new.qcow2
      qemu-img resize -f qcow2 new.qcow2 "$want"
      sync new.qcow2
      mv new.qcow2 disk.qcow2
    '';
  };

  runVM = pkgs.writeShellApplication {
    name = "sprintmind-vm";
    runtimeInputs = [ pkgs.qemu_kvm ];
    text =
      let
        value = name: file: "-fw_cfg name=${interface.fwCfgPrefix}/${name},file=${file}";
        args = [
          "-name sprintmind"
          "-nodefaults -no-user-config -display none"
          "-sandbox on,obsolete=deny,elevateprivileges=deny,spawn=deny,resourcecontrol=deny"
          "-machine q35,accel=${cfg.accelerator}"
          # Without virtual machines in the VM: they would give an agent more of
          # the host's kernel to attack.
          "-cpu max,vmx=off,svm=off"
          "-smp ${toString cfg.cpus}"
          "-m ${toString cfg.memoryGiB}G"
          "-device virtio-rng-pci"
          ''-drive "if=none,id=disk,format=qcow2,discard=unmap,detect-zeroes=unmap,file=$STATE_DIRECTORY/disk.qcow2"''
          "-device virtio-blk-pci,drive=disk"
          "-netdev tap,id=net,ifname=${tap},script=no,downscript=no"
          "-device virtio-net-pci,netdev=net"
          ''-chardev "socket,id=console,path=$RUNTIME_DIRECTORY/console,server=on,wait=off"''
          "-serial chardev:console"
          ''-monitor "unix:$RUNTIME_DIRECTORY/monitor,server=on,wait=off"''
          (value interface.tailscaleAuthKey ''"$CREDENTIALS_DIRECTORY/${interface.tailscaleAuthKey}"'')
        ]
        ++ lib.optional (cfg.sshKeys != [ ]) (value interface.sshKeys sshKeysFile)
        ++ lib.optional (cfg.openrouterKeyFile != null) (
          value interface.openrouterKey ''"$CREDENTIALS_DIRECTORY/${interface.openrouterKey}"''
        );
      in
      ''
        exec qemu-system-x86_64 \
          ${lib.concatStringsSep " \\\n  " args}
      '';
  };

  # Presses the VM's power button until it is off; systemd ends it when that
  # takes too long.
  stopVM = pkgs.writeShellApplication {
    name = "sprintmind-vm-stop";
    runtimeInputs = [
      pkgs.coreutils
      pkgs.socat
    ];
    text = ''
      # Not set when the VM is off already.
      if [ -z "''${MAINPID:-}" ]; then exit 0; fi
      while kill -0 "$MAINPID" 2>/dev/null; do
        echo system_powerdown | socat - "UNIX-CONNECT:$RUNTIME_DIRECTORY/monitor" >/dev/null 2>&1 || true
        sleep 2
      done
    '';
  };

  console = pkgs.writeShellApplication {
    name = "sprintmind-vm-console";
    runtimeInputs = [ pkgs.socat ];
    text = ''
      echo "The VM's console, signed in as root. Press Enter to see it, and Ctrl-] to leave." >&2
      exec socat -,rawer,escape=0x1d UNIX-CONNECT:${runtimeDir}/console
    '';
  };
in
{
  options.services.sprintmind-vm = {
    enable = lib.mkEnableOption "Sprintmind in a virtual machine of its own, isolated from this host and its network";

    sshKeys = mkOption {
      type = types.listOf types.singleLineStr;
      default = [ ];
      example = [ "ssh-ed25519 AAAA... you@laptop" ];
      description = "SSH public keys that sign in as root in the VM, over Tailscale only.";
    };

    # externalPath: everyone on the host could read a file in the Nix store.
    tailscaleAuthKeyFile = mkOption {
      type = types.externalPath;
      example = lib.literalExpression ''config.sops.secrets."sprintmind/tailscale".path'';
      description = "File on this host with the Tailscale auth key the VM joins your tailnet with.";
    };

    openrouterKeyFile = mkOption {
      type = types.nullOr types.externalPath;
      default = null;
      example = lib.literalExpression ''config.sops.secrets."sprintmind/openrouter".path'';
      description = "File on this host with the OpenRouter API key for Pi runs.";
    };

    cpus = mkOption {
      type = types.ints.positive;
      default = 2;
      description = "CPU cores of the VM.";
    };

    memoryGiB = mkOption {
      type = types.ints.positive;
      default = 4;
      description = "Memory of the VM, in GiB.";
    };

    diskGiB = mkOption {
      type = types.ints.positive;
      default = 60;
      description = ''
        Size of the VM's disk, in GiB. It takes space on this host only as it
        fills. It can be made larger later, but not smaller: with a smaller
        size, the VM does not start and its disk stays as it is.
      '';
    };

    image = mkOption {
      type = types.package;
      default = self.packages.x86_64-linux.vm-image;
      defaultText = lib.literalExpression "sprintmind.packages.x86_64-linux.vm-image";
      description = "The image a VM without a disk starts from. A VM that has a disk never uses it.";
    };

    accelerator = mkOption {
      type = types.str;
      default = "kvm";
      internal = true;
      description = "QEMU's accelerator. Only the tests change it.";
    };
  };

  config = lib.mkIf cfg.enable {
    assertions = [
      {
        assertion = pkgs.stdenv.hostPlatform.isx86_64;
        message = "services.sprintmind-vm needs a host with an x86_64 processor.";
      }
    ];

    users.users.${user} = {
      isSystemUser = true;
      group = user;
      description = "Hypervisor of the Sprintmind VM";
    };
    users.groups.${user} = { };

    # The VM's traffic is forwarded to the internet. Same priority as NixOS' own
    # modules that need it.
    boot.kernel.sysctl."net.ipv4.conf.all.forwarding" = lib.mkOverride 99 true;
    networking.networkmanager.unmanaged = [ "interface-name:${tap}" ];
    # On a host that uses it, a reload of NixOS' nftables firewall can remove
    # every table it does not know.
    networking.nftables.tables.sprintmind-vm = {
      family = "inet";
      content = firewallTable;
    };

    environment.systemPackages = [ console ];

    systemd.services = {
      sprintmind-vm-network = {
        description = "Network of the Sprintmind VM, closed to this host and its network";
        after = [
          "network-pre.target"
          "nftables.service"
        ];
        # A restart would restart the VM too.
        reloadIfChanged = true;
        serviceConfig = {
          Type = "oneshot";
          RemainAfterExit = true;
          ExecStart = lib.getExe networkUp;
          ExecReload = lib.getExe networkUp;
          ExecStop = lib.getExe networkDown;
        };
      };

      # Runs before every start of the VM, and never because the image changed.
      sprintmind-vm-disk = {
        description = "Disk of the Sprintmind VM";
        restartIfChanged = false;
        serviceConfig = {
          Type = "oneshot";
          User = user;
          Group = user;
          StateDirectory = "sprintmind-vm";
          StateDirectoryMode = "0700";
          UMask = "0077";
          ExecStart = lib.getExe prepareDisk;
          NoNewPrivileges = true;
          ProtectSystem = "strict";
          ProtectHome = true;
          PrivateTmp = true;
          PrivateDevices = true;
          PrivateNetwork = true;
          CPUWeight = 20;
          IOWeight = 20;
        };
      };

      sprintmind-vm = {
        description = "Sprintmind VM";
        wantedBy = [ "multi-user.target" ];
        requires = [
          "sprintmind-vm-network.service"
          "sprintmind-vm-disk.service"
        ];
        after = [
          "sprintmind-vm-network.service"
          "sprintmind-vm-disk.service"
        ];
        # The disk grows only while the VM is off.
        restartTriggers = [ (toString cfg.diskGiB) ];
        unitConfig.StartLimitIntervalSec = 0;
        serviceConfig = {
          Type = "exec";
          User = user;
          Group = user;
          SupplementaryGroups = [ "kvm" ];
          StateDirectory = "sprintmind-vm";
          StateDirectoryMode = "0700";
          RuntimeDirectory = baseNameOf runtimeDir;
          RuntimeDirectoryMode = "0700";
          UMask = "0077";
          LoadCredential = [
            "${interface.tailscaleAuthKey}:${cfg.tailscaleAuthKeyFile}"
          ]
          ++ lib.optional (
            cfg.openrouterKeyFile != null
          ) "${interface.openrouterKey}:${cfg.openrouterKeyFile}";
          ExecStart = lib.getExe runVM;
          ExecStop = lib.getExe stopVM;
          TimeoutStopSec = "3min";
          # Also when it was shut down from the inside.
          Restart = "always";
          RestartSec = 5;

          # Agents must not starve the host's other services. QEMU itself needs
          # some memory next to the VM's.
          CPUQuota = "${toString (cfg.cpus * 100)}%";
          CPUWeight = 20;
          IOWeight = 20;
          MemoryMax = "${toString (cfg.memoryGiB + 1)}G";
          OOMScoreAdjust = 500;

          # What an agent that breaks out of the VM finds.
          DevicePolicy = "closed";
          DeviceAllow = [
            "/dev/kvm rw"
            "/dev/net/tun rw"
          ];
          NoNewPrivileges = true;
          CapabilityBoundingSet = "";
          ProtectSystem = "strict";
          ProtectHome = true;
          ProtectProc = "invisible";
          ProtectClock = true;
          ProtectControlGroups = true;
          ProtectHostname = true;
          ProtectKernelLogs = true;
          ProtectKernelModules = true;
          ProtectKernelTunables = true;
          PrivateTmp = true;
          LockPersonality = true;
          RestrictAddressFamilies = [ "AF_UNIX" ];
          RestrictNamespaces = true;
          RestrictRealtime = true;
          RestrictSUIDSGID = true;
          SystemCallArchitectures = "native";
        };
      };
    };
  };
}

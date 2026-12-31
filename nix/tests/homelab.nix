# NixOS VM test of a homelab host: the real module starts the real image of the
# Sprintmind VM, so this is a virtual machine in a virtual machine. Next to the
# host are a neighbour at home and a machine that stands in for the internet.
#
# Not covered, because a test has no internet: joining a tailnet, HTTPS
# certificates, and the VM's own updates (auto-deploy itself is in vm.nix).
{ self, pkgs }:
let
  inherit (pkgs) lib;
  keys = import "${pkgs.path}/nixos/tests/ssh-keys.nix" pkgs;

  # A web server that answers with its own name.
  www = name: pkgs.writeTextDir "index.html" name;
  web = name: {
    networking.firewall.enable = false;
    systemd.services.web = {
      wantedBy = [ "multi-user.target" ];
      serviceConfig.ExecStart = "${pkgs.busybox}/bin/httpd -f -p 80 -h ${www name}";
    };
  };

  # What a VM would start from if it had no disk: it could not even boot.
  newerImage = pkgs.runCommand "newer-image" { } ''
    mkdir $out
    ${pkgs.qemu-utils}/bin/qemu-img create -f qcow2 $out/sprintmind.qcow2 1G
  '';

  # Answers like tailscale on a VM that has joined a tailnet.
  tailscaleStatus = builtins.toJSON {
    BackendState = "Running";
    Self.DNSName = "sprintmind.example.ts.net.";
  };
in
pkgs.testers.runNixOSTest {
  name = "sprintmind-homelab";
  # Where the test's machine has no KVM, the VM in it is emulated, and slow.
  globalTimeout = 3 * 60 * 60;

  nodes.homelab =
    { lib, ... }:
    {
      imports = [
        self.nixosModules.homelab
        (web "homelab")
      ];
      virtualisation = {
        vlans = [
          1
          2
        ];
        cores = 2;
        memorySize = 4096;
        # The disk of the VM is on this one.
        diskSize = 20 * 1024;
        # A container with a published port, like AdGuard on a real homelab.
        oci-containers = {
          backend = "podman";
          containers.web = {
            image = "web";
            imageFile = pkgs.dockerTools.buildImage {
              name = "web";
              tag = "latest";
              copyToRoot = [
                pkgs.busybox
                (www "container")
              ];
              config.Cmd = [
                "/bin/httpd"
                "-f"
                "-p"
                "80"
                "-h"
                "/"
              ];
            };
            ports = [ "8053:80" ];
          };
        };
      };
      networking.interfaces.eth2.ipv4.addresses = lib.mkForce [
        {
          address = "1.1.1.2";
          prefixLength = 24;
        }
      ];

      services.sprintmind-vm = {
        enable = true;
        sshKeys = [ keys.snakeOilPublicKey ];
        tailscaleAuthKeyFile = "/var/lib/secrets/tailscale";
        openrouterKeyFile = "/var/lib/secrets/openrouter";
        memoryGiB = 2;
        diskGiB = 20;
        accelerator = "kvm:tcg";
      };
      # In place of sops.
      system.activationScripts.secrets = ''
        if [ ! -e /var/lib/secrets ]; then
          install -d -m 0700 /var/lib/secrets
          echo tailscale-one >/var/lib/secrets/tailscale
          echo openrouter-one >/var/lib/secrets/openrouter
          chmod 0400 /var/lib/secrets/*
        fi
      '';

      environment.systemPackages = [
        pkgs.jq
        pkgs.nftables
        pkgs.qemu-utils
        (pkgs.writers.writePython3Bin "vm-console" { doCheck = false; } ./vm-console.py)
      ];

      specialisation = {
        newer-image.configuration.services.sprintmind-vm.image = newerImage;
        changed.configuration.services.sprintmind-vm = {
          image = newerImage;
          sshKeys = lib.mkForce [ keys.snakeOilEd25519PublicKey ];
          diskGiB = lib.mkForce 24;
        };
        off.configuration.services.sprintmind-vm.enable = lib.mkForce false;
      };
    };

  nodes.neighbour = web "neighbour";

  nodes.internet =
    { lib, ... }:
    {
      imports = [ (web "internet") ];
      virtualisation.vlans = [ 2 ];
      networking.interfaces.eth1.ipv4.addresses = lib.mkForce [
        {
          address = "1.1.1.1";
          prefixLength = 24;
        }
      ];
    };

  testScript =
    { nodes, ... }:
    ''
      import shlex

      HOMELAB = "${nodes.homelab.networking.primaryIPAddress}"
      NEIGHBOUR = "${nodes.neighbour.networking.primaryIPAddress}"
      VM = "10.213.77.2"
      DISK = "/var/lib/sprintmind-vm/disk.qcow2"


      def vm(command, timeout=600):
          """Run a command in the Sprintmind VM, as root on its console."""
          return homelab.succeed(f"vm-console {timeout} {shlex.quote(command)}", timeout=timeout + 60).strip()

      def pid():
          return int(homelab.succeed("systemctl show -p MainPID --value sprintmind-vm.service"))

      def wait_for_new_pid(old):
          homelab.wait_until_succeeds(
              "p=$(systemctl show -p MainPID --value sprintmind-vm.service);"
              f" [ $p != 0 ] && [ $p != {old} ]"
          )

      def wait_for_app():
          vm("until sprintmind healthcheck --url http://127.0.0.1:7700; do sleep 5; done", timeout=2400)

      def switch(name=None):
          system = "/run/booted-system" + (f"/specialisation/{name}" if name else "")
          return homelab.execute(f"{system}/bin/switch-to-configuration test 2>&1", timeout=1200)

      def fetch(url):
          return f"curl -sS --max-time 5 {url}"

      def disk():
          size = homelab.succeed(f"qemu-img info -U --output=json {DISK} | jq '.\"virtual-size\"'")
          return int(size) // 1024**3


      start_all()
      homelab.wait_for_unit("sprintmind-vm.service", timeout=1800)
      homelab.wait_for_unit("podman-web.service")
      for machine in (homelab, neighbour, internet):
          machine.wait_for_unit("web.service")

      with subtest("the host starts the VM, and the app in it is healthy"):
          wait_for_app()
          assert vm("hostname") == "sprintmind"
          vm("test -e /var/lib/sprintmind/login-token")

      with subtest("an agent's sandbox starts in the VM"):
          vm("runuser -u sprintmind -- sprintmind sandbox-check --config /var/lib/sprintmind/config.json")

      with subtest("the SSH keys and secrets of the host reach the VM"):
          vm(
              "umask 077; cat >/root/old.key <<'END'\n"
              + open("${keys.snakeOilPrivateKey}").read()
              + "END\ncat >/root/new.key <<'END'\n"
              + open("${keys.snakeOilEd25519PrivateKey}").read()
              + "END"
          )
          ssh = "ssh -n -o BatchMode=yes -o StrictHostKeyChecking=no -i /root/{}.key root@127.0.0.1 true"
          vm(ssh.format("old"))
          vm("! " + ssh.format("new"))
          assert vm("cat /run/sprintmind-vm/tailscale-auth-key") == "tailscale-one"
          assert vm("cat /run/credentials/sprintmind.service/openrouter-key") == "openrouter-one"
          assert vm("stat -c '%U %a' /run/sprintmind-vm/openrouter-key") == "root 600"

      with subtest("the app gets the VM's address on the tailnet, and the sign-in link has it"):
          vm("! sprintmind-sign-in")
          # The unit runs tailscale by its path in the Nix store.
          fake = shlex.quote("#!/bin/sh\necho " + shlex.quote(${builtins.toJSON tailscaleStatus}))
          vm(
              f"set -e; echo {fake} >/root/tailscale; chmod +x /root/tailscale;"
              " real=$(readlink -f $(command -v tailscale)); mount --bind /root/tailscale $real;"
              " systemctl restart sprintmind-vm-address;"
              " until sprintmind-sign-in; do sleep 1; done; umount $real"
          )
          wait_for_app()
          link = vm("sprintmind-sign-in")
          assert link.startswith("https://sprintmind.example.ts.net/#/login?token="), link
          vm("grep -F 'https://sprintmind.example.ts.net:8443\"' /var/lib/sprintmind/config.json")

      # Every target is opened from elsewhere too: a server that is down would
      # look like one the VM cannot reach.
      container = homelab.succeed(
          "podman inspect web --format '{{.NetworkSettings.Networks.podman.IPAddress}}'"
      ).strip()
      blocked = {
          "the host on the VM's network": "http://10.213.77.1",
          "the host at home": f"http://{HOMELAB}",
          "the host's outside address": "http://1.1.1.2",
          "a container": f"http://{container}",
          "a container's published port": f"http://{HOMELAB}:8053",
          "a neighbour": f"http://{NEIGHBOUR}",
      }

      with subtest("the VM reaches the internet, and nothing at home"):
          assert vm(fetch("http://1.1.1.1")) == "internet"
          for name, url in blocked.items():
              print(name, url)
              homelab.succeed(fetch(url))
              vm("! " + fetch(url))

      with subtest("nothing at home reaches the VM"):
          # SSH is open on Tailscale only. Without the VM's own firewall, it is
          # the host that must keep everything away.
          assert "dport 22 " not in vm("iptables -S nixos-fw | grep -v 'tailscale0' || true")
          vm("systemctl stop firewall; ss -ltn | grep -q '0.0.0.0:22'")
          neighbour.succeed(f"ip route add {VM}/32 via {HOMELAB}")
          for port in (22, 7700):
              neighbour.fail(f"nc -z -w 5 {VM} {port}")
              homelab.fail(f"nc -z -w 5 {VM} {port}")
              homelab.fail(f"podman exec web nc -z -w 5 {VM} {port}")
          vm("systemctl start firewall")

      with subtest("the host's other services are not affected"):
          assert neighbour.succeed(fetch(f"http://{HOMELAB}")) == "homelab"
          assert neighbour.succeed(fetch(f"http://{HOMELAB}:8053")) == "container"
          assert homelab.succeed(fetch(f"http://{NEIGHBOUR}")) == "neighbour"
          assert homelab.succeed("podman exec web wget -qO- http://1.1.1.1") == "internet"
          # No chain of the table drops by default, and every rule in them is
          # about the VM's interface.
          table = homelab.succeed("nft list table inet sprintmind-vm")
          print(table)
          assert "policy drop" not in table

      with subtest("the hypervisor is not root, and shares no folder"):
          user = homelab.succeed(f"ps -o user:32= -p {pid()}").strip()
          assert user == "sprintmind-vm", user
          command = homelab.succeed(f"tr '\\0' ' ' </proc/{pid()}/cmdline")
          print(command)
          for word in ("virtfs", "fsdev", "virtio-9p", "virtiofs", "vhost-user", "tailscale-one", "openrouter-one"):
              assert word not in command, word
          vm("! findmnt -rn -o FSTYPE | grep -xE '9p|virtiofs|nfs4?|cifs|fuse([.].*)?'")
          assert vm("lsblk -dno NAME,TYPE | grep disk | grep -v zram").split() == ["vda", "disk"]
          for name in ("console", "monitor"):
              homelab.fail(f"runuser -u nobody -- test -S /run/sprintmind-vm/{name}")

      with subtest("a rebuild with a newer image does not touch the VM"):
          before = pid()
          status, output = switch("newer-image")
          print(output)
          assert status == 0
          assert pid() == before

      with subtest("a rebuild that changes the VM restarts it, with its disk"):
          version = vm("readlink -f /nix/var/nix/profiles/system")
          vm("echo kept >/var/lib/sprintmind/marker")
          # Until udev is done, which takes long in an emulated VM, nothing in
          # the VM listens to its power button.
          vm("until udevadm settle; do sleep 5; done", timeout=1200)
          homelab.succeed("echo openrouter-two >/var/lib/secrets/openrouter")
          before = pid()
          status, output = switch("changed")
          print(output)
          assert status == 0
          assert pid() not in (0, before)
          wait_for_app()
          assert vm("cat /var/lib/sprintmind/marker") == "kept"
          assert vm("readlink -f /run/current-system") == version
          # It was shut down, not cut off.
          vm("journalctl -b -1 -u systemd-logind | grep 'Power key pressed'")
          homelab.fail("journalctl -u sprintmind-vm.service | grep -i 'timed out'")

      with subtest("changed values and a larger disk are active"):
          assert vm("cat /run/credentials/sprintmind.service/openrouter-key") == "openrouter-two"
          vm(ssh.format("new"))
          vm("! " + ssh.format("old"))
          assert disk() == 24
          assert int(vm("df --output=size -B1G / | tail -n 1")) >= 22

      with subtest("the VM starts again after it was shut down from the inside"):
          before = pid()
          homelab.execute("vm-console 20 poweroff")
          wait_for_new_pid(before)
          wait_for_app()
          assert vm("cat /var/lib/sprintmind/marker") == "kept"

      with subtest("the VM starts again after the hypervisor crashed"):
          before = pid()
          homelab.succeed(f"kill -KILL {before}")
          wait_for_new_pid(before)

      with subtest("a smaller disk is refused, and the disk stays as it is"):
          homelab.succeed("systemctl stop sprintmind-vm.service", timeout=600)
          before = homelab.succeed(f"stat -c '%s %Y %i' {DISK}")
          status, output = switch()
          print(output)
          assert status != 0
          homelab.succeed("journalctl -u sprintmind-vm-disk.service | grep 'diskGiB = 20 is too small: the disk has 24 GiB'")
          assert homelab.succeed(f"stat -c '%s %Y %i' {DISK}") == before
          assert disk() == 24
          homelab.fail("systemctl is-active sprintmind-vm.service")

      with subtest("the size it had starts the VM again, and switching it off keeps the disk"):
          status, output = switch("changed")
          assert status == 0, output
          homelab.wait_for_unit("sprintmind-vm.service")
          status, output = switch("off")
          assert status == 0, output
          homelab.fail("pgrep qemu")
          homelab.fail("ip link show dev tap-sprintmind")
          assert disk() == 24
    '';
}

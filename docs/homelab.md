# Running Sprintmind in its own VM on a NixOS homelab

Your homelab creates a virtual machine with a new, empty Sprintmind in it. The VM has its own kernel and its own disk. Only your Tailscale devices can reach it, and it can reach the internet but nothing in your home. It updates itself.

You need a NixOS machine with an x86_64 processor, virtualization (Intel VT-x or AMD-V) switched on in its firmware, and a flake for its configuration. The host needs about 20 GB of free space for the first rebuild, and later as much as the VM's disk fills.

For a server in the cloud, see [deploy.md](deploy.md). To run Sprintmind on your own computer with Docker, see [self-host.md](self-host.md).

## 1. Add it to your configuration

In your `flake.nix`, add the input. Do not make its nixpkgs follow yours: the VM is tested with its own, and the host's part works with `nixos-26.05`.

```nix
inputs.sprintmind.url = "github:s1n7ax/sprintmind";
```

In the configuration of your homelab, import the module and switch it on. `inputs` must reach your modules, for example through `specialArgs = { inherit inputs; };`.

```nix
{ config, inputs, ... }:
{
  imports = [ inputs.sprintmind.nixosModules.homelab ];

  services.sprintmind-vm = {
    enable = true;
    sshKeys = [ "ssh-ed25519 AAAA... you@laptop" ];
    tailscaleAuthKeyFile = config.sops.secrets."sprintmind/tailscale".path;
  };
}
```

These options are there too:

| Option              | Default | What it does                                                                                        |
| ------------------- | ------- | --------------------------------------------------------------------------------------------------- |
| `openrouterKeyFile` | `null`  | File with an OpenRouter key, for Pi runs on OpenRouter.                                             |
| `cpus`              | `2`     | CPU cores of the VM.                                                                                |
| `memoryGiB`         | `4`     | Memory of the VM.                                                                                   |
| `diskGiB`           | `60`    | Size of the VM's disk. It takes space only as it fills. You can make it larger later, not smaller. |

The two keys are paths to files on the homelab, which only root needs to be able to read. They work with sops, agenix or a file you made by hand, and their content never gets into the Nix store.

The module also switches on IPv4 forwarding on the homelab, which the VM needs to reach the internet. It does not change your firewall: its rules are in a table of their own and match only the VM's network interface.

## 2. Tailscale: the policy and the key

Do this before the rebuild, so that the VM never joins your tailnet without its limits.

**The policy.** Open [Access controls](https://login.tailscale.com/admin/acls) in the Tailscale admin console and add this:

```jsonc
{
  "tagOwners": {
    "tag:sprintmind": ["autogroup:admin"],
  },
  "acls": [
    // Your own devices reach each other, as before.
    { "action": "accept", "src": ["autogroup:member"], "dst": ["autogroup:self:*"] },
    // They open the app (443), the previews (8443) and SSH (22) on the VM.
    { "action": "accept", "src": ["autogroup:member"], "dst": ["tag:sprintmind:22,443,8443"] },
  ],
}
```

Then remove the rule that allows everything. It has `"src": ["*"]` and `"dst": ["*"]`, and it is under `acls` or under `grants`. **While it is there, the VM can reach all your other devices.** No rule may have `*` or `tag:sprintmind` as its source.

- `autogroup:self` covers the devices that are signed in as you. For devices that have a tag, a subnet router or an exit node, add rules of your own.
- If other people are in your tailnet, put your own login name in place of `autogroup:member` in the second rule.

**HTTPS.** Under [DNS](https://login.tailscale.com/admin/dns), switch on MagicDNS and HTTPS certificates. The address of the app needs both.

**The key.** Under [Settings → Keys](https://login.tailscale.com/admin/settings/keys), generate an auth key:

- **Reusable** and **Ephemeral** stay off.
- **Tags** is on, with `tag:sprintmind`. A device with a tag does not have to sign in again after some months.
- **Pre-approved** is on, if your tailnet asks for it.

Put the key into the file that `tailscaleAuthKeyFile` names. With sops, add it to your secrets file as `sprintmind/tailscale` and declare it:

```nix
sops.secrets."sprintmind/tailscale" = { };
```

The VM uses the key once, to join. The key may expire after that, but its file must stay.

## 3. Rebuild

```sh
sudo nixos-rebuild switch --flake .#server
```

The first rebuild takes longer than usual: it builds the VM's disk image. Then the VM starts, joins your tailnet and starts the app, which takes a few minutes more. In the Tailscale admin console, it shows up as `sprintmind`.

If it does not show up, look at it from the homelab. `journalctl -u sprintmind-vm` says why the VM does not run; `failed to initialize kvm` means that virtualization is off in the firmware. When it does run, this opens the VM's console, signed in as root, without any network:

```sh
sudo sprintmind-vm-console    # Enter shows the prompt, Ctrl-] leaves
journalctl -u tailscaled-autoconnect    # in the VM: why it did not join
```

## 4. Get the sign-in link

```sh
ssh root@sprintmind sprintmind-sign-in
```

Open the link on your phone or computer. The browser stays signed in. The first time you open it, Tailscale gets the certificate, which can take a minute. Add the app to the home screen of your phone; on iOS, push notifications need that.

The link holds the app's login token, so do not share it.

## 5. Set up the app

The app is empty. In **Settings**:

1. Under **Accounts**, switch off the AI services you do not use, and add your Claude, ChatGPT or Cursor accounts ([how](self-host.md#set-it-up)).
2. Under **GitHub tokens**, add a fine-grained token ([its permissions](deploy.md#token-permissions-and-repository-settings)).
3. Optional: set your Agent config repo on the **Skills** tab.

Then add your first project.

## 6. Check the isolation

Run this in the VM (`ssh root@sprintmind`), with the addresses of your router, your homelab and another device of your tailnet. Name a port that is open on each, or the check proves nothing:

```sh
try() { nc -z -w 5 "$1" "$2" && echo "$1 $2: open" || echo "$1 $2: blocked"; }
try 1.1.1.1 443            # the internet: must be open
try 192.168.1.1 80         # your router: must be blocked
try 192.168.1.10 22        # your homelab: must be blocked
try 100.101.102.103 22     # another device of your tailnet: must be blocked
```

On another computer at home, `ssh root@<homelab address>` must still lead to the homelab, never to the VM: the VM has no port there.

At home, the app can be slower than you expect. The VM may not contact your home network, and that includes your phone, so Tailscale probably sends the traffic through one of its relay servers.

## 7. Logs and daily life

In the VM, over SSH or on the console:

```sh
journalctl -u sprintmind -f              # the app
journalctl -u sprintmind-auto-deploy     # its updates
systemctl start sprintmind-auto-deploy   # update now
```

On the homelab:

```sh
systemctl status sprintmind-vm           # the virtual machine
journalctl -u sprintmind-vm -u sprintmind-vm-disk -u sprintmind-vm-network
sudo systemctl restart sprintmind-vm     # restart the VM
```

**Updates.** The VM follows the `main` branch of this repository by itself: it waits for running agents, checks the new version and goes back when it does not work ([how](deploy.md#how-updates-flow)). An update does not restart the VM, so a new kernel is used from the next restart.

You do not need to update the `sprintmind` input of your flake for that. A newer input brings changes to the homelab's part. It also builds a new image, which takes some minutes and which a VM that has a disk never uses.

**Changes in your configuration.** When a rebuild changes something the VM needs a restart for (its size, its SSH keys, a new version of QEMU), the VM restarts during that rebuild. Agents are cut off and continue afterwards. After you changed only the content of a key file, restart the VM yourself.

**Disk.** To make the disk larger, raise `diskGiB` and rebuild. A smaller number is refused: the rebuild reports `sprintmind-vm-disk` as failed and the VM stays off, with its disk unchanged, until you set the old number again.

**Backups.** The VM's disk is `/var/lib/sprintmind-vm/disk.qcow2` on the homelab. Nothing backs it up. If you lose it, you set up the app again.

## 8. Remove it

1. Set `services.sprintmind-vm.enable = false;` or remove the lines, and rebuild. This stops the VM and removes its network. The disk stays, so switching the module on again brings back the same Sprintmind.
2. Delete the disk, and with it everything in the app. This cannot be undone:

   ```sh
   sudo rm -r /var/lib/sprintmind-vm
   ```

3. In the Tailscale admin console, remove the machine `sprintmind`, and `tag:sprintmind` from the policy.
4. Remove the key from your secrets.

To start again with an empty Sprintmind, do step 2 while the VM is stopped (`sudo systemctl stop sprintmind-vm`), remove the machine from Tailscale, put a new auth key into the file and start the VM.

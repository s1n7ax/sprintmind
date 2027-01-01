# Running Sprintmind on your own computer

Sprintmind runs in Docker on a Mac or on Linux (Apple chip, 64-bit ARM or 64-bit Intel). You need Docker with Compose and nothing else. If `docker compose version` says less than 2.24, update Docker first.

To run it in a virtual machine on a NixOS homelab, reached over Tailscale, see [homelab.md](homelab.md) instead.

## Install

```sh
mkdir sprintmind && cd sprintmind
curl -fLO https://raw.githubusercontent.com/s1n7ax/sprintmind/main/compose.yaml
```

Then start it:

```sh
docker compose up -d
docker compose logs -f app    # what it is doing now; Ctrl-C leaves it running
```

The first start downloads a few GB and builds the app on your computer, so it takes some minutes. When the log says `listening`, print the sign-in link and open it in your browser:

```sh
echo "http://localhost:7700/#/login?token=$(docker compose exec -T app cat /var/lib/sprintmind/login-token)"
```

The browser stays signed in. Only this computer can open the address.

## Set it up

Open **Settings → Accounts** in the app.

### AI services

Under **AI services**, switch off every service the app may not use, before you add an account or a project. For example, leave **ChatGPT plan** and **Cursor** on and switch **Claude** and **OpenRouter** off. The app then offers only the models of the services that are on, and refuses to use the others. You can change this at any time. Runs that are working finish.

### ChatGPT plan

Tap **Add a ChatGPT account** and follow the steps: approve the sign-in in ChatGPT, then copy the address your browser lands on back into the app. The page at that address does not load, and that is expected. Runs use what your plan includes. On a company plan, an administrator may have to allow this first.

### Cursor key

Create an API key in Cursor's dashboard, under API keys, and paste it into **Cursor keys**. The app checks it with Cursor before it saves it. With more than one key, a run that hits a usage limit goes on with the next key. Cursor bills these runs, and the limits you set at Cursor apply to them; the app's spend caps do not.

A Cursor key can do more than run models. Where your Cursor account is connected to GitHub, the key can also start Cursor's own cloud agents, which push to those repositories, and the app's agents can read the key. So:

- Use a key that reaches as few repositories as possible. The app shows how many a key reaches when you add it, except for service account keys, because Cursor does not say it for those.
- Protect the default branch of every repository ([how](github-tokens.md#token-permissions-and-repository-settings)). Then nothing gets on it without a pull request.

### GitHub token

Create a fine-grained token on GitHub for the owner of your repositories and paste it into **GitHub tokens**. The permissions it needs and the settings for each repository are in [github-tokens.md](github-tokens.md#token-permissions-and-repository-settings).

For repositories of a company, pick the organization as the token's resource owner. The organization may have to approve the token before it works; until then, the app cannot reach the repositories.

### Claude and OpenRouter

For Claude, run `claude setup-token` on any computer and paste the token into **Claude accounts**. OpenRouter needs its key in a file:

```sh
docker compose exec -T app sh -c 'cat > /var/lib/sprintmind/openrouter-key'   # paste the key, then Ctrl-D
docker compose restart app
```

## Keep it running

The app starts again after a crash and whenever Docker starts. Two settings outside the app keep it working while you are away:

- **Start Docker when you sign in.** In Docker Desktop: Settings → General → **Start Docker Desktop when you sign in to your computer**.
- **Keep the Mac awake.** On a laptop: System Settings → Battery → Options → **Prevent automatic sleeping on power adapter when the display is off**. On a desktop Mac: System Settings → Energy → **Prevent automatic sleeping when the display is off**. A closed laptop sleeps anyway, unless it is connected to a display.

If runs fail because memory runs out, give Docker more of it (Docker Desktop: Settings → Resources), or lower **Parallel runs** or **Parallel browsers** in Settings → Runs. Parallel runs is 3 by default here; parallel browsers follows the memory Docker has, one per 2 GB.

## Use it from your phone

Phone access is off at first, for security. It opens the app to every device on the same network, and an office or café network has other people's devices on it. They would still need the login token, but a live preview of a prototype needs none while it runs.

1. Look up your Mac's local hostname: System Settings → General → Sharing, at the bottom. It ends in `.local`.
2. Put two lines into a file named `.env` next to `compose.yaml`, with your hostname:

   ```sh
   COMPOSE_PROFILES=phone
   SPRINTMIND_PHONE_HOST=my-mac.local
   ```

3. Run `docker compose up -d`.
4. The app makes a certificate of its own for HTTPS, which your phone has to trust once. Copy it out and send it to the phone, with AirDrop for example:

   ```sh
   docker compose cp phone:/data/caddy/pki/authorities/local/root.crt sprintmind.crt
   ```

   On an iPhone, install the profile in Settings, then turn it on under Settings → General → About → **Certificate Trust Settings**. On Android, look for **Install a certificate → CA certificate** in the security settings.
5. Print the sign-in link and open it on the phone:

   ```sh
   echo "https://my-mac.local:7743/#/login?token=$(docker compose exec -T app cat /var/lib/sprintmind/login-token)"
   ```

Add the app to the home screen to get push notifications on an iPhone. To switch phone access off, run `docker compose rm -sf phone`, remove the two lines from `.env`, and run `docker compose up -d`.

## Updates

The app updates itself. Every 10 minutes it looks for a new commit on `main` of this repository. When there is one, it waits until no agent is working, builds the new version, switches to it and checks that it works. If it does not, the version before it comes back, and you get a push notification ([how](updates.md#how-updates-flow)).

```sh
docker compose exec app /nix/var/nix/profiles/sprintmind/bin/sprintmind-update   # look for an update now
docker compose exec app rm /nix/var/sprintmind/failed-rev                        # try a failed version again
```

`compose.yaml` does not update itself. To get a newer one, download it again and run `docker compose up -d`. Your board stays. If the first start never finished, run `docker compose down -v` before that; there is no board to lose yet.

To follow a fork or a branch, set `SPRINTMIND_FLAKE` in `.env`, for example `SPRINTMIND_FLAKE=github:you/sprintmind`, and run `docker compose up -d`.

## Remove it

```sh
docker compose down        # stops it; the board stays
docker compose down -v     # stops it and deletes everything: the board, the keys and the app
```

There is no backup. The board is in the Docker volume `sprintmind_data`.

## How safe it is

Every agent runs in a sandbox of its own inside the container ([ADR 0003](adr/0003-bubblewrap-per-run.md)), and never sees a GitHub token. For that sandbox, the container runs without some of Docker's usual limits ([ADR 0023](adr/0023-the-container-installs-and-updates-itself-with-nix.md)) and with one extra right, `MAC_OVERRIDE`, which only the script that starts the app uses ([ADR 0024](adr/0024-the-app-starts-under-ubuntus-podman-profile.md)). The app and its agents run without any right of that kind. Docker Desktop's Enhanced Container Isolation may not allow the sandbox; it has not been tried.

## When the sandbox cannot start

Ubuntu 24.04 and later let a program create a user namespace, which every sandbox needs, only when Ubuntu has an AppArmor profile that allows it. What counts is the Linux that Docker runs on:

| Where Docker runs                                 | Its Linux    |
| ------------------------------------------------- | ------------ |
| Colima, on a Mac                                  | Ubuntu 24.04 |
| Lima with the `docker-rootful` template, on a Mac | Ubuntu 26.04 |
| A Linux computer with Ubuntu                      | that Ubuntu  |

The app gets around this by itself: where its sandbox does not start, it starts under the profile that Ubuntu has for Podman. It changes no setting of your computer or of Docker's Linux.

If a run still ends with "the sandbox every agent runs in cannot start", the agent did not run. `docker compose logs app` shows the same text. Try this, in this order:

1. Get the newest `compose.yaml` ([Updates](#updates)). Ubuntu 25.10 and later need the one with `MAC_OVERRIDE`.
2. Switch the limit off. This allows user namespaces to every program on that Linux, until it restarts:

   ```sh
   colima ssh -- sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0   # Colima on a Mac
   sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0                 # on a Linux computer
   ```

   Then send the message again, or retry the ticket. The app does not have to restart.

Rootless Docker, such as Lima's `docker` template, has not been tried.

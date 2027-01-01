# How Sprintmind updates itself

Sprintmind follows the `main` branch of this repository by itself, in the
[VM on a homelab](homelab.md) and in [Docker](self-host.md). Merge to `main`,
and every server installs the new version once its running agents finish, goes
back by itself if the new version is unhealthy, and keeps only the last few
versions on its disk.

## How updates flow

In the VM, `services.sprintmind.autoDeploy` adds the `sprintmind-auto-deploy`
timer (every `interval`, default 10 min). Each run:

1. resolves the flake's latest revision (`nix flake metadata --json --refresh`)
   and compares it with the running system's `configurationRevision`
   (`nixos-version --configuration-revision`; the flake sets it from
   `self.rev`). Equal → nothing to do. A revision that failed before is skipped.
2. `POST /api/drain {"drain":true}` so no new agent runs start, then polls
   `GET /api/idle` every 30 s until it is `{"idle":true}`. After
   `maxWaitHours` (default 6) it undrains and tries again next time.
3. `nixos-rebuild switch --flake <locked url>#vm` — the exact revision
   resolved in step 1.
4. `sprintmind healthcheck` up to `healthRetries` times (6 s apart). On
   failure: `nixos-rebuild switch --rollback`, the revision is remembered as
   failed, and the app is checked again. Once the rollback succeeded, the
   failed version is deleted, so it never takes one of the places below.
   The app sends a push notification ("The app could not update itself" in
   Settings → Notifications), once per revision; also when step 3 could not
   build one.
5. `POST /api/drain {"drain":false}`.
6. Keeps the running app version and the `keepVersions` (default 3) before
   it, so the server can always roll back that far, and deletes the older
   ones (`nix-env --delete-generations +<keepVersions + 1>`, `+4` by
   default) after a healthy deploy, when the check found nothing new, when it
   skipped a failed revision, and when the build failed before anything was
   switched. How old a version is never matters. When a version was deleted, `nix-store --gc`
   removes the store files nothing uses any more. A failure here is only
   logged. The weekly `nix.gc` of the VM deletes no versions; it only
   collects unused store files.

The container of a Docker server runs the same script every 10 minutes, with the
defaults above. There, a version of the app is a Nix profile of its own, and
switching to one restarts the app, not the container
([ADR 0023](adr/0023-the-container-installs-and-updates-itself-with-nix.md)).

## Commands

In the VM (`ssh root@sprintmind`):

```sh
journalctl -u sprintmind-auto-deploy       # what it did and why
systemctl start sprintmind-auto-deploy     # deploy now
rm /var/lib/sprintmind-deploy/failed-rev   # retry a revision that failed
nix-env -p /nix/var/nix/profiles/system --list-generations  # the app versions kept
```

For Docker, see [Updates](self-host.md#updates) in its guide.

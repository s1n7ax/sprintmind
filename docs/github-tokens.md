# GitHub tokens

GitHub tokens live in the app ([ADR 0009](adr/0009-github-tokens-live-in-the-app.md)).
Add one fine-grained token per owner — one for your own repositories, one per
organization — in **Settings → GitHub tokens**: paste it, and it works at once,
from the phone, with no redeploy and no SSH. The app reads the token's owner,
repositories and expiry date from GitHub and refuses a token GitHub rejects.
Each project then uses the token that reaches its repository, chosen by the
repository's owner; **Add project** lists every repository of every token,
and **New project** creates a new repository under one of the tokens' owners
(see [the permission it needs](#token-permissions-and-repository-settings)).

- **Expiry.** About a week before a token expires, and again when GitHub
  starts rejecting one (revoked or expired), the app sends a push
  notification ("GitHub token problems" in Settings → Notifications) and
  marks the token "not working". Create a new token, add it, and remove the
  old one.
- **Owner.** GitHub also lists public repositories of other owners for a
  fine-grained token. The app takes the owner of the private repositories the
  token reaches as the token's owner, and leaves the other owners' out. A token
  that reaches no private repository gets the owner most of its repositories
  belong to.
- **Several tokens for one repository.** When GitHub refuses one for a missing
  permission, the app tries the next.
- **Repositories granted later** are picked up when **Add project** opens and
  by the daily check.
- **No token for an owner.** Its projects stay on the board; their runs and
  GitHub actions fail with "no GitHub token reaches <owner> — add one in
  Settings".
- **Updates.** Tokens are stored in the app's database in the data folder,
  which updates keep. A new server starts with an empty database: paste the
  tokens again.
- **The old `githubTokenFile`.** A NixOS server that still sets
  `services.sprintmind.githubTokenFile` keeps working: on start, the app
  imports that file's token into Settings (once). Once it shows up there, set
  the option to `null` (or remove it) and deploy, then delete the file. While
  the option is set, the service does not start without the file.

## Token permissions and repository settings

Agents never get a token. But CI on GitHub runs whatever code they push, so set up each repository so that CI cannot do what the app forbids, such as merging or pushing to the default branch.

Each fine-grained token has one resource owner (you or an organization) and should be limited to the repositories you add as projects. It needs these repository permissions:

- **Contents:** read and write (push ticket branches).
- **Pull requests:** read and write.
- **Issues:** read and write.
- **Commit statuses:** read.
- **Actions:** read (CI results and logs).
- **Metadata:** read.

**What a fine-grained token cannot see.** GitHub offers no permission for check runs on fine-grained tokens, so on a private repository it refuses them. The app then reads the GitHub Actions jobs and the commit statuses instead. Checks from other services (Vercel, for example) stay invisible unless the service also reports a commit status: the ticket goes on without them, and its pull request says so. Public repositories are not affected. When a token lacks a permission that is needed to read CI, the waiting ticket names the token and the permission, and goes on by itself once you grant it.

Do **not** grant **Workflows**: without it, GitHub rejects any push that changes `.github/workflows`. The app also refuses agent pushes that touch `.github/`.

**New project** creates the repository with a token of the owner you pick, so that token also needs **Repository creation:** read and write. Add it only to the tokens you create projects with; the others stay as they are. It creates repositories under the token's owner and changes nothing else. In an organization, an owner must approve a token with this permission before it works. Without the permission, New project says which token lacks **Repository creation**, and nothing is created. New project does not use **Administration**, so it does not change the new repository's settings: it lists the ones below that are left to do, each with a link. A token limited to selected repositories may not reach a repository it created; New project then says so, with a link to the token on GitHub, and the project's tickets cannot start until you give the token access to it.

In each repository:

- **Settings → Actions → General → Workflow permissions:** choose **Read repository contents** (a read-only `GITHUB_TOKEN`), and leave "Allow GitHub Actions to create and approve pull requests" off.
- **Settings → Branches:** protect the default branch. Require a pull request, and do not let the Actions bot bypass the rule.

The Sprintmind repository itself also needs an Actions secret. The `update-flake-lock` job in `.github/workflows/daily.yml` opens a pull request when nixpkgs has an update, and the setting above stops the built-in `GITHUB_TOKEN` from doing that. Give the job its own token:

1. [Create a fine-grained token](https://github.com/settings/personal-access-tokens/new) limited to the Sprintmind repository, with **Contents:** read and write and **Pull requests:** read and write. Do not reuse a token from the app: those have more permissions than this job needs.
2. In the repository, open **Settings → Secrets and variables → Actions** and add the token as a repository secret named `FLAKE_LOCK_TOKEN`.

The app does not track this token, so it does not warn you before the token expires. Replace the secret's value with a new token before then; with an expired token, the job fails when it tries to open or update the pull request.

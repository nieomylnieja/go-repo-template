# go-repo-template

Repository [template](https://docs.github.com/en/repositories/creating-and-managing-repositories/creating-a-repository-from-a-template)
for creating new Go projects!

## Bootstrap

Click `Use this template` button and voila!
![2024-10-05_22-53](https://github.com/user-attachments/assets/ae397fc7-5fa5-49df-94c1-314572a223d8)

After you're done, run the interactive bootstrap CLI:

```shell
just bootstrap
```

The CLI will guide you through an interactive form to configure your new project:

- **GitHub Account Name**: The GitHub account or organization that owns this repository
- **Repository Name**: The name of your new repository
- **Include Binary Support?**:
  Whether to include GoReleaser configuration and binary build workflows
- **Include Versioning Support?**:
  Whether to include release drafter, automated versioning workflows,
  and release-note checks for `feat:` and `fix:` pull requests
- **Set GitHub Release Secrets?**:
  Optionally store supplied personal access tokens as the required GitHub
  Actions release secrets with the GitHub CLI.
- **Reset Git History and Push?** Defaults to No. Choose Yes to replace the
  current branch locally and on `origin` with one bootstrap commit. Start with
  a clean checkout and set `origin` to the GitHub repository selected in the form.
- **Copy GitHub Repository Protections?** Defaults to No. Choose Yes to copy
  repository rulesets and classic branch protection from the source template.
  If you reset history, bootstrap applies protections after the push.
- **Copy GitHub Repository Settings?** Defaults to No. Choose Yes to copy
  repository defaults, labels, topics, and Actions policies from the template.
  If you reset history, bootstrap applies these settings after the push.
- **Enable Renovate?** Defaults to No. Choose Yes to add this repository to an
  existing Renovate installation or open GitHub to install the app.
- **Enable Renovate Approve?** Defaults to No. Choose Yes to add this repository
  to the separate app that approves Renovate PRs with automerge enabled.

### GitHub repository protections

Sign in to `gh` with access to the template's ruleset bypass lists and
permission to create rules on the new repository. Bootstrap uses GitHub's
template link to find the source. It skips existing rulesets with the same name
and classic rules with the same branch pattern. GitHub must support the copied
rules and referenced actors on the destination. Configure classic merge queues
separately because GitHub's API omits that setting from classic rules.

Set `BOOTSTRAP_COPY_PROTECTIONS=true` when you run bootstrap with
`BOOTSTRAP_ACCOUNT` and `BOOTSTRAP_REPO` in the environment.
To copy or retry protections after bootstrap finishes, run from a checkout
of the template and set `BOOTSTRAP_COPY_PROTECTIONS=only`. Use the destination
account and repository names in both cases.

### GitHub repository settings

Sign in to `gh` with permission to administer the template and edit repository
settings, Actions policies, and labels on the destination.
Fine-grained tokens and GitHub App tokens need `Administration: write` on both
repositories, including for policy reads on the template.
Without this access, configure the [PR labeling policy](#pr-labeling-policy)
manually on the destination.
Bootstrap uses GitHub's template link to find the source.

- Copies merge methods and their default commit title and message formats.
  It also copies auto-merge, pull request branch updates, deletion of merged
  branches, web commit signoff, and who can open pull requests.
  It copies feature toggles for issues, pull requests, projects, the wiki, and discussions.
- Changes the default branch if the template's default branch exists on the
  destination.
- Adds missing labels and topics. For labels with matching names, it updates
  the color and description. It keeps destination-only labels and topics.
  If the combined topic list exceeds GitHub's limit, bootstrap reports an error.
- Copies Actions permissions and the requirement to pin actions to a commit SHA.
  For templates with Actions enabled, it also copies the selected actions
  allowlist, workflow token permissions, and permission for workflows to approve
  pull requests. It copies fork pull request policies when both repositories are
  public or both are private. GitHub enforces organization policies on the destination.
- Copies repository-owned Actions execution policies, including event allowlists
  and workflow path conditions. It keeps existing policies with matching names
  and does not duplicate inherited organization or enterprise policies.

Set `BOOTSTRAP_COPY_SETTINGS=true` when you run bootstrap with `BOOTSTRAP_ACCOUNT`
and `BOOTSTRAP_REPO` for the destination. To copy or retry settings after
bootstrap finishes, run the CLI from a checkout of the template and set
`BOOTSTRAP_COPY_SETTINGS=only`. You can enable both copy options in one run.
An `only` value skips the local project setup.

## Devbox

This project utilizes [devbox](https://github.com/jetify-com/devbox) in order
to provide a consistent and reliable development environment.
You can however, If you choose so, install the required dependencies manually.

## Project structure

The template includes an example of
[recommended Go project layout](https://github.com/golang-standards/project-layout)
which includes `cmd`, `pkg` and `internal` directories.

## justfile

[justfile](https://github.com/casey/just) provides all the basic utilities
for the development workflow.
Feel free to extend it with additional recipes as you see fit.
The same justfile recipes are used in CI, this ensures consistent results
for both remote and local machines.

You can quickly inspect the recipes of justfile by running either:

```shell
just --list
# or simply
just
```

When writing new recipes, make sure you document them with a `#` comment
directly above the recipe, like so:

```just
# Document me!
new-recipe:
  echo "Hello"
```

## CI

Continuous integration pipelines utilize the same
[justfile](./justfile) recipes which
you run locally within reproducible `devbox` environment.
This ensures consistent behavior of the executed checks
and makes local debugging easier.

## Testing

You can run all unit tests with `just test`.
We also encourage inspecting test coverage during development, you can verify
if the paths you're interested in are covered with `just test-coverage`.

## Releasing binaries

If you decide to ship binaries with the project,
[GoReleaser](https://goreleaser.com/) will require setting up
`GORELEASER_TOKEN` secret.
Use a dedicated fine-grained personal access token scoped to the generated
repository with `Contents: read and write`.
`Metadata: read-only` is included automatically.

## Release Drafter

If you decide to keep release automation, you will need to set up
`RELEASE_DRAFTER_TOKEN` secret.
Use a dedicated fine-grained personal access token scoped to the generated
repository with `Contents: read and write` and
`Pull requests: read-only`.
`Metadata: read-only` is included automatically.

### PR labeling policy

Public repositories need an Actions policy that allows `pull_request_target`
for `.github/workflows/pr-autolabeler.yml`.
See [GitHub's default event policy][pull-request-target-policy].
GitHub copies the template's files but does not copy this repository setting.
Enable [Copy GitHub Repository Settings](#github-repository-settings) during
bootstrap to copy the template's policy.

To configure the policy manually, open **Settings > Actions > Policies**.
Create an active event policy, target only
`.github/workflows/pr-autolabeler.yml`, and allow `pull_request_target`.
Keep this workflow limited to PR metadata and labels.
It must not check out or execute PR code.

Without the policy, labeling fails with
`GitHub restricts pull_request_target on public repositories by default`.
The release draft can still succeed with missing categories or an incorrect
version increment. After applying the policy, repair missing PR labels and
rerun the **Release draft** workflow.

[pull-request-target-policy]: https://docs.github.com/en/actions/reference/security/securely-using-pull_request_target#default-policy-for-pull_request_target

## GitHub release secrets

The bootstrap CLI does not create personal access tokens.
For the least-privilege setup, create separate tokens for GoReleaser and
Release Drafter with the permissions listed above.
When secret setup is enabled, the CLI stores:

- `GORELEASER_TOKEN` from the GoReleaser token,
  when binary support is enabled.
- `RELEASE_DRAFTER_TOKEN` from the Release Drafter token,
  when versioning support is enabled.

You can also store the secrets manually with
[GitHub CLI](https://cli.github.com/):

```shell
gh secret set GORELEASER_TOKEN --repo <github-account-name>/<repo-name>
gh secret set RELEASE_DRAFTER_TOKEN --repo <github-account-name>/<repo-name>
```

## Labels

In order for some automations to work, like
[Release Drafter](https://github.com/release-drafter/release-drafter),
we need a predefined set of labels.
Use the [repository settings option](#github-repository-settings) in bootstrap
to copy the template's labels. For a repository without a GitHub template link,
create the labels separately.
There's a convenience script for that,
located [here](./bootstrap/add-labels.bash).
Run the following:

```shell
./bootstrap/add-labels.bash <github-account-name> <repo-name>
```

If you wish to update existing labels, add `--force` to the `gh label create`
invocation in the script.

## Renovate

This template includes [Renovate](https://docs.renovatebot.com/) configuration
for automated dependency updates.
Renovate will automatically create pull requests to update your dependencies
when new versions are available.

The configuration is located in [.github/renovate.json5](./.github/renovate.json5).

To enable Renovate for your repository:

1. Choose **Enable Renovate?** during bootstrap.
2. Enter the installation ID from the installed Renovate app's settings URL.
   Leave it empty to open the [installation page](https://github.com/apps/renovate/installations/new).
3. If the browser opens, complete installation and grant access to your repository.

API setup requires `gh` authentication with repository admin access and a token
authorized to [add repositories to an app installation](https://docs.github.com/en/rest/apps/installations#add-a-repository-to-an-app-installation).
Use the ID for Renovate installed on the account that owns the repository.
GitHub does not let a standard `gh` login list personal app installations.
API errors stop bootstrap before it changes project files.
Opening the browser leaves Renovate setup pending until you approve access.
If Renovate already has access to all repositories, skip this step.

For setup through the environment, set `BOOTSTRAP_ENABLE_RENOVATE=true` along
with `BOOTSTRAP_ACCOUNT` and `BOOTSTRAP_REPO`. Set
`BOOTSTRAP_RENOVATE_INSTALLATION_ID` to use an existing installation.
If the installation ID is empty, bootstrap opens the installation page.

### Renovate Approve

[Renovate Approve](https://github.com/apps/renovate-approve) submits approving
reviews for Renovate PRs with automerge enabled. It requires its own app
installation and repository access.

Choose **Enable Renovate Approve?** during bootstrap. Enter the installation ID
from the installed Renovate Approve app's settings URL, or leave it empty to
open its [installation page](https://github.com/apps/renovate-approve/installations/new).
If the browser opens, complete installation and grant repository access.
The same API permissions and error handling described above apply to this app.
You can enable it independently when Renovate already has repository access.

For setup through the environment, set `BOOTSTRAP_ENABLE_RENOVATE_APPROVE=true`
with `BOOTSTRAP_ACCOUNT` and `BOOTSTRAP_REPO`. Set
`BOOTSTRAP_RENOVATE_APPROVE_INSTALLATION_ID` to use an existing installation.
This ID is separate from `BOOTSTRAP_RENOVATE_INSTALLATION_ID`.
If the installation ID is empty, bootstrap opens Renovate Approve's
installation page.

## Gitsync

The author of this repository also uses it as a staple/root
for other repositories to follow.
This means things like linter configs or CI/CD workflows in these repositories
are supposed to be kept in sync with **this** repository (with some variations).

This is achieved with a tool called [gitsync](https://github.com/nieomylnieja/gitsync).
Configuration file for the tool is [gitsync.json](./gitsync.json).
The bootstrap script removes it.

In order to see the diff between managed repositories run:

```shell
gitsync -c gitsync.json diff
```

In order to sync the changes for managed repositories run:

```shell
gitsync -c gitsync.json sync
```

## License

The repository template comes with Mozilla Public License 2.0.
Feel free to change the license to any that suits you.

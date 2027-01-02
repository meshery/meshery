---
title: Contributing to Meshery using git
description: How to contribute to Meshery using git
categories: [contributing]
---

## Working by Forking

Just head over to the GitHub page and click the "Fork" button. It's just that simple. Once you've done that, you can use your favorite git client to clone your repo or just head straight to the command line:

## Clone your fork to your local machine

```sh
git clone git@github.com:USERNAME/FORKED-PROJECT.git
```

**Keeping Your Fork Up to Date:**

While this isn't a necessary step, if you plan on doing anything more than just a tiny quick fix, you'll want to make sure you keep your fork up to date by tracking the original "upstream" repo that you forked. To do this, you'll need to add a remote:

## Add 'upstream' repo to list of remotes

```sh
git remote add upstream https://github.com/meshery/meshery.git
```

("meshery" is used as the example repo. Be sure to reference the _actual_ repo you're contributing to e.g. "meshery-linkerd").

## Verify the new remote named 'upstream'

```sh
git remote -v
```

Whenever you want to update your fork with the latest upstream changes, you'll need to first fetch the upstream repo's branches and latest commits to bring them into your repository:

## Fetch from upstream remote

```sh
git fetch upstream
```

## View all branches, including those from upstream

```sh
git branch -va
```

Now, check out your master branch and merge the upstream repo's master branch:

## Checkout your master branch and merge upstream

```sh
git checkout master
git merge upstream/master
```

If there are no unique commits on the local master branch, git will simply perform a fast-forward. However, if you have been making changes on master (in the vast majority of cases you probably shouldn't be - see the next section), you may have to deal with conflicts. When doing so, be careful to respect the changes made upstream.

Now, your local master branch is up-to-date with everything modified upstream.

**Create a Branch** (doing your work)

Whenever you begin work on a new feature or bugfix, it's important that you create a new branch. Not only is it proper git workflow, but it also keeps your changes organized and separated from the master branch so that you can easily submit and manage multiple pull requests for every task you complete.

To create a new branch and start working on it, perform the following flow.

## Check out the master branch - you want your new branch to come from the master

```sh
git checkout master
```

## Create a new branch (give your branch its own simple informative name)

For enhancements use `feature/your_username/issue#` or `feature/your_username/name_of_feature`

For bugs use `bug/your_username/issue#` or `bug/your_username/name_of_bug`

```sh
git branch feature/jdoe/567
```

## Switch to your new branch

```sh
git checkout feature/jdoe/567
```

Now, go to town hacking away and making whatever changes you want to.

## Submitting your changes (a Pull Request)

Before submitting your pull request, you might want to do a few things to clean up your branch and make it as simple as possible for the original repo's maintainer to test, accept, and merge your work.

In the time that you've been working on your changes, if any commits have been made to the upstream master branch, you will need to rebase your development branch so that merging it will be a simple fast-forward that won't require any conflict resolution work.

## Fetch upstream master and merge with your repo's master branch

```sh
git fetch upstream
git checkout master
git merge upstream/master
```

## If there were any new commits, rebase your development branch

```sh
git checkout feature/jdoe/567
git rebase master
```

Now, it may be desirable to squash some of your smaller commits down into a small number of larger more cohesive commits. You can do this with an interactive rebase:

## Rebase all commits on your development branch

```sh
git checkout feature/jdoe/567
git rebase -i master
```

This will open up a text editor where you can specify which commits to squash.

## Run the required Go checks locally

Before you push, run `make verify` from the repository root. It runs the Go checks that CI runs in `go-testing-ci.yml`: gofmt on your changed files, a DCO sign-off check on your commits, `golangci-lint` for the server, `server/tools` and mesheryctl, the ORDER BY lint, and `go test --short`.

Lint, gofmt and DCO only look at your changes, so `make verify` passes on a clean `master`. They compare against `origin/master`; if your upstream remote has a different name, run `make verify VERIFY_BASE=upstream/master`. CI runs the race detector and collects coverage. By default, `make verify` skips both. Run `make verify RACE=1` to enable the race detector locally. CI pins `golangci-lint` v2.12.2, so a different local version can report different findings.

### Optional Go pre-commit checks

To catch formatting and lint errors before committing, install Bash, Go and the
`golangci-lint` version listed above. Run the following once from the root of a
clone that uses Git's default hooks directory. It leaves existing hooks alone.
Changing `core.hooksPath` can disable the DCO hook.

```bash
(
  set -eu
  if git config --get core.hooksPath >/dev/null; then
    echo "A hooks directory is already configured. Use your existing hook manager."
    exit 1
  fi
  hook=$(git rev-parse --git-path hooks/pre-commit)
  if [ -e "$hook" ] || [ -L "$hook" ]; then
    echo "Keep the existing hook at $hook and integrate the checks manually."
    exit 1
  fi
  mkdir -p "$(dirname "$hook")"
  cat > "$hook" <<'HOOK'
#!/usr/bin/env bash
set -eo pipefail

repo_root=$(git rev-parse --show-toplevel)
cd "$repo_root"

if git diff --cached --quiet -- '*.go'; then
  exit 0
fi

# Both tools read the working tree. Avoid checking a different version.
if ! git diff --quiet -- '*.go'; then
  echo "Stash unstaged Go edits or stage the changes you intend to commit." >&2
  exit 1
fi

config="$repo_root/.github/.golangci.yml"

# Format only existing added, copied, modified, or renamed Go files (including testdata fixtures).
git diff --cached --name-only -z --diff-filter=ACMR -- '*.go' |
  while IFS= read -r -d '' file; do
    if [ -f "./$file" ] && [ ! -L "./$file" ]; then
      unformatted=$(gofmt -l "./$file")
      if [ -n "$unformatted" ]; then
        echo "Run gofmt on $file and stage it again." >&2
        exit 1
      fi
    fi
  done

# Collect affected packages across additions, modifications, deletions, and both sides of renames.
seen=$'\n'
git diff --cached --no-renames --name-only -z --diff-filter=ACDMRT -- '*.go' |
  while IFS= read -r -d '' file; do
    case "$file" in
      */*) package=${file%/*} ;;
      *) package=. ;;
    esac
    case "$seen" in
      *$'\n'"$package"$'\n'*) continue ;;
    esac
    seen="${seen}${package}"$'\n'

    # Analyzer fixtures under testdata keep formatting checks above, not ordinary package linting.
    case "$package" in
      testdata|testdata/*|*/testdata|*/testdata/*) continue ;;
    esac

    if [ ! -d "$package" ]; then
      continue
    fi
    has_go=0
    for candidate in "$package"/*.go; do
      if [ -e "$candidate" ] || [ -L "$candidate" ]; then
        has_go=1
        break
      fi
    done
    if [ "$has_go" -eq 0 ]; then
      continue
    fi

    # Reject untracked Go files in affected packages so they cannot mask missing committed sources.
    untracked=$(
      git ls-files --others --exclude-standard -z -- "$package" |
        while IFS= read -r -d '' u; do
          if [ "${u%/*}" != "$u" ]; then
            udir=${u%/*}
          else
            udir=.
          fi
          if [ "$udir" = "$package" ] && [[ "$u" == *.go ]]; then
            printf '%s\n' "$u"
          fi
        done
    )
    if [ -n "$untracked" ]; then
      echo "Stage, remove, or move untracked Go files in $package before committing:" >&2
      printf '%s\n' "$untracked" >&2
      exit 1
    fi

    (
      cd "$package"
      if [ "$package" = server/policies/wasm ]; then
        export GOOS=js GOARCH=wasm
      fi
      golangci-lint run --config="$config" .
    )
  done
HOOK
  chmod +x "$hook"
)
```

If you use Husky (which sets `core.hooksPath` and runs `cd ui && npx lint-staged`
from `ui/.husky/pre-commit`), do not paste the script directly after `cd ui`,
because that skips staged Go files outside `ui/`. Instead, save the script body
between `<<'HOOK'` and `HOOK` to `$(git rev-parse --git-common-dir)/hooks/go-pre-commit`
(inside `.git/`, not `ui/.husky/`), run `chmod +x` on it, and invoke it in a
separate Bash process from the repository root in your local `ui/.husky/pre-commit`
before `lint-staged`:

```sh
(
  cd "$(git rev-parse --show-toplevel)" &&
  bash "$(git rev-parse --git-common-dir)/hooks/go-pre-commit"
) || exit 1
cd ui && npx lint-staged
```

Keep that local edit to `ui/.husky/pre-commit` out of your commits, and do not
change `core.hooksPath`.

The hook skips commits without Go changes. For Go commits it checks formatting
on added or modified files (including `testdata` fixtures), rejects unstaged Go
edits and untracked Go files in affected packages, and lints affected non-`testdata`
packages across additions, modifications, deletions, and both sides of renames
using the repository configuration. It lints `server/policies/wasm` with
`GOOS=js GOARCH=wasm` to match its build constraints. Linting can flag
pre-existing issues in affected packages.

The hook and `make verify` both read the working tree. An untracked file in an
imported package can hide a missing dependency, and deleting a file can break
callers outside the packages checked by the hook. Stage all required sources
and test the commit in a clean checkout. Neither check stages edits.

To remove the hook, follow the steps for your setup.

- **Standalone:** Delete only the `pre-commit` file you created above.
- **Husky:** Run `git worktree list` to find all worktrees. In each worktree
  where you added the Go hook, remove the block from `(` through `) || exit 1`
  from `ui/.husky/pre-commit`. Keep the existing `cd ui && npx lint-staged`
  line in each file. Once no worktree calls the shared script, delete
  `$(git rev-parse --git-common-dir)/hooks/go-pre-commit`.

Linked worktrees normally share `hooks/` files. CI still runs its
own checks.

## Validate with the Quality Gate (No-Mistakes)

These steps target `meshery/meshery`; for another Meshery repository, substitute that repository's parent and fork URLs throughout. Pull requests into `master` need a green no-mistakes run unless every changed path is documentation or the docs website (`docs/**`, the root `CNAME`, and markdown files outside `server/`, `ui/`, `provider-ui/`, `mesheryctl/`, `install/`, and `models/`) or CI (`.github/workflows/**`, `.github/actions/**`, `.github/scripts/**`, and CI config files directly under `.github/`, other than the gate's own files). There is no separate lane for hand-written changes. Run the pipeline on your branch:

```bash
no-mistakes axi run --intent "<brief description of your changes>"
```

The pipeline reviews, tests, checks documentation and lint, then writes the attestation that the `PR must be raised via no-mistakes` check requires into the pull request description. Commit with `git commit -s` so the separate `DCO` check passes. See [Running the pre-landing Quality Gate]({{< ref "project/contributing/_index.md#no-mistakes-quality-gate" >}}) for installation and setup.

## Submitting

Sign off your commits with `git commit -s` for either submission path. Choose the path based on **every file** changed in the pull request.

### Changes that require No-Mistakes

Push your branch through the gate with `git push no-mistakes feature/jdoe/567`. The gate opens the upstream pull request after its checks pass.

Before updating an existing pull request, run `no-mistakes axi status`. If `branch_sync.next_action` asks you to sync, run `no-mistakes axi sync` before editing. Push updates through the same gate remote so the attestation matches the new head commit. An attestation for an older commit fails the merge check.

### Documentation, website, and CI changes

If every changed path is in the exempt scope described above, push the branch to your fork. In a standard fork clone, `origin` points to your fork. If gate setup repointed `origin` to `meshery/meshery`, use the separate `fork` remote. If needed, add it with `git remote add fork git@github.com:USERNAME/meshery.git`, then run `git push fork feature/jdoe/567`. Check `git remote -v` before pushing.

Open a pull request on GitHub with `meshery/meshery:master` as the **base** and your fork branch as the **compare** branch. A pull request that also changes a non-exempt path uses the No-Mistakes path above.

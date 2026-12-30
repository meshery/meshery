---
title: Contributing
display_title: false
categories: [contributing]
display-suggested-reading: false
description: How to contribute to the Meshery project and any of its components.
---
# Contributing 

Please do! Thanks for your help! 🎈 Meshery is community-built and welcomes collaboration. Contributors are expected to adhere to the [CNCF's Code of Conduct](https://github.com/meshery/meshery/blob/master/CODE_OF_CONDUCT.md).

## General Contribution Flow

Meshery and its various architectural components are written in different languages, including Golang, JavaScript (React.js and Next.js). To make building, testing, and the experience of contributing consistent across all Meshery components, a `Makefile` is included in every repository. These `make` targets are what you will use to build, run, test, and document.

To contribute to Meshery, please follow this basic fork-and-pull request [gitflow]({{< ref "project/contributing/contributing-gitflow.md" >}}).

<details>
<summary>Adding your sign-off on commits (Developer Certificate of Origin)</summary>
<ul>
<li>
To contribute to this project, you must agree to the Developer Certificate of
Origin (DCO) for each commit you make. The DCO is a simple statement that you,
as a contributor, have the legal right to make the contribution.
</li>

<li>
See the <a href="https://developercertificate.org"> DCO </a> file for the full text of what you must agree to
and how it works <a href="https://github.com/probot/dco#how-it-works">here</a>.
To signify that you agree to the DCO for contributions, you simply add a line to each of your
git commit messages:

<pre><code>
Signed-off-by: Jane Smith <jane.smith@example.com>
</code></pre></li>

<li>
In most cases, you can add this signoff to your commit automatically with the
<code>-s</code> or <code>--signoff</code> flag to <code>git commit</code>. You must use your real name and a reachable email
address (sorry, no pseudonyms or anonymous contributions). An example of signing off on a commit:

<pre><code>$ git commit -s -m "my commit message w/signoff"</code></pre>
</li>

<li>
To sign off without typing <code>-s</code> each time, you may add these aliases to your global <code>.gitconfig</code> and use <code>git cm</code> and <code>git amend</code>. Git ignores an alias that has the same name as a built-in command, so a plain <code>git commit</code> cannot be made to sign off this way:

~/.gitconfig

<pre><code>
[alias]
  amend = commit -s --amend
  cm = commit -s -m
</code></pre>

Or you may configure your IDE, for example, VSCode to automatically sign-off commits for you:<a href="https://user-images.githubusercontent.com/7570704/64490167-98906400-d25a-11e9-8b8a-5f465b854d49.png" ><img src="https://user-images.githubusercontent.com/7570704/64490167-98906400-d25a-11e9-8b8a-5f465b854d49.png" width="50%"/></a>

</li>

<li>
The repository's <code>commit-msg</code> hook in <code>ui/.husky/</code> rejects
unsigned commits locally when installed. In a Git checkout, both <code>make ui-setup</code>
and running <code>npm install</code> or <code>npm ci</code> directly in <code>ui/</code>
can attempt to install the hook through npm's <code>prepare</code> script. Hook setup is
optional; set <code>HUSKY=0</code> before installing to skip it.
</li>

<li>
The hook applies the same rules as the DCO check: merge commits are exempt, and at least
one <code>Signed-off-by</code> trailer must name the author or committer. If the hook
rejects a commit, nothing was committed. Run <code>git rev-parse --git-path COMMIT_EDITMSG</code>
to find the saved message in a regular checkout or linked worktree. Use the path Git returns
rather than the hook's <code>.git/COMMIT_EDITMSG</code> hint, which can be wrong for linked
worktrees. Before retrying, copy the draft to a
separate file outside the working tree. Keep only the intended commit message, removing
any Git-generated comments and verbose diff. Then run
<code>git commit -s -F "path/to/copied-message"</code>, substituting the path to your copy.
</li>

<li>
Treat the hook as a safety net rather than a guarantee. Git runs the hooks selected by
<code>core.hooksPath</code>; another tool can redirect that setting to a directory that
does not include this hook. Always commit with <code>-s</code> rather than relying on
the hook to notice.
</li>

<li>
To sign off a commit you have already written but have <em>not</em> pushed:

<pre><code>$ git commit --amend -s --no-edit</code></pre>

Once the branch is pushed, amending reaches only its tip, and a DCO failure usually names more
than one commit. Meshery accepts individual DCO remediation commits, so the preferred repair
rewrites nothing: the author of each unsigned commit adds one more commit, signed off with
<code>git commit -s</code>, whose message has a line per unsigned commit. If there is nothing
to stage, create the empty commit with <code>git commit --allow-empty -s</code> instead - a
plain <code>git commit -s</code> refuses an empty commit - then push it:

<pre><code>I, Jane Smith &lt;jane.smith@example.com&gt;, hereby add my Signed-off-by to this commit: &lt;full sha&gt;</code></pre>

A rebase gives every replayed commit a new SHA, so a remediation commit that names the old
SHA no longer covers the unsigned commit. Create the remediation commit only after the branch
reaches its final base, name the full SHA as it appears on the branch, and recreate the
remediation commit after any later rebase.

Only a commit's own author can sign for it; a remediation commit from someone else is not
accepted. Use the unsigned commit's own name and email, both as the remediation commit's
author and in the sign-off line: if your Git identity has changed since the unsigned commit,
the DCO check will not match a remediation signed with the new identity.
</li>

<li>
Alternatively, when the branch is yours alone, sign off every commit the pull request carries
and replace the pushed branch:

<pre><code>$ git rebase &lt;base-branch&gt; --signoff
$ git push --force-with-lease</code></pre>

That rewrites the branch, so settle it first with anyone else working on it, and with any
automation that is tracking the branch by commit hash - a force push moves the tip out from
under both.
</li>

<li>
<code>git rebase --signoff</code> stamps whoever runs it, which leaves the DCO check red on a branch
that carries more than one author's commits and costs a second force push. DCO wants a sign-off
naming each commit's <em>author</em>, so derive it per commit. A sign-off is the author's own
certification of the DCO. Use this only when every author of a commit in the rebase range has
agreed to sign off, because the command amends every commit in that range:

<pre><code>$ git rebase &lt;base-branch&gt; --exec 'git commit --amend --no-edit --allow-empty --trailer \
    "Signed-off-by=$(git log -1 --pretty="%an &lt;%ae&gt;")"'</code></pre>

This needs Git 2.32 or newer, the release that added <code>git commit --trailer</code>; check with
<code>git --version</code> first. On an older Git the rebase stops at the first commit with an
unknown-option error. Run <code>git rebase --abort</code> to return to the branch as it was, upgrade
Git, and start the rebase again.

The rebase replays the range as linear commits and does not recreate merge commits, so a change
that exists only in a merge commit (a manual conflict resolution, say) is lost when you force-push.
Before you run it, list the merges in the range and check each for manual changes:

<pre><code>$ git rev-list --merges &lt;base-branch&gt;..HEAD</code></pre>

Keep any such changes before you force-push, or use a repair method that preserves the merge
commits.
</li>
</ul>
</details>

<details id="no-mistakes-quality-gate">
<summary>Running the pre-landing Quality Gate (No-Mistakes)</summary>
<div>
<p>
Meshery enforces the <a href="https://github.com/kunchenguid/no-mistakes">no-mistakes</a> quality gate on all code contributions (UI, server, CLI, schemas, and configurations). The gate validates code review, tests, documentation parity, and linting in isolated, disposable worktrees before changes reach GitHub, satisfying the <code>PR must be raised via no-mistakes</code> CI status check.
</p>

<h4>1. Install No-Mistakes</h4>
Install the CLI tool on your local development system:
<ul>
<li><strong>macOS / Linux:</strong>
<pre><code>curl -fsSL https://raw.githubusercontent.com/kunchenguid/no-mistakes/main/docs/install.sh | sh</code></pre>
</li>
<li><strong>Windows (PowerShell):</strong>
<pre><code>irm https://raw.githubusercontent.com/kunchenguid/no-mistakes/main/docs/install.ps1 | iex</code></pre>
</li>
<li><strong>Via Go:</strong>
<pre><code>go install github.com/kunchenguid/no-mistakes/cmd/no-mistakes@latest</code></pre>
</li>
</ul>
<p>For other installation options, refer to the <a href="https://kunchenguid.github.io/no-mistakes/start-here/installation/">official installation guide</a>.</p>

<h4>2. Check Prerequisites</h4>
Verify your local environment with the built-in diagnostic tool:
<pre><code>no-mistakes doctor</code></pre>
<p>
This checks for:
</p>
<ul>
<li><strong>Git:</strong> Required for repository and branch operations.</li>
<li><strong>Supported Agent Runner:</strong> Claude Code, Codex, Copilot, Antigravity (<code>agy</code>), etc.</li>
<li><strong>GitHub CLI (<code>gh</code>):</strong> Required for opening pull requests and monitoring CI. Run <code>gh auth login</code>, then confirm with <code>gh auth status</code>. Doctor checks only that <code>gh</code> is installed.</li>
</ul>

<h5 id="no-mistakes-free-agents">Choosing an agent (including free options)</h5>
<p>
The gate needs one agent runner to drive its review, test, and document steps. You do not need a paid Claude Code, Codex, or Copilot plan: no-mistakes also supports agents you can run for free. Set the agent in <code>~/.no-mistakes/config.yaml</code> (on Windows, <code>~</code> is your user folder, so <code>%USERPROFILE%\.no-mistakes\config.yaml</code>); with the default <code>agent: auto</code>, no-mistakes picks the first supported agent it finds installed.
</p>
<ul>
<li><strong>Antigravity CLI:</strong> Install it with the official installer (see <a href="https://antigravity.google/docs/cli/install">Antigravity CLI installation</a>):
<pre><code># macOS and Linux
curl -fsSL https://antigravity.google/cli/install.sh | bash

# Windows (PowerShell)
irm https://antigravity.google/cli/install.ps1 | iex</code></pre>
Run <code>agy</code> once: on first launch it opens your browser to sign in with your Google account. Then select it in the config:
<pre><code>agent: antigravity</code></pre>
If <code>agy</code> is not found after installing, add the installer's directory to your <code>PATH</code> (<code>~/.local/bin</code> on macOS and Linux, <code>%LOCALAPPDATA%\agy\bin</code> on Windows). Do not set <code>model</code> or <code>effort</code> for <code>antigravity</code> under <code>agent_config</code>: no-mistakes cannot pass them to <code>agy</code> and rejects that config.
</li>
<li><strong>OpenCode with a local model or a free-tier API:</strong> Install <a href="https://opencode.ai">OpenCode</a> and configure a provider in OpenCode itself, either a local model served by Ollama or a provider with a free tier. Then select it and pin a model in <code>provider/model</code> form (a bare model name is refused):
<pre><code>agent: opencode
agent_config:
  opencode:
    model: ollama/qwen3:8b</code></pre>
For a local model, pull it and keep Ollama running before the gate starts (for example, <code>ollama pull qwen3:8b</code>), so the gate does not fail on its first call to the model. On free-tier APIs, choose a lightweight model and keep each change small; long reviews on large diffs are the usual cause of <code>429</code> rate-limit failures.
</li>
</ul>
<p>
Run <code>no-mistakes doctor</code> again to confirm the agent is detected. Whichever agent you use, the order matters: sync your branch with <code>master</code> first, make sure every commit carries <code>Signed-off-by</code>, and run the gate last. Pushing anything after the run, including GitHub's <strong>Update branch</strong> button, moves the head past the attestation and the check fails until you re-run. For every option, see the no-mistakes <a href="https://kunchenguid.github.io/no-mistakes/reference/global-config/">global config reference</a>.
</p>

<h4>3. Initialize the Meshery Repository</h4>
Navigate to your local Meshery repository and initialize the local quality gate with your GitHub fork. Point <code>origin</code> at the parent repository first: if you cloned your fork (the gitflow guide's layout), <code>no-mistakes init</code> refuses rather than opening pull requests against your own fork. Run <code>git remote set-url origin git@github.com:meshery/meshery.git</code>, then pass your fork with <code>--fork-url</code>:
<pre><code>cd meshery
git remote set-url origin git@github.com:meshery/meshery.git
no-mistakes init --fork-url git@github.com:YOUR_USERNAME/meshery.git</code></pre>
<p>
This registers the local <code>no-mistakes</code> remote, prepares isolated worktrees, and starts the background daemon.
</p>

<h5 id="no-mistakes-signoff">Signing off the pipeline's own commits</h5>
<p>
The pipeline commits its own fixes, such as <code>no-mistakes(document)</code>, under your Git identity but without a <code>Signed-off-by</code> trailer, so the <code>DCO</code> check fails on them. To have your sign-off added to those commits for Meshery only, put this in your own <code>~/.no-mistakes/config.yaml</code> (no-mistakes 1.88.0 or later) once, with the exact name and email from <code>git config user.name</code> and <code>git config user.email</code>:
</p>
<pre><code>repository_overrides:
  https://github.com/meshery/meshery.git:
    commit:
      trailers:
        - "Signed-off-by: Jane Smith &lt;jane.smith@example.com&gt;"</code></pre>
<p>
This certifies the <a href="https://developercertificate.org/">Developer Certificate of Origin</a> for the pipeline's commits in your name, so set it yourself and review what the pipeline commits. It belongs in your personal file: a repository-wide setting would sign everyone's commits as one person. It covers the review, test, document, lint, and CI repair commits. A commit the pipeline makes another way, such as a conflict resolution, can still need the remediation commit described under Troubleshooting. Upstream tracks signing by default in <a href="https://github.com/kunchenguid/no-mistakes/issues/620">no-mistakes#620</a>.
</p>

<h4>4. Commit and Run the Quality Gate</h4>
<ol>
<li>Create your feature branch:
<pre><code>git checkout -b feature/your-feature</code></pre>
</li>
<li>Make your changes and commit them with DCO sign-off:
<pre><code>git commit -s -m "type(scope): descriptive commit message"</code></pre>
</li>
<li>Run the pipeline on your branch:
<pre><code>no-mistakes axi run --intent "&lt;brief description of your changes&gt;"</code></pre>
</li>
</ol>
<p>
You can also push the branch through the gate directly with <code>git push no-mistakes feature/your-feature</code>.
</p>

<h4>5. Monitor Pipeline Progress</h4>
<p>
Run <code>no-mistakes</code> to watch the pipeline and respond to approval requests; <code>no-mistakes status</code> shows a summary.
</p>
<p>
The automated pipeline executes 9 structured stages:
</p>
<ol>
<li><strong>Intent:</strong> Analyzes the purpose and scope of your changes.</li>
<li><strong>Rebase:</strong> Rebases onto the latest upstream branch.</li>
<li><strong>Review:</strong> Evaluates code styling and safety rules.</li>
<li><strong>Test:</strong> Scopes and runs baseline tests.</li>
<li><strong>Document:</strong> Checks documentation parity and identifies gaps.</li>
<li><strong>Lint:</strong> Runs repository linters.</li>
<li><strong>Push:</strong> Pushes validated commits to your remote fork.</li>
<li><strong>PR:</strong> Creates or updates the pull request.</li>
<li><strong>CI:</strong> Monitors remote GitHub Actions workflows.</li>
</ol>

<h4>6. Pull Request Attestation &amp; Requirements</h4>
<ul>
<li><strong>Attestation Matching:</strong> The CI check <code>PR must be raised via no-mistakes</code> verifies that the pull request description contains a valid attestation matching the current <code>head_sha</code> and that <code>review</code>, <code>test</code>, and <code>document</code> steps are marked <code>completed</code>. After pushing new commits, re-run the gate so the attestation covers the new head; an attestation for an older commit fails the check. Before a follow-up commit, run <code>no-mistakes axi status</code> and follow its <code>branch_sync.next_action</code>: when it says <code>sync</code>, run <code>no-mistakes axi sync</code> first, since the gate may have advanced the published branch past your local copy.</li>
<li><strong>Separate DCO Check:</strong> All commits must include a sign-off trailer (<code>git commit -s</code>) to satisfy GitHub's independent <code>DCO</code> status check.</li>
<li><strong>Exempt Paths:</strong> Pull requests are automatically exempt from the pipeline requirement only when every changed path is documentation or the docs website (<code>docs/**</code>, root <code>CNAME</code>, and markdown files outside <code>server/</code>, <code>ui/</code>, <code>provider-ui/</code>, <code>mesheryctl/</code>, <code>install/</code>, and <code>models/</code>) or CI (<code>.github/workflows/**</code>, <code>.github/actions/**</code>, <code>.github/scripts/**</code>, and CI config files directly under <code>.github/</code>). The gate's own workflows and classifier are never exempt.</li>
</ul>

<h4>7. Troubleshooting Common Pitfalls</h4>
<ul>
<li><strong>Sparse / Partial &amp; Shallow Clones:</strong> Shallow clones fail when pushing to the local gate repository with <code>shallow update not allowed</code>. Unshallow history first (<code>git fetch --unshallow</code>), and note that blobless partial clones (<code>--filter=blob:none</code>) trigger large promisor fetches when pushing to an empty local gate bare repository.</li>
<li><strong>Native Windows vs. WSL2 / Linux Codespaces:</strong> Running <code>no-mistakes</code> natively on Windows can fail on long-path worktrees and runner invocation (see <a href="https://github.com/meshery/meshery/issues/24674">#24674</a>). Use <strong>WSL2</strong> or a <strong>Linux GitHub Codespace</strong> for a reliable run. If you must run natively:
<ul>
<li>Enable long paths in both your clone and the gate repository before the first run (<code>git config core.longpaths true</code>); without it, worktree creation fails with <code>Filename too long</code>.</li>
<li>Keep about 15 GB free on the drive: the gate repository and each run's worktree hold a full copy of the repository, and worktree setup alone can take 10 minutes or more.</li>
<li>Keep the daemon in its own long-lived terminal (<code>no-mistakes daemon run</code>); a daemon spawned by a short-lived command can exit with it and fail the run.</li>
</ul>
</li>
<li><strong>GitHub Codespaces <code>HTTP 403</code> in <code>step pr</code>:</strong> Fork Codespaces inject an ambient <code>GITHUB_TOKEN</code> that overrides <code>gh auth login</code>, causing <code>step pr</code> to fail with <code>gh: Resource not accessible by integration (HTTP 403)</code>. Unset <code>GITHUB_TOKEN</code> and export your authenticated CLI token before running the gate:
<pre><code>unset GITHUB_TOKEN
export GH_TOKEN="$(gh auth token)"</code></pre>
If the daemon was already running, restart it so it picks up the new environment (<code>no-mistakes daemon restart</code>); wait until no runs are pending or running first, or use <code>--when-idle</code> to schedule the restart, and do not force it while runs are active.
</li>
<li><strong>Force-Pushing After the Gate (<code>remote_rewritten</code>):</strong> Rebasing, including <code>git rebase --signoff</code>, and force-pushing to your fork after the gate has finished gives the pull request a new head commit. The attestation still names the old one, so <code>PR must be raised via no-mistakes</code> fails, and the gate still tracks the old head. Run <code>no-mistakes axi status</code> and follow <code>branch_sync.next_action</code>:
<ul>
<li><code>recover_remote_rewritten</code>: run <code>no-mistakes axi sync --recover</code>. This points the gate at the head you pushed. It does not move your branch or update the attestation.</li>
<li><code>adopt_published</code>: run <code>no-mistakes axi sync --adopt-published</code>. This updates the gate's copy of your branch to the head you pushed.</li>
</ul>
Check <code>no-mistakes axi status</code> again and follow any further action it reports, then re-run <code>no-mistakes axi run --intent "&lt;brief description of your changes&gt;"</code> so the attestation covers the new head. Do not force-push to the <code>no-mistakes</code> remote. To fix a missing sign-off without rewriting the branch, add a DCO remediation commit as described in the next item.
</li>
<li><strong>Pipeline Commits &amp; DCO Sign-off:</strong> Commits generated automatically by pipeline steps (such as <code>no-mistakes(document)</code>) do not include a <code>Signed-off-by</code> trailer unless you <a href="#no-mistakes-signoff">configure your sign-off</a>, and can trigger a <code>DCO</code> check failure. Configure it first, so that the next run does not add another unsigned commit. Then sync the branch (<code>no-mistakes axi sync</code>) and add a signed-off DCO remediation commit before re-running the gate, following the sign-off instructions above: use the unsigned commit's own name and email, and its full SHA:
<pre><code>git commit --allow-empty -s -m "DCO Remediation Commit for Your Name &lt;you@example.com&gt;" -m "I, Your Name &lt;you@example.com&gt;, hereby add my Signed-off-by to this commit: &lt;full sha&gt;"</code></pre>
</li>
</ul>

<p>
For agent skill instructions and CI merge gate specifications, see the <a href="{{< ref "project/contributing/build-and-release.md#no-mistakes-merge-gate" >}}">No-mistakes merge gate technical specification</a> and <code>.agents/skills/no-mistakes/SKILL.md</code>.
</p>
</div></details>

## Cloning the Repository

The `meshery/meshery` repository is large - a full clone is on the order of tens of gigabytes and keeps growing. Two directories account for most of that weight, and neither is needed for the vast majority of contributions:

- **`models/`** - the generated [Meshery Model]({{< ref "concepts/logical/models/index.md" >}}) registry (400+ models). A typical build of the server, UI, or CLI only needs the `meshery-core` and `kubernetes` models.
- **`docs/static/v*/`** - archived snapshots of previously released documentation. Only the latest snapshot is needed to build and preview the current docs.

Unless you are specifically working on the model registry or on an archived documentation version, **clone sparsely**. You still get the full commit history and everything required to build the server, UI, CLI, and current docs, while skipping gigabytes of generated content.

### Recommended: sparse clone

First [fork](https://github.com/meshery/meshery/fork) the repository, then replace `USERNAME` and `FORKED-PROJECT` with your GitHub username and fork name:

```bash
# 1. Blobless partial clone - fetches history metadata, not every file's contents
git clone --no-checkout --filter=blob:none https://github.com/USERNAME/FORKED-PROJECT.git
cd meshery
git remote add upstream https://github.com/meshery/meshery.git

# 2. Check out everything EXCEPT the bulky generated directories:
#      - every model except meshery-core and kubernetes
#      - archived docs snapshots (keep only the latest, docs/static/v0.9)
git sparse-checkout set --no-cone \
  '/*' \
  '!/models/*' \
  '/models/meshery-core/' \
  '/models/kubernetes/' \
  '!/docs/static/v0.8/'

# 3. Populate the working tree
git checkout master
```

This yields a working tree a fraction of the size of a full clone. `--filter=blob:none` makes it a [partial clone](https://git-scm.com/docs/partial-clone), so Git transparently fetches any excluded file on demand if you ever check one out - nothing is permanently lost, and `git log`/`git blame` keep working across the full history.

The `!/models/*` pattern excludes the *contents* of `models/` (not the directory itself), which is what lets the two following lines re-include only the `meshery-core` and `kubernetes` models. For the docs, exclude the older archived snapshots under `docs/static/` and keep the newest (currently `docs/static/v0.9`); add another `!` line for each older version as new snapshots are archived.

### Re-including an excluded directory

Working on the model registry, or on an older archived docs version? Re-include just what you need at any time:

```bash
# Bring back the full model registry
git sparse-checkout add '/models/'

# ...or a single archived docs version
git sparse-checkout add '/docs/static/v0.8/'
```

Or restore the full working tree entirely:

```bash
git sparse-checkout disable
```

{{% alert color="info" title="Requires a recent Git" %}}
`git sparse-checkout` requires Git 2.25+, and partial clone (`--filter=blob:none`) works best with Git 2.27+. Check with `git --version`.
{{% /alert %}}

## Not sure where to start?

<details>
<summary>Follow these steps and you'll be right at home.</summary>
<ol>
  <li>See the <a href="https://meshery.io/community">Newcomers Guide</a> for how, where, and why to contribute.</li>
  <li>Sign up for a <a href="https://meshery.io/community#meshmates"><em>MeshMate</em></a> to find the perfect Mentor to help you explore the projects and find your place in the community.</li>
  <li><strong>Familiarize</strong> yourself with the broader set of projects in Meshery's ecosystem, including the <a href="https://github.com/meshery-extensions">meshery-extensions</a> repositories (the <a href="https://meshery.io/community">community handbook</a> is a helpful resource): Spend time understanding each of the initiatives through high-level overviews available in the community drive and through discussions with your MeshMate.</li>
  <li><strong>Identify</strong> your area of interest: Use the time with your MeshMate to familiarize yourself with the architecture and technologies used in the projects. Inform your MeshMate of your current skills and what skills you aim to develop.</li>
  <li><strong><a href="https://play.meshery.io">Play with Meshery</a></strong>: Put on your user hat and walk-through all of Meshery’s features and functions as a user.</li>
  <li><strong>Build Meshery Server and UI</strong>: Confirm that you have a usable development environment. See <a href="#specific-contribution-guides">Guides</a> below.</li>
  <li><strong>Discuss</strong> with the community by engaging in the <a href="https://discuss.meshery.io/">discussion forum</a>.</li>
  <li><strong>Contribute</strong> by grabbing any open issue with the <a href="https://github.com/search?q=is%3Aopen+is%3Aissue+archived%3Afalse+org%3Ameshery+org%3Ameshery-extensions+org%3Aservice-mesh-performance+org%3Aservice-mesh-patterns+label%3A%22help+wanted%22&type=issues">help-wanted label</a> and jump in. If needed, create a <a href="https://github.com/meshery/meshery/issues/new/choose">new issue</a>. All <a href="https://github.com/meshery/meshery/pulls">pull requests</a> should reference an open issue. Include keywords in your pull request descriptions, as well as commit messages, to <a href="https://help.github.com/en/github/managing-your-work-on-github/closing-issues-using-keywords">automatically close issues in GitHub</a>.</li>
  <li><strong>Fill in</strong> a <a href="https://meshery.io/newcomers">community member form</a> to gain access to community resources.</li>
</ol>
</details>

## Specific Contribution Guides

Here is a complete list of all of Meshery's contributing guides from Server to UI to CLI to Extensions and so on.

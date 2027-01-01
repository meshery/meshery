---
title: Authenticating Meshery via CLI
categories: [mesheryctl]
description: Log in to Meshery Server from mesheryctl and get an authentication token.
---

`mesheryctl` needs a token to call Meshery Server on your behalf. Run `mesheryctl system login` to get one. Meshery Server must be running first, so start it with `mesheryctl system start` if it is not. Login uses the endpoint of the current context and does not need access to Docker or Kubernetes. If that endpoint cannot be reached, `mesheryctl` reports the endpoint it tried. Start the server or correct the context's endpoint, then run `mesheryctl system check`.

## Log in from a machine with a browser

1. Run the login command:

    ```bash
    mesheryctl system login
    ```

    `mesheryctl` asks Meshery Server which [providers]({{< ref "reference/extensibility/providers/index.md" >}}) it offers and prompts you to pick one:

    ```text
    Use the arrow keys to navigate: ↓ ↑ → ←
    ? Select a Provider:
      ▸ Meshery
        Local
    ```

    The list comes from your server, so it shows any additional remote providers your server is configured with. To skip the prompt, name the provider with `-p`, for example `mesheryctl system login -p Meshery`. Run `mesheryctl system provider list` to see the names.

2. Choose a provider:

    - **Meshery** (or another remote provider) opens your browser at the provider's sign-in page. After you sign in, the page says "you have logged in, you can close this window now". Close it and return to your terminal. A remote provider keeps your designs, environments, and performance results between sessions.
    - **Local** signs you in without a browser. Your work stays on this Meshery Server only.

3. Confirm that `mesheryctl` printed `authenticated` and that it saved the token to `~/.meshery/auth.json`:

    ```bash
    ls -l ~/.meshery/
    ```

    ```text
    -rw------- 1 ubuntu ubuntu  39 Dec 21 06:13 auth.json
    -rw-rw-r-- 1 ubuntu ubuntu 260 Dec 21 06:04 config.yaml
    -rw-rw-r-- 1 ubuntu ubuntu 988 Dec 21 06:04 meshery.yaml
    ```

    `mesheryctl` writes the token to the file that the current context's token entry points to in `~/.meshery/config.yaml`. That file is `~/.meshery/auth.json` unless you changed it with `mesheryctl system token`. The token file is readable only by you (mode `0600`); `mesheryctl system login` also tightens an existing token file that an older release left readable by other users. On Windows, where file modes do not control access, `mesheryctl` instead replaces the file's access control list so that only your user account can access it, stops it inheriting permissions from its folder, and checks the result before reporting success.

When a command reads the token file, a missing path is reported as unauthenticated (`mesheryctl-1101`); other read failures are reported as file-read errors (`mesheryctl-1095`).

## Log in from a machine without a browser

If `mesheryctl` runs on a machine with no browser, such as a remote server or a CI runner, download a token from Meshery Cloud and copy it onto that machine.

1. Go to [https://cloud.meshery.io/security/tokens](https://cloud.meshery.io/security/tokens) and sign in. Check that you are in the right organization, then click **Create**.

    <a href="images/create-token.png"><img alt="Create Token" src="images/create-token.png" /></a>

2. Enter a token name and purpose, then click **Create**.

    <a href="images/generate-token.png"><img alt="Generate Token" src="images/generate-token.png" /></a>

3. Click the **Download** icon to download the token as `auth.json`.

    <a href="images/download-token.png"><img alt="Download Token" src="images/download-token.png" /></a>

4. Copy `auth.json` to `~/.meshery/auth.json` on the machine that runs `mesheryctl`. To keep the file somewhere else, register its path as a token and attach it to your context:

    ```bash
    mesheryctl system token create my-token -f /path/to/auth.json --set
    ```

    When the active context has a provider set, its provider must match the `meshery-provider` value in the token file. If they differ, switch to a context for the token's provider or re-authenticate. Local and its legacy `None` alias are treated as the same provider.

5. Run `mesheryctl system check` and confirm that it reports no authentication error.

## Create an account from the CLI

`mesheryctl system signup` creates a Layer5 Cloud account without a browser, then signs you in with it. It needs a running Meshery Server, an interactive terminal, and a remote provider with the account sign-up API enabled, and it does not work with the Local provider.

```bash
mesheryctl system signup -p Meshery
```

1. Enter your email address and name (or pass `--email`, `--first-name` and `--last-name`), then choose a password. The password is always typed at a masked prompt (one `*` per character) and confirmed; there is no password flag.
2. `mesheryctl` solves a short proof-of-work challenge, then the provider emails you a six-digit verification code.
3. Type the code at the prompt. Type `r` to have a new code sent; the previous code stops working.
4. When the address is verified, `mesheryctl` saves an API token for the current context in the same token file `mesheryctl system login` uses (mode `0600`). The token is never printed.

The token is a Layer5 Cloud API token that Cloud names after the client, `mesheryctl`. The sign-up contract does not set an expiry for it: a Cloud API token expires only if it carries an `expiresAt`, and one without it never expires. Cloud API tokens can be revoked; manage your tokens on the Cloud [tokens page](https://cloud.meshery.io/security/tokens). `mesheryctl system logout` only empties the local token file; it does not revoke the token.

If an account already exists for the email address, the command stops and tells you to run `mesheryctl system login`. If the interactive command stops after the code was sent, finish through the link in the verification email and then run `mesheryctl system login`; starting `signup` again for the same address is refused.

For non-interactive scripts or automation, use the split-step subcommands [`mesheryctl system signup start`]({{< ref "reference/mesheryctl/system/signup/start.md" >}}) (which accepts `--password-file` or `--password-stdin` and `-o json`), [`verify`]({{< ref "reference/mesheryctl/system/signup/verify.md" >}}), and [`resend`]({{< ref "reference/mesheryctl/system/signup/resend.md" >}}). See the [`mesheryctl system signup` reference]({{< ref "reference/mesheryctl/system/signup/_index.md" >}}) for all flags and examples.

## Log out

`mesheryctl system logout` empties the token file for the current context. Run
`mesheryctl system login` again to get a new token.
In a Local provider context, the empty token is valid for Local operation.
Remote provider commands stop with an authentication error after logout; they do
not accept the empty token as valid authentication.

For every `mesheryctl` command and flag, see the [`mesheryctl` command reference]({{< ref "reference/mesheryctl/_index.md" >}}).

{{< related-discussions tag="mesheryctl" >}}

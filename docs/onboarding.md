# Join a team with OpenPlexer

Start with a signed project policy on a running hub. The lead sends a private invite to the developer. The developer joins from their Git checkout, then syncs the grant the lead publishes. These steps work with the Go hub and the Cloudflare Worker.

## Build the binaries

On each machine, use macOS or Linux with Git, Go 1.27 or later, and make. Keep the binary in a stable location if you plan to run the login service. This source commit has the commands in this guide. A release that includes these commands will replace the source build.

```sh
git clone https://github.com/Multiplexer-si/OpenPlexer.git "$HOME/openplexer-source" &&
  cd "$HOME/openplexer-source" &&
  git checkout --detach c0ea123889947069e0288496728409d3ef0459a7 &&
  make build &&
  export PATH="$HOME/openplexer-source/bin:$PATH" &&
  openplexer --version
```

The build puts three binaries in `bin/`. The version command prints `dev`. Export the same `PATH` in each terminal that runs OpenPlexer or starts an agent.

## Lead: prepare the signed policy

For a team hub, use the existing project and its latest signed policy. Keep a copy of the unsigned policy JSON for the next publication. Choose a fresh member ID. Before reusing an ID, remove its old role assignments and temporary grants from every project policy. The example uses the repository slug `example-team/hello` for `https://github.com/example-team/hello.git`. If the project records a remote URL, use the [matching rules for portable hooks](#developer-finish-joining).

For a trial, run one of the two local hubs below. Both examples use port 8787, which must be free. Keep one terminal for the lead, one for the hub, and one for the developer.

### Set the lead variables

In the lead terminal, create a fresh private directory for credentials and policy drafts. Replace the example IDs, repo, and origin for an existing team.

```sh
umask 077
lab=$(mktemp -d "$HOME/openplexer-onboarding.XXXXXX")
project=prj-demo
member=mem-ana
repo=example-team/hello
origin=http://127.0.0.1:8787
printf 'Trial directory: %s\n' "$lab"
```

### Go hub

For a trial, initialize the hub and create the project in the lead terminal. Both hub commands succeed without output. The block prints the data directory path.

```sh
data_dir="$lab/hub"
openplexer-hub init --data-dir "$data_dir" &&
  openplexer-hub add-project --data-dir "$data_dir" --id "$project" --repo "$repo" &&
  printf 'Hub data directory: %s\n' "$data_dir"
```

In the hub terminal, set `data_dir` by pasting the directory path from the lead terminal. The path is public. The server stays running in the foreground without a startup message.

```sh
{
  export PATH="$HOME/openplexer-source/bin:$PATH"
  printf 'Paste the hub data directory path: '
  IFS= read -r data_dir &&
    test -d "$data_dir" &&
    openplexer-hub serve --data-dir "$data_dir" --listen 127.0.0.1:8787
}
```

For a team hub, use its existing data directory and public HTTPS origin. Run the lead commands as the account that can write that directory. In the lead terminal, define the helper used below.

```sh
hub_admin() {
  openplexer-hub "$@" --data-dir "$data_dir"
}
```

### Cloudflare Worker

For a deployed Worker, [set the lead variables](#set-the-lead-variables) above. Use the Worker's HTTPS origin for `origin` and your existing private lead token file for `lead_token`. Skip the local setup and [define the Worker lead helper](#define-the-worker-lead-helper). [Deploy to Cloudflare](cloudflare.md)

For a trial you need Node 24, npm 11, OpenSSL, and curl. In the hub terminal, paste the path of the lead terminal's `lab` directory. Wrangler reads the secrets from a private file and keeps SQLite state under the same directory.

```sh
(
  set -e
  cd "$HOME/openplexer-source/apps/hub-cloudflare"
  printf 'Paste the trial directory path: '
  IFS= read -r lab
  test -d "$lab"
  umask 077
  openssl rand -hex 32 > "$lab/bootstrap.token"
  openssl rand -hex 32 > "$lab/wrap-key-v1"
  {
    printf 'BOOTSTRAP_TOKEN='
    cat "$lab/bootstrap.token"
    printf 'WRAP_KEY_V1='
    cat "$lab/wrap-key-v1"
  } > "$lab/worker.env"
  npm ci
  WRANGLER_SEND_METRICS=false npx wrangler dev --local --ip 127.0.0.1 --port 8787 \
    --var DEV_MODE:1 --env-file "$lab/worker.env" --persist-to "$lab/sqlite"
)
```

Skip `npm ci` if the checkout already has its locked dependencies installed. Leave Wrangler running. In the lead terminal, the health check returns JSON with `"ok":true` and a schema number. Team initialization and project creation succeed without output. If initialization is interrupted, retry it with the same `lead_token` path.

```sh
curl -fsS "$origin/healthz"
lead_token="$lab/lead.token"
openplexer-hub init --hub "$origin" --token-file "$lab/bootstrap.token" \
  --id mem-lee --lead-token-file "$lead_token" &&
  openplexer-hub add-project --hub "$origin" --token-file "$lead_token" \
    --id "$project" --repo "$repo"
```

#### Define the Worker lead helper

In the lead terminal, define the helper used below.

```sh
hub_admin() {
  openplexer-hub "$@" --hub "$origin" --token-file "$lead_token"
}
```

### Sign the first bundle

For a trial, write and publish version 1. It defines a role with write access under `src/` and has no role assignments. The hub validates and signs the bundle. Publication succeeds without output.

```sh
cat > "$lab/policy-v1.json" <<'JSON'
{"version":1,"project_id":"prj-demo","repos":["example-team/hello"],
 "areas":[{"name":"app","patterns":["src/**"]}],
 "roles":{"dev":{"read":[],"write":["app"],"exec":[]}},
 "members":{}}
JSON
hub_admin publish-policy --project "$project" --file "$lab/policy-v1.json"
```

## Lead: issue a private invite

Set `project` to the project ID and `member` to the new member ID. The example uses `prj-demo` and `mem-ana`. Use the helper for your hub from above. Run just the matching block in the lead terminal.

On the Go hub, the data folder supplies the trusted policy keys. The origin is the URL the developer can reach.

```sh
umask 077
invite_file=$(mktemp "$lab/invite.XXXXXX") &&
  hub_admin invite create --origin "$origin" --project "$project" \
    --member "$member" --role member --require-approval > "$invite_file" &&
  printf 'Private invite file: %s\n' "$invite_file"
```

On the Worker, the command gets the public policy keys from the configured origin.

```sh
umask 077
invite_file=$(mktemp "$lab/invite.XXXXXX") &&
  hub_admin invite create --project "$project" \
    --member "$member" --role member --require-approval > "$invite_file" &&
  printf 'Private invite file: %s\n' "$invite_file"
```

Expect `Project prj-demo, member mem-ana, hub role member` on the terminal, followed by the file path. The private file holds one link. Deliver the link over a trusted private channel. Keep it out of browser windows, shell commands, history, and logs. The link includes the hub origin and a fingerprint of its public policy keys. If delivery is in doubt, confirm both with the lead over a trusted channel.

The default expiry is 48 hours. Use `--expires-in 60s` for a one-minute trial. The example requires approval. A `lead` invite confers team-wide admin access. The hub role controls hub access. The project's signed policy controls the agent's grants. [Invite commands](hub.md#invite-a-member)

## Developer: claim the invite

Open a terminal in your existing project checkout. For a trial on the same machine, create a throwaway checkout with the example origin. No repository is downloaded by these commands.

```sh
checkout=$(mktemp -d "$HOME/openplexer-checkout.XXXXXX") &&
  cd "$checkout" &&
  git init -q &&
  git remote add origin https://github.com/example-team/hello.git
```

With `openplexer` on your `PATH`, run:

```sh
unset OPENPLEXER_HOME
openplexer join
```

At `Paste the private invite link:`, paste the link and press Enter. The terminal hides the input. Join checks the key fingerprint before redeeming. Git finds the checkout root. Use `--project-root` to select it explicitly. Join registers a private home for the checkout under `~/.openplexer/homes/`, or use `--home` to choose its path. Unsetting `OPENPLEXER_HOME` lets later CLI commands use the registered home.

For standard input, save the received link as a single line in a fresh owner-only file. To reserve a private file before pasting the link into a local editor, run `umask 077`, then `mktemp "$HOME/openplexer-invite.XXXXXX"` and use the path it prints. In a same-machine trial, you can use the lead terminal's private file directly. Paste only its path when asked.

```sh
{
  unset OPENPLEXER_HOME
  printf 'Paste the private invite file path: '
  IFS= read -r invite_file &&
    openplexer join --link-stdin < "$invite_file"
}
```

With approval required, the first attempt exits 1 and prints:

```text
pending_approval: <public-invite-id>
Confirm this invite ID with the lead. After approval, rerun openplexer join with the same link.
```

## Lead: confirm and approve the claim

Ask the intended recipient over a trusted channel to confirm that their own `join` shows `pending_approval` with the same public invite ID. The public ID is separate from the secret link. A conflict or a recipient who cannot confirm the ID is a reason to revoke the outstanding invite and issue another one.

```sh
hub_admin invite list
```

This prints JSON with an `invites` array and `next_cursor`. Match the row's `id`, `project_id`, and `member_id`. Its `state` should be `pending_approval`. After confirmation, approve that ID.

```sh
{
  printf 'Paste the confirmed public invite ID: '
  IFS= read -r invite_id &&
    hub_admin invite approve --id "$invite_id"
}
```

The JSON reply has an `invite` object with `"state":"approved"`. For an outstanding invite you need to cancel, run:

```sh
hub_admin invite revoke --id "$invite_id"
```

The reply has `"state":"revoked"`. An already redeemed invite requires member removal instead.

## Developer: finish joining

After approval, rerun the same join command with the same link from the same checkout. The saved pending state lets this laptop resume the claim. If you specified `--home`, you can use a different spelling that identifies the same destination on that filesystem. An invite without approval completes on the first run. Before the lead publishes the grant, expect:

```text
project: prj-demo
member: mem-ana
hub role: member
policy: verified
policy version: 1
home: <path>
no policy role yet
Room status skipped because a status event requires an agent session.
```

The signed defaults apply. This policy denies writes without a grant.

Join offers portable hooks if the Git origin matches the project repository. When the project records a remote URL, match the repository path, including any `.git` suffix. A Git server can serve `demo` and `demo.git` as separate repositories. For SSH, match the resolved repository path and use the same SSH account in both addresses. For example, `~alice/` and `~/` match for the account `alice`. Review and trust each hook in your agent before use.

Join also offers to install and start the login service. Decline it for now if you want to try the freshness check with the daemon stopped. With standard input, join prints follow-up commands. To opt in during a scripted join, use `--install-hook` for both portable hooks in a matching checkout and `--install-service` for the login service on macOS or Linux.

## Lead: publish the grant

Wait for the developer to finish joining. The hub checks that the member exists before signing a policy that assigns them a role. For a team project, edit the current unsigned JSON, choose or define a role with the intended grants, assign it to the member in `members`, and raise `version`. For the example, publish this version 2. A successful publication prints nothing.

```sh
cat > "$lab/policy-v2.json" <<'JSON'
{"version":2,"project_id":"prj-demo","repos":["example-team/hello"],
 "areas":[{"name":"app","patterns":["src/**"]}],
 "roles":{"dev":{"read":[],"write":["app"],"exec":[]}},
 "members":{"mem-ana":"dev"}}
JSON
hub_admin publish-policy --project "$project" --file /dev/stdin < "$lab/policy-v2.json"
```

## Developer: sync and check access

From the checkout, sync the grant.

```sh
openplexer policy sync
```

Expect:

```text
policy: verified
detail: version 2 of project prj-demo
hub confirmed at: <time>
maximum policy age: 5m0s
member: mem-ana, with the role dev
home: <path>
```

You can rerun join from the same checkout with the original link to see the grants summary. It prints `policy version: 2`, `policy role: dev`, and `write grants: ["app"]`. When you finish, remove any saved invite files according to your team's credential handling.

The first write check exits 0. The second exits 5. Run both from the developer's checkout.

```sh
openplexer policy check write src/app.ts
openplexer policy check write README.md
```

```text
allow: area "app" write is granted to role dev
deny: path is in no area, and a write is denied by default
```

The lead can check what the hub has served.

```sh
hub_admin members --project "$project"
```

After sync, expect a row like `mem-ana  role member  policy v2  last check-in just now`. In the Worker trial, the list also shows `mem-lee  role lead  no recent observation`. With a running daemon the developer's row may also show `last Room connection just now`. These are [hub observations](architecture-and-privacy.md#member-sync-state).

## Developer: install and trust the hook

If you skipped the install during join, run the command for your agent from the checkout. OpenPlexer must be on the agent's `PATH`.

```sh
openplexer install claude-code --project . --portable
```

```sh
openplexer install codex --project . --portable
```

A first install reports `installed the OpenPlexer hook of` the chosen agent, names its project settings file, and reports `registered <path> in the project registry`. A repeat can report that the hook is already there. The entries cover startup and pre-tool checks.

Use the throwaway checkout for the write test. Run `mkdir -p src` there, then start your agent from that terminal.

- In Claude Code, accept the workspace trust dialog and use `/hooks` to review the OpenPlexer entry under `PreToolUse`. Ask Claude to use `Write` to create `src/app.ts`. Then ask it to use `Write` to create `README.md`.
- In Codex, trust the project, then review and trust the OpenPlexer hooks in `/hooks`. Ask Codex to use `apply_patch` to create `src/app.ts`. Then ask it to use `apply_patch` to create `README.md`.

In the throwaway checkout, the first write succeeds. The second is blocked with `OpenPlexer policy denied a write to README.md: path is in no area, and a write is denied by default.` Check that the first file exists and the second was never created. The [end-to-end walkthrough](working.md#try-the-hook-without-an-agent) also shows how to drive the same hook from a shell.

## Developer: run the login service

The login service keeps policy and the Room current. Run it in your macOS graphical login session or a Linux session with a systemd user manager. Stop any foreground OpenPlexer daemon for this home first. From the joined checkout, run:

```sh
openplexer service install
openplexer service status
```

Install prints `installed service <name> for <home>` and the log location. Status starts with `service: running` when the daemon is up. It prints the name, PID when available, daemon heartbeat when available, log location, and policy state. A running service can still have stale policy. Status can also show `missing`, `stopped`, or `failed`, with service manager details when available. Add `--home` after the subcommand to select a different home.

An older service can start a daemon that appears to be running in the foreground. Reinstall proceeds in that case only if the service manager confirms it owns the daemon process. If install tells you to stop a foreground daemon, stop it before retrying.

On macOS, status lists two paths under the joined home. Read them or follow them live. Paste the home path printed by status.

```sh
{
  printf 'Paste the OpenPlexer home path: '
  IFS= read -r joined_home &&
    test -d "$joined_home" &&
    tail -f "$joined_home/logs/daemon.stdout.log" "$joined_home/logs/daemon.stderr.log"
}
```

On Linux, copy the `journalctl --user -u` command printed after `logs:`. The journal handles rotation. The Linux user manager normally stops after logout. For a team that needs the service to run after logout, an administrator can enable lingering for the login account with `loginctl enable-linger`. macOS runs the LaunchAgent in the user's login session.

The service logs operational errors. It runs quietly and omits Room event bodies. To stop and remove the service, run:

```sh
openplexer service uninstall
```

Expect `uninstalled service <name> for <home>`. This preserves the home, policy, cursor, and logs. To rotate the macOS logs, uninstall, rename both log files, and install again.

## Recover a join or stale policy

- **Expired or revoked link.** Join exits 1 with `invite expired or was revoked (HTTP 410); ask the lead for a new link` and clears the pending join. To try expiry on a disposable hub, issue a separate one-minute invite with a fresh member ID using `--expires-in 60s` in the same create command. Wait at least 60 seconds before using it in another fresh checkout. The hub clock decides expiry, including during approval.
- **Duplicate claim or spent link.** A second checkout that tries to use a link already claimed by another checkout gets `invite claim conflicts or the link was already used (HTTP 409)`. Try this on a disposable hub by repeating the completed invite from another fresh checkout. If the intended recipient gets a conflict, check the invite and roster. Revoke and reissue an outstanding invite. If it already redeemed and the credential must be replaced, remove the member first and clear their grants before reusing the ID. A purged or unknown invite can instead give `invite not found (HTTP 404)`.
- **Discarding an unfinished join.** In the same checkout, run `openplexer join --discard-pending`. Expect `discarded the pending join` or `no pending join`. This clears the local reservation and staged state. If the invite was waiting for approval, the hub still lists it as `pending_approval` after discard. The same link returns HTTP 409 even from the same checkout. The lead must revoke the invite and issue a new link. A join that returns HTTP 409 leaves a local reservation. The first discard after the conflict prints `discarded the pending join`. Discard that reservation before using the new link. If the home is already in place and awaits registration, resume with the same link. A redeemed invite can recover the same pending claim for 24 hours while its original credential is active. If the window has closed and the checkout still needs enrollment, ask the lead to check the roster and replace the credential.
- **Fingerprint changed.** Join reports `the hub policy key fingerprint changed or disagrees with the link; confirm it with the lead`. Confirm the origin and updated fingerprint privately. Have the lead revoke an unused invite and issue a new link. To resume a claimed invite or recover a recent redemption, ask the lead to update only the `fp` fragment of the original link and keep the same checkout. A completed home gets updated trusted keys using `openplexer configure --keys`. [Worker signing key rotation](cloudflare.md#8-rotate-signing-keys)
- **Stale policy.** Run `openplexer policy status` locally. If it prints `policy: stale`, check the last hub confirmation and age limit. A startup check or a covered hook tries a bounded sync. If the hub policy stays stale, the hook blocks the action and names `openplexer policy sync`. After a failed automatic sync, `openplexer policy check-session` skips retries during a five-second back-off for that home. Restore access to the hub or check with the lead about credentials or keys. Run `openplexer policy sync` to retry at once. Expect `policy: verified` and a new hub confirmation. [Try stale recovery with the daemon stopped](working.md#check-freshness-with-the-daemon-stopped)

## Lead: remove access

To remove a policy grant, edit the project policy and publish a higher version. Remove the member's role assignment and any temporary grants you want to withdraw. The laptop applies the new policy on its next successful sync. The same credential can still fetch policy and use the Room.

To remove team access, revoke the hub credential. On the Go hub run the command with the local helper. On the Worker use the lead helper.

```sh
hub_admin remove-member --id "$member"
```

Success prints nothing. The old credential loses authenticated hub access immediately. A disconnected laptop can still use cached grants until the local hub policy age limit. Remove the role assignment and temporary grants from all project bundles before reusing the member ID. The hub also removes the member's sync observations. [Trust in policy and the local clock](trust-model.md#policy-signatures-and-local-trust)

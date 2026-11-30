# Try OpenPlexer end to end

Run a hub, join a project from a private invite, and check two writes. Then test policy freshness with the daemon stopped, watch the Room, and verify the audit log.

Use macOS or Linux with Git, Go 1.27 or later, make, and jq. For the local Worker you also need Node 24, npm 11, OpenSSL, and curl. Claude Code or Codex is optional. The commands below can exercise the Claude Code hook without starting an agent.

## Build, start the hub, and join

Use the [source build](onboarding.md#build-the-binaries) for this walkthrough and the team join guide. It includes invites, portable hooks, and policy age checks. A release that includes those commands will replace the source build.

Keep three terminals open. Use one for the hub, one for the lead, and one for the developer. Follow the [local hub setup and first signed policy](onboarding.md#lead-prepare-the-signed-policy) for a Go hub or a Worker. Keep the same terminals and shell variables throughout.

Follow the [private invite and approval steps](onboarding.md#lead-issue-a-private-invite) with the throwaway checkout. On the same machine, the developer can redirect the lead's private invite file into join. Finish joining, publish the example grant, and [sync and check access](onboarding.md#developer-sync-and-check-access). Keep the daemon and login service stopped for now.

## Try the hook without an agent

In the developer terminal, stay in the joined checkout. Install the portable Claude Code hook.

```sh
openplexer install claude-code --project . --portable
```

The installer names the checkout's `.claude/settings.json` and reports the registration. It can also report that the entry is already installed. To use a real agent, follow the [hook trust and write steps](onboarding.md#developer-install-and-trust-the-hook).

This sends the hook a Claude Code write request. The hook checks the request without changing the file.

```sh
check_hook() {
  jq -nc --arg cwd "$(pwd -P)" --arg path "$1" \
    '{session_id:"s1",hook_event_name:"PreToolUse",tool_name:"Write",
      cwd:$cwd,tool_input:{file_path:$path,content:"hello"}}' |
    openplexer hook claude-code pre-tool --project-home
}
check_hook src/app.ts
check_hook README.md
```

The first call prints nothing, which tells Claude Code to allow the write. The second prints a JSON response containing `"permissionDecision":"deny"` and the rule `path is in no area, and a write is denied by default`.

## Check freshness with the daemon stopped

In the developer terminal, shorten the age limit for the trial and confirm the policy once. The configuration command prints nothing. Sync reports `policy: verified` and `maximum policy age: 1m0s`.

```sh
openplexer configure --max-policy-age 1m
openplexer policy sync
sleep 61
openplexer policy status
openplexer policy check write src/app.ts
```

Status exits 3 and reports `policy: stale`, the last hub confirmation, the one-minute limit, and `daemon heartbeat: unavailable` if the daemon has never run. The write check exits 5 with:

```text
deny: the hub policy is stale. Run `openplexer policy sync` for this home
```

`policy check` reads local state. With the hub still running, the startup check tries one direct sync, even with the daemon stopped.

```sh
openplexer policy check-session
openplexer policy check write src/app.ts
```

The startup check reports `policy: verified` and a new `hub confirmed at` time. The write check exits 0 with `allow: area "app" write is granted to role dev`. The hook can also refresh a stale policy before a covered call. If the hub cannot be reached, the hook blocks the call and tells you to sync. After a failed automatic sync, `openplexer policy check-session` skips retries during a five-second back-off for that home. Run `openplexer policy sync` to retry at once when the hub is reachable.

## Watch the Room

In a fourth terminal, export the same `PATH` and enter the developer's checkout. Paste the checkout path when asked.

```sh
{
  export PATH="$HOME/openplexer-source/bin:$PATH"
  unset OPENPLEXER_HOME
  printf 'Paste the joined checkout path: '
  IFS= read -r checkout &&
    cd "$checkout" &&
    openplexer daemon
}
```

Leave the daemon running. It prints received Room events as JSON lines. It delivers the queued `README.md` denial from the hook check. In the developer terminal, post a status message.

```sh
openplexer room post <<'JSON'
{"type":"status","agent":{"id":"session-1","vendor":"claude-code"},"body":{"summary":"Hello from my agent"}}
JSON
```

The post command queues the event without printing anything. The daemon prints a line containing `"summary":"Hello from my agent"`. The hooks do not deliver Room messages to agents.

## Verify the audit log

In the lead terminal, export the audit log while the hub runs. The helper from onboarding exports from the Go data folder or the running Worker with the lead credential.

```sh
hub_admin export-audit --out "$lab/audit" &&
  openplexer-verify --export "$lab/audit/export.json" --jwks "$lab/audit/jwks.json" \
    --checkpoint "$lab/audit/checkpoint.jws"
```

The verifier reports `Chain is consistent from genesis (N records). Completeness is proven through checkpoint count N.` It reads the export, checkpoint, and public audit keys from disk. To see tamper detection, change one character in a `"target"` value of a copy of the export. Verify that copy with the same keys and checkpoint. It exits 1 and names the record and rule A3. [Audit logs](audit.md)

## Clean up

Stop the foreground daemon and hub with Ctrl+C. If you installed the login service, uninstall it from the checkout first. Keep any audit export you want. Remove the private invite files when you finish and delete the trial directories you created. The only agent settings this walkthrough installs are in the throwaway checkout.

## Next steps

- [Self-host the Go hub](self-host.md) or [deploy the Worker](cloudflare.md).
- [Configure a local policy](local-policy.md) and review [Claude Code hooks](hooks-claude-code.md) or [Codex hooks](hooks-codex.md).
- [Review the trust model](trust-model.md).

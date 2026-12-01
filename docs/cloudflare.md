# Deploy the OpenPlexer hub to Cloudflare

Deploy one Worker for your team. Invite developers to join with Claude Code or Codex. Then export the team's audit log and verify it offline.

## 1. Get an account and build the binaries

Use a Cloudflare account with permission to deploy Workers and create Durable Objects. The hub uses one SQLite Durable Object for the team. Workers Free supports SQLite Durable Objects and is enough to try the hub. A disposable deployment passed the policy, audit, and stream budget checks on Workers Free. [Platform facts](cloudflare-hub-design.md#platform-facts)

Workers Free allows 100,000 Worker requests per day and 10 ms of CPU per Worker request. It also allows 100,000 Durable Object requests per day. Requests over the free limits fail without overage charges. Use Workers Paid for a team that keeps daemons connected all day. Each connected daemon causes about one Durable Object poll per second, or about 86,400 requests per day. [Workers limits](https://developers.cloudflare.com/workers/platform/limits/) [Durable Object pricing](https://developers.cloudflare.com/durable-objects/platform/pricing/)

On macOS or Linux, install Git, Go 1.27 or later, make, curl, OpenSSL, and jq. Install Node 24 and npm 11, the versions used in CI. Follow [Build the binaries](onboarding.md#build-the-binaries) to check out `c0ea123` and build the three OpenPlexer binaries. Deploy the Worker from the same checkout.

```sh
cd "$HOME/openplexer-source/apps/hub-cloudflare"
npm ci
npx wrangler login
npx wrangler whoami
```

Open the login page and grant Wrangler access. In the output of `whoami`, find the account where the Worker will run. Replace the placeholder with that account ID. Keep this shell open for the operator commands.

```sh
export CLOUDFLARE_ACCOUNT_ID='<your-account-id>'
```

## 2. Choose the Worker name and hostname

Choose a new Worker name for each team. Edit `wrangler.toml` in the current directory. Add `workers_dev` and `preview_urls` above `[vars]`. Keep the bindings and migrations from the checkout. Keep `DEV_MODE` empty.

For `workers.dev`, open **Workers & Pages** in the Cloudflare dashboard for your account. Find the account's label under **Your subdomain**, or register a subdomain there. Replace the Worker name and team ID in this example. If you know the subdomain, set `HUB_HOSTNAME` as shown below. If you need to look up the subdomain after deploying, keep `HUB_HOSTNAME = "hub.example.com"` for the first deploy. The first `npm run deploy` in step 3 prints `https://<name>.<subdomain>.workers.dev`. [Cloudflare workers.dev setup](https://developers.cloudflare.com/workers/configuration/routing/workers-dev/)

```toml
name = "<your-worker-name>"
workers_dev = true
preview_urls = false

[vars]
HUB_HOSTNAME = "<your-worker-name>.<your-subdomain>.workers.dev"
TEAM_ID = "<your-team-id>"
DEV_MODE = ""
```

For a custom domain, choose an unused hostname in an active Cloudflare DNS zone in this account. The Worker Custom Domain supplies DNS and TLS for that hostname. Replace the fields above with these.

```toml
name = "<your-worker-name>"
workers_dev = false
preview_urls = false
routes = [{ pattern = "<your-custom-hostname>", custom_domain = true }]

[vars]
HUB_HOSTNAME = "<your-custom-hostname>"
TEAM_ID = "<your-team-id>"
DEV_MODE = ""
```

Use the exact hostname on the route as `HUB_HOSTNAME`, without `https://` or a path. Choose a stable `TEAM_ID`, such as a team slug. The Worker uses it to find the team's SQLite object and to unwrap its keys. Keep it the same on every deploy. Keep the account ID and your local deployment edits out of commits.

If you know the hostname, set `hub` to its HTTPS origin.

```sh
hub='https://<your-hub-hostname>'
```

## 3. Set secrets and deploy

Before you set secrets or deploy, print the Worker name from `wrangler.toml`. Check that it matches the name you chose in step 2.

```sh
awk '/^\[/ { exit } /^name[[:space:]]*=/ { print }' wrangler.toml
```

Run these commands once for a new Worker. They generate the secrets into private files outside the checkout and give Wrangler the values on standard input. If the Worker does not exist, the first `secret put` creates it with the configured name. With input redirected from the file, Wrangler proceeds without asking you to confirm.

```sh
umask 077
credentials=$(mktemp -d "$HOME/openplexer-cloudflare.XXXXXX") &&
openssl rand -hex 32 > "$credentials/bootstrap.token" &&
openssl rand -hex 32 > "$credentials/wrap-key-v1" &&
npx wrangler secret put BOOTSTRAP_TOKEN < "$credentials/bootstrap.token" &&
npx wrangler secret put WRAP_KEY_V1 < "$credentials/wrap-key-v1" &&
npm run deploy
```

If `HUB_HOSTNAME` is still `hub.example.com`, replace it with the hostname from the URL printed by the first `npm run deploy`. Run `npm run deploy` again. Set `hub` to the full HTTPS URL.

Check the deployment.

```sh
curl -fsS "$hub/healthz"
```

The health check prints JSON with `ok` set to `true` and the current version in `schema`. The schema version is 5 at the time of writing. If DNS or TLS is still provisioning, wait for Cloudflare to show the hostname as active and retry the health check.

Store a protected copy of `wrap-key-v1` separately from your audit exports. To retire a wrapping secret, follow the [wrapping key rotation steps](#rotate-the-wrapping-key).

## 4. Create the lead accounts and project

Use `mem-lee` as the first lead. Save its token in a fresh private directory.

```sh
lead_tokens=$(umask 077 && mktemp -d "$credentials/lead.XXXXXX") &&
lead_token="$lead_tokens/lee.token" &&
openplexer-hub init --hub "$hub" --token-file "$credentials/bootstrap.token" \
  --id mem-lee --lead-token-file "$lead_token"
```

If the init request is interrupted, rerun just the `openplexer-hub init` command. Keep the same `lead_token` path.

Create a second lead for recovery and add the project. The setup stops at the first error and saves the second token privately.

```sh
umask 077
second_lead_token=$(mktemp "$credentials/second-lead.XXXXXX") &&
  openplexer-hub add-member --hub "$hub" --token-file "$lead_token" \
    --id mem-sam --role lead > "$second_lead_token" &&
  openplexer-hub add-project --hub "$hub" --token-file "$lead_token" \
    --id prj-demo --repo example-team/hello
```

If issuance was interrupted and the token was lost, check the roster from the first lead account. Remove an unusable second credential before issuing a replacement. The Worker protects the last lead from removal.

Give the second lead their token through a private channel. Keep the lead credentials separately so either person can administer the team. Use the second lead's token before removing the bootstrap secret.

Wrangler asks for confirmation before deleting the bootstrap secret.

```sh
openplexer-hub export --hub "$hub" --token-file "$second_lead_token" \
  --out "$credentials/second-lead-check" &&
  npx wrangler secret delete BOOTSTRAP_TOKEN &&
  rm "$credentials/bootstrap.token"
```

## 5. Publish the first policy

This policy defines the `dev` role with write access to `src/`. Assign the role after the developer joins. Change the project ID and repo together with the setup commands if you use your own names.

```sh
cat > "$credentials/policy.json" <<'JSON'
{"version": 1, "project_id": "prj-demo", "repos": ["example-team/hello"],
 "areas": [{"name": "app", "patterns": ["src/**"]}],
 "roles": {"dev": {"read": [], "write": ["app"], "exec": []}},
 "members": {}}
JSON
openplexer-hub publish-policy --hub "$hub" --token-file "$lead_token" \
  --project prj-demo --file "$credentials/policy.json"
curl -fsS "$hub/.well-known/jwks.json" -o "$credentials/keys.json"
```

Keep the draft and current public keys. The invite carries the fingerprint of the policy key set.

### Manage the team in a browser

After you bootstrap the Worker, open `/admin/` on the hub's HTTPS origin. Paste a lead token to sign in. The session expires after eight hours. Bootstrap, signing key changes, and operator recovery still use the CLI.

Select a project, then open **Invites** to create an invite with an expiry. Copy the join link once and send it through a trusted private channel. The recipient uses the link in the CLI. For an invite that requires approval, confirm the public invite ID with the recipient before approving it.

Use **Policy** to edit and validate a draft, review its write grants by role, and publish a higher version. The preview shows the grants in the draft. The laptop evaluates exact paths. Use **Members** and **Refresh members** to see which policy version the hub last served for each member ID.

Use **Room** to replay events or follow live updates, including denials. Use **Audit** to download `export.json` and its matching `checkpoint.jws`. Verify them with trusted audit keys. [Audit verification](audit.md#verify-offline) · [Dashboard routes](hub.md#worker-dashboard)

## 6. Connect each developer and their agent

In the operator shell, follow [Set the lead variables](onboarding.md#set-the-lead-variables) to create `lab` and set `project`, `member`, and `repo`. Use the project and repo from step 4 and a fresh member ID. Then set `origin="$hub"` and keep the `lead_token` from step 4.

Define the [Worker `hub_admin` helper](onboarding.md#define-the-worker-lead-helper). Skip the local hub setup and [Sign the first bundle](onboarding.md#sign-the-first-bundle). Step 5 already published version 1. Continue at [Lead: issue a private invite](onboarding.md#lead-issue-a-private-invite) and follow the join, grant, and hook steps.

After publishing the developer's grant, save the latest unsigned draft for rotation or recovery. For the example version 2, run this in the operator shell.

```sh
cp "$lab/policy-v2.json" "$credentials/policy.json"
```

For manual recovery, create a replacement credential for a free member ID. If that member already has a credential, remove it first and decide which policy grants to keep. Save the replacement in a fresh private file.

```sh
umask 077
recovery=$(mktemp -d "$credentials/recovery.XXXXXX") &&
  openplexer-hub add-member --hub "$hub" --token-file "$lead_token" \
    --id mem-ana > "$recovery/member.token"
```

Send the credential privately. Send the project and member IDs, origin, and current trusted policy keys to the developer so they can [configure and sync the recovered connection](local-policy.md#connect-to-a-team-hub).

## 7. Export and verify the audit log

Run `openplexer daemon` from the joined checkout or keep the [login service](onboarding.md#developer-run-the-login-service) running so the denial from the hook can reach the hub.

Run this in the operator shell. Use a new output directory for each export.

```sh
audit=$(mktemp -d "$credentials/audit.XXXXXX")
openplexer-hub export --hub "$hub" --token-file "$lead_token" --out "$audit"
openplexer-verify --export "$audit/export.json" --jwks "$audit/jwks.json" \
  --checkpoint "$audit/checkpoint.jws"
jq -e 'any(.entries[]; .action == "event.policy-denied" and .actor_member_id == "mem-ana")' "$audit/export.json"
```

The verifier reports a consistent chain from genesis, with completeness through the checkpoint count. Before the export contains a denial for the example member, `jq` prints `false` and exits 1. Export again after the denial reaches the hub. The `jq` check then prints `true`.

Export and verify daily and before upgrades or key changes. Keep each export, its checkpoint, and the trusted audit JWKS off the hub. Give reviewers the audit JWKS over a trusted channel. An audit export preserves the evidence through its checkpoint. It contains no SQLite state for restoring the team. [Audit logs](audit.md)

## 8. Rotate signing keys

Set a time when developers and audit reviewers can receive new pins. Stage both signing keys in the operator shell and fetch the updated key sets.

```sh
policy_kid=$(openplexer-hub stage-key --hub "$hub" --token-file "$lead_token" --purpose policy)
audit_kid=$(openplexer-hub stage-key --hub "$hub" --token-file "$lead_token" --purpose audit)
curl -fsS "$hub/.well-known/jwks.json" -o "$credentials/keys-next.json"
curl -fsS "$hub/.well-known/audit-jwks.json" -o "$credentials/audit-keys-next.json"
```

Staging the policy key changes the fingerprint in new invite links. Revoke unused invites and reissue them with the new fingerprint. For a claimed invite or a redeemed invite still in its recovery window, send the updated fingerprint through a trusted channel so the same checkout can [resume with the original link](onboarding.md#recover-a-join-or-stale-policy).

Send `keys-next.json` to developers and `audit-keys-next.json` to reviewers over the trusted channel. Each developer runs this from their checkout, with the trusted file in the current directory:

```sh
openplexer configure --keys keys-next.json
```

After developers and reviewers have the new pins, activate the keys and publish a higher version for every project. For the example project, run:

```sh
openplexer-hub activate-key --hub "$hub" --token-file "$lead_token" \
  --purpose policy --kid "$policy_kid"
openplexer-hub activate-key --hub "$hub" --token-file "$lead_token" \
  --purpose audit --kid "$audit_kid"
jq '.version += 1' "$credentials/policy.json" > "$credentials/policy-next.json"
openplexer-hub publish-policy --hub "$hub" --token-file "$lead_token" \
  --project prj-demo --file "$credentials/policy-next.json"
mv "$credentials/policy-next.json" "$credentials/policy.json"
```

Developers can run `openplexer policy sync` and `openplexer policy status` to check the new version. Verify the next export with the new trusted audit JWKS. The hub keeps prior public keys for existing signatures. The staged set has the same fingerprint after activation.

### Rotate the wrapping key

Choose one operator for this Worker before you start. Wait for any earlier wrapping-key rotations or secret changes to finish. Only the designated operator runs these steps and handles retries. Keep the rotation token with that operator until they remove its binding in step 4. A status response can go stale if someone else rotates before the old secret is deleted.

1. Run a Worker build that supports wrapping key rotation. Keep `WRAP_KEY_V1` loaded. From the Worker directory, create and add a new wrapping secret and a separate operator token.

   ```sh
   (
     umask 077
     set -C
     openssl rand -hex 32 > "$credentials/wrap-key-v2" &&
     openssl rand -hex 32 > "$credentials/wrap-operator.token"
   ) &&
   npx wrangler secret put WRAP_KEY_V2 < "$credentials/wrap-key-v2" &&
   npx wrangler secret put WRAP_ROTATION_TOKEN < "$credentials/wrap-operator.token"
   ```

   If a secret upload fails, retry the upload with the file you saved.

2. Send the lead bearer and operator token over HTTPS. The Worker verifies and rewraps the active and staged signing keys for both purposes. If a signing key changes while the rotation runs, retry after the 409 response.

   ```sh
   wrap_headers=$(mktemp "$credentials/wrap.headers.XXXXXX")
   printf 'Authorization: Bearer %s\nOpenPlexer-Operator-Token: %s\n' \
     "$(cat "$lead_token")" "$(cat "$credentials/wrap-operator.token")" > "$wrap_headers"
   wrap_url="$hub/api/v1/admin/wrapping-key"
   curl --proto '=https' -fsS -H "@$wrap_headers" -X PUT \
     -H 'Content-Type: application/json' --data '{"wrap_key_id":"v2"}' "$wrap_url"
   ```

3. Check that the status request returns HTTP 200 and lists only `v2` before deleting `WRAP_KEY_V1`. Keep any older wrapping secret needed to restore a protected backup.

   ```sh
   (
     wrap_status=$(mktemp "$credentials/wrap.status.XXXXXX") || exit
     trap 'rm -f "$wrap_status"' EXIT
     wrap_http=$(curl --proto '=https' -fsS -H "@$wrap_headers" \
       -o "$wrap_status" -w '%{http_code}' "$wrap_url") &&
     [ "$wrap_http" = 200 ] &&
     jq -es 'length == 1 and .[0].wrap_key_ids == ["v2"]' "$wrap_status" > /dev/null &&
     npx wrangler secret delete WRAP_KEY_V1
   )
   ```

4. Publish a higher policy version and export a fresh checkpoint. Verify the policy with `openplexer policy sync` and the checkpoint with `openplexer-verify`, using the existing pins. Delete `WRAP_ROTATION_TOKEN` with `npx wrangler secret delete WRAP_ROTATION_TOKEN`. Remove the temporary header and operator token files. For later rotations, use the next unused version and keep each loaded version's secret value fixed.

#### Restore a deleted wrapping secret

If another operator rotated back to `v1` before you deleted `WRAP_KEY_V1`, operations that need to sign can fail with `Missing WRAP_KEY_V1`. From the Worker directory, restore the original secret from its protected copy.

```sh
npx wrangler secret put WRAP_KEY_V1 < "$credentials/wrap-key-v1"
```

Wait for other wrapping-key operations to finish. Have the designated operator repeat steps 2 to 4 with the existing `v2` secret.

## 9. Revoke a member

Remove the member's token at the hub. Delete their role assignment and any temporary grants from the policy, then publish a higher version. The block replaces the saved draft after publication succeeds.

```sh
openplexer-hub remove-member --hub "$hub" --token-file "$lead_token" --id mem-ana &&
  jq 'del(.members["mem-ana"])
      | del(.temporary_grants[]? | select(.member_id == "mem-ana"))
      | .version += 1' "$credentials/policy.json" > "$credentials/policy-next.json" &&
  openplexer-hub publish-policy --hub "$hub" --token-file "$lead_token" \
    --project prj-demo --file "$credentials/policy-next.json" &&
  mv "$credentials/policy-next.json" "$credentials/policy.json"
```

The old token can no longer make authenticated requests. The developer can still use cached grants up to the hub policy age limit. The hub refuses to remove the last lead.

## 10. Redeploy

Export and verify the audit log first. Keep the same account, Worker name, Durable Object binding and class, and `TEAM_ID`. Keep the migration history in `wrangler.toml`. Wrangler preserves existing secret bindings on deploy. The Durable Object keeps the team's state.

```sh
npm run deploy
curl -fsS "$hub/healthz"
npx wrangler secret list
```

Check that the wrapping binding your signing keys use is listed. After the rotation in step 8, check for `WRAP_KEY_V2`. Repeat the export and verification in step 7 to check that the same audit history is still available and the hub can sign a checkpoint. The denial from step 6 should still be present.

## Cost and alerts

The design estimates about $5.40 to $6 per month on Workers Paid for 5 to 10 developers under its stated usage assumptions. On Workers Free, watch the daily Durable Object request quota while trying the hub. On either plan, watch Worker and Durable Object requests, CPU, and SQLite storage in the Cloudflare dashboard. Alert at 70% of the per-object storage cap and on sustained increases in errors, CPU limit failures, or reconnects. To inspect an invocation, run `npx wrangler tail` from the Worker directory. [Limits and cost estimate](cloudflare-hub-design.md#6-limits-and-cost)

## Check a disposable deployment

To run the API and edge checks instead of initializing the team by hand, stop after step 3. Keep other writers off this disposable Worker. From the same Worker directory, run:

```sh
./scripts/remote-check.sh --hub-url "$hub" --lead-token-file "$credentials/remote-lead.token" \
  --bootstrap-token-file "$credentials/bootstrap.token" --budget
```

On a team you already initialized, pass its lead token file and omit `--bootstrap-token-file`. Run with the same Wrangler configuration and account you deployed. The script creates test members and projects and redeploys the Worker. Its disconnect check uses Wrangler tail. It reports one result per check and exits nonzero if a check fails. Omit `--budget` to skip both stream budget checks.

To enroll a developer by hand after the script initializes the team, set `lead_token="$credentials/remote-lead.token"`. Start by creating the second lead and project in step 4. After the second lead test, remove the bootstrap secret as shown in step 4.

## Delete a test deployment

Stop any local daemons and exit the agents. Save any audit evidence you want to keep. In the operator shell, confirm that `wrangler.toml` names your disposable Worker and run:

```sh
npx wrangler delete
```

Confirm the deletion in Wrangler. This deletes the Worker's state. In the dashboard, check that its Custom Domain is gone if you used one. A `workers.dev` subdomain belongs to the account and can still serve other Workers. On each developer machine, delete the throwaway project and its OpenPlexer home. Delete the local test credentials after you finish retaining any evidence.

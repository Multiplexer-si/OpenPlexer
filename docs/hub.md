# Run the single-team hub

`openplexer-hub` serves signed policy bundles, Room events, and audit exports for one team. Each project names one repository and has one Room with the same ID. All active team members can access every project and Room.
For a walkthrough from a clean machine to a team hub, see [Self-host the OpenPlexer hub](self-host.md).
For the Phase 5 design, see [Cloudflare hub design](cloudflare-hub-design.md).
For team enrollment, follow the [team onboarding guide](onboarding.md). Use the [invite commands](#invite-a-member) to enroll a member and [check member sync state](#check-member-sync-state) to follow up.
For the Phase 6 milestone reference, see [Onboarding design](onboarding-design.md).

## Choose a hub

| Hub | What you operate |
|---|---|
| Go hub | Run a binary and own its data directory, backups, and HTTPS reverse proxy. Use local commands on the hub host for team administration. [Self-host the Go hub](self-host.md) |
| Cloudflare hub | Deploy a Worker and one SQLite Durable Object on Workers Paid. Cloudflare runs the service and supplies HTTPS. Leads administer the team over HTTPS. [Deploy to Cloudflare](cloudflare.md) |

Both hubs use the same developer CLI, agent hooks, signed policy format, Room protocol, and audit verifier.

## Start the server

Build the binaries with `make build`. On a Unix host, choose a private data directory on a local filesystem that supports file locks and atomic renames. Run the server and admin commands as the account that owns the directory.

```sh
bin/openplexer-hub init -data-dir ./hub-data
bin/openplexer-hub serve -data-dir ./hub-data
```

The server listens on `127.0.0.1:8787` by default. To let teammates connect, put an HTTPS reverse proxy in front of the HTTP listener. Keep the listener on loopback when the proxy runs on the same host. Use `-listen` to change the address.

## Bootstrap a lead and publish a policy

Run the admin commands in another terminal on the hub host. Each command uses the same data directory as `serve` and can run while the server is up. For routine enrollment, [invite members](#invite-a-member) after you publish the first policy.

```sh
umask 077
tokens=$(mktemp -d "$HOME/openplexer-team.XXXXXX") &&
  bin/openplexer-hub add-member --data-dir ./hub-data --id mem-lee --role lead > "$tokens/lee.token" &&
  bin/openplexer-hub add-project --data-dir ./hub-data --id prj-shop --repo api
```

`add-member` prints the new bearer token once. Keep the file private. The default role is `member`. A `lead` can publish policy and export the audit log over HTTP. Local admin commands use filesystem access for authorization. To revoke a token, run `bin/openplexer-hub remove-member -data-dir ./hub-data -id mem-ana`. Adding that ID again creates a new token.

Copy the [minimal JSON bundle example](../spec/policy/v1/examples/bundle/minimal.json) to `bundle.json` and set `repos` to `["api"]`. The bundle's `project_id` and sole `repos` entry must match the project exactly. Use the same repository identifier in the agent's policy queries. IDs for members, projects, and agent sessions start with an ASCII letter or digit and hold up to 128 letters, digits, periods, underscores, or hyphens.

```sh
bin/openplexer-hub publish-policy -data-dir ./hub-data -project prj-shop -file bundle.json
```

The hub validates the [policy bundle](../spec/policy/README.md), checks member IDs against the hub roster, and signs the canonical JSON. Policy role names and grants come from the bundle. Increase `version` with each change. Republishing identical canonical JSON at the current version returns the stored signature. Update and republish the bundle to remove a member's policy grants after revoking their hub token.

## Administer a Cloudflare team

Use `--hub <origin>` for remote commands.
Use HTTPS off loopback. The commands refuse redirects.
Pass a private regular file with `--token-file` or send the credential on stdin.
[Deploy the Worker and set its secrets](cloudflare.md).

Set `bootstrap_file` to your saved bootstrap file. The block saves the lead token in a fresh private directory.

```sh
hub=https://hub.example.com
bootstrap_file=/path/to/bootstrap.token
umask 077
tokens=$(mktemp -d "$HOME/openplexer-team.XXXXXX") &&
(
  set -e
  bin/openplexer-hub init --hub "$hub" --id mem-lee --lead-token-file "$tokens/lee.token" < "$bootstrap_file"
  bin/openplexer-hub add-project --hub "$hub" --token-file "$tokens/lee.token" --id prj-shop --repo api
  bin/openplexer-hub publish-policy --hub "$hub" --token-file "$tokens/lee.token" --project prj-shop --file bundle.json
)
```

For `init`, use the bootstrap credential. The command saves the first lead's token in the named private file and sends its SHA-256 hash.
Keep the file and use it again if initialization needs a retry.
Use a lead token for the other commands. `add-member` prints the new token once. The Worker refuses to remove the last lead.

Use `stage-key` and `activate-key` with a lead token to rotate a Worker signing key.
Set `--purpose` to `policy` or `audit`. Staging prints the pending key ID and publishes the public key in its JWKS.

```sh
kid=$(bin/openplexer-hub stage-key --hub "$hub" --token-file "$tokens/lee.token" --purpose audit)
```

Share the updated JWKS through a trusted channel before you activate the key.

```sh
bin/openplexer-hub activate-key --hub "$hub" --token-file "$tokens/lee.token" --purpose audit --kid "$kid"
```

The next audit export uses the new audit key. After policy activation, publish a higher policy version to sign a project's bundle with the new policy key. The JWKS keeps retired public keys.

## Invite a member

Use the invite commands from the [team onboarding guide](onboarding.md#lead-issue-a-private-invite). The Go data-folder commands use `--data-dir` and take `--origin` for creation. The remote commands use `--hub` and a private lead `--token-file` or stdin. Both hubs support the remote invite commands.

- `invite create` takes `--project` and `--member`. Redirect its one-time link into a fresh private file. `--role lead` grants team-wide admin access. `--expires-in 24h` changes the 48-hour default.
- `invite list` prints public invite state. Use `--after` with a public ID and `--limit` to page.
- For `--require-approval`, confirm the public ID with the recipient before running `invite approve` with `--id`. Run `invite revoke` with `--id` to cancel an outstanding invite.

Publish the member's policy grants after redemption. [Invite and approval rules](onboarding-design.md#1-invite-contract-92)

## Check member sync state

Run `bin/openplexer-hub members --data-dir ./hub-data` on the Go hub host. You can read the directory with the server stopped. To read from either running hub, use a lead token.

```sh
bin/openplexer-hub members --hub "$hub" --token-file "$tokens/lee.token" --project prj-shop
```

Use `--project` to see every member for one project. The command shows the last policy version served and its age. It shows the current version when it differs, as in `mem-ana  role member  policy v1 (current v2)  last check-in 3 days ago`. It also shows the age of the last live Room connection when available. Rows without either value show `no recent observation`. Multiple laptops on one credential share these values. [Member sync state privacy](architecture-and-privacy.md#member-sync-state)

## HTTP API

Use `Authorization: Bearer <token>` on every request except the two public key endpoints and invite redemption. Successful requests return `200` unless the route specifies another status. Use JSON for request and response bodies on routes outside the Room streams.

| Method and path | Result |
|---|---|
| `GET /.well-known/jwks.json` | The public policy signing keys in the [v1 JWKS format](../spec/policy/v1/jwks.schema.json). |
| `GET /.well-known/audit-jwks.json` | The public audit checkpoint signing keys. |
| `GET /api/v1/admin/members` | A page of member sync observations. Requires a lead token. |
| `GET /api/v1/audit/export` | The full audit export, newest first, with a signed tip in the `OpenPlexer-Audit-Checkpoint` response header. Requires a lead token. |
| `GET /api/v1/projects/{project}` | The project's `id` and `repo`. |
| `GET /api/v1/projects/{project}/policy.bundle` | The latest [signed policy bundle](../spec/policy/v1/signed-bundle.schema.json). GET and HEAD also return `OpenPlexer-Policy-Version`. |
| `PUT /api/v1/projects/{project}/policy` | Publish a JSON bundle and return the signed bundle. Requires a lead token. |
| `POST /api/v1/rooms/{room}/events` | Append an event and return its v1 envelope. |
| `GET /api/v1/rooms/{room}/stream?last_seq=0` | Stream replay and live v1 Room envelopes as NDJSON. The cursor defaults to zero. |
| `POST /api/v1/rooms/{room}/stream` | Exchange v1 Room envelopes on a full-duplex HTTP stream. The Go hub serves this route for older daemons. |
| `GET /api/v1/rooms/{room}/events?last_seq=0` | Return up to 100 v1 event envelopes after `last_seq`, oldest first. The cursor defaults to zero. |
| `POST /api/v1/rooms/{room}/claims` | Create a claim and return `granted`, `conflicts`, and the claim's `event` envelope. |
| `POST /api/v1/rooms/{room}/claims/{claim}/renew` | Recompute a claim's expiry and return the updated lease. |
| `POST /api/v1/rooms/{room}/claims/{claim}/release` | End a claim, append a release event, and return the released lease. |
| `POST /api/v1/admin/members` | Add a roster member from `{id, role}` and return `{token}`. Requires a lead token. |
| `DELETE /api/v1/admin/members/{member}` | Remove a roster member. Requires a lead token and an empty body. |
| `POST /api/v1/admin/invites` | Create an invite. Returns `201` with the public invite and its one-use code. |
| `GET /api/v1/admin/invites` | List up to 100 invites by ID. Accepts `after` and `limit`. Also accepts `HEAD`. |
| `POST /api/v1/admin/invites/{id}/approve` | Approve a bound request. Returns the public invite. |
| `DELETE /api/v1/admin/invites/{id}` | Revoke an outstanding invite. Returns the public invite. |
| `POST /api/v1/invites/redeem` | Send `code` and `token_hash`. Returns the receipt or `202` with the public invite ID and `Retry-After: 5`. |

All invite admin routes require a lead token. Invite bodies have a 64 KiB limit. Redeem returns `404` for an unknown code and `410` for a known expired or revoked invite. A competing claim or a spent code returns `409`. The same claimant can recover its receipt for 24 hours while the original roster entry is active. [Invite request and response fields](onboarding-design.md#1-invite-contract-92)

To redeem an invite, generate 32 random bytes on the laptop and encode them as unpadded base64url. The bearer has 43 characters from `A-Z`, `a-z`, `0-9`, `-`, and `_`. Send the SHA-256 digest of those 43 characters as 64 lowercase hex characters in `token_hash`.

Each team can receive 20 redeem failures in a 60-second window that starts with the first failure. The limit counts `404`, `409`, and `410` outcomes. Further failures return `429` with `Retry-After` set to the remaining seconds, rounded up. Valid claims, approval polls, and receipt retries still work during that window.

Roster requests have a 64 KiB body limit. Roster addition rejects duplicate and unknown JSON fields with `400`. Deletion returns `400` for a nonempty body within the limit and `413` for a larger body.

Give members a trusted copy of the policy JWKS through an authenticated channel. See the [agent setup](local-policy.md#connect-to-a-team-hub). The agent verifies the JWS against the configured pin and the hub's advertised JWKS. The unsigned display fields are for presentation. The docs on [policy verification](../spec/policy/README.md#the-signed-bundle) give the verification steps.

`GET /api/v1/admin/members` returns `{members, next_cursor}` with `Cache-Control: no-store`. HEAD follows GET and omits the body. Rows contain `member_id`, `hub_role`, `project_id`, `last_policy_fetch_at`, `policy_version`, and `last_room_connected_at`. The observation fields can be null. Times use UTC RFC 3339. Without a filter the list gives one row per member and project with retained observations. A member with no observations has one row with a null project ID. With `project_id`, the list gives one row per member for the selected project. An unknown project returns `404`.

The list sorts by member ID and then project ID. The default page size is 100 and `limit` accepts 1 through 100. Send `next_cursor` as `after` when it is non-null. A cursor is the unpadded base64url encoding of canonical JSON `[member_id, project_id]`. A null project sorts first. Each page reads current state, so a cursor can outlive its row. Invalid, repeated, or unknown query parameters return `400`.

For an event post, send `type`, `body`, and `agent` with `id`, `vendor`, and optional `parent`. Omit `agent` for a `human` event. The hub prefixes session and parent IDs with the authenticated member ID and a slash. The hub sets `on_behalf_of`, the event ID, the Room, the timestamp, and the next sequence number. The client can send `Idempotency-Key` with up to 128 bytes. A repeated key for the same member and Room returns the original envelope. The claim endpoints write `claim` and `release` events. The event endpoint reserves `decision.confirm` and the two override event types for future hub services.

A hook includes `body.decided_at` in a `policy.denied` post. It uses UTC with milliseconds. Older hooks can omit it. The hub keeps the posted decision time and sets `at` when it receives the post. For a new event, a decision time more than 30 seconds ahead of `at` returns HTTP `400`. A well-formed retry with a known idempotency key returns the original event before the hub checks the time difference. [Room denial time](../spec/room/README.md#denial-time).

`openplexer daemon` prints Room events as JSON on standard output. Read `body.decided_at` for the claimed decision time. Use `at` when the value is missing or uses an older format. When the times differ by more than one second, the daemon prints both times and a queued notice on standard error. One second is how often the daemon tries to flush Room posts from its outbox.

Claim creation takes `agent`, `item`, `paths`, and `intent`. Optional `mode` defaults to `shared` and also accepts `exclusive`. Optional `ttl_seconds` defaults to 3,600 seconds, or 600 seconds when `implicit` is true. The lease holds its `id`, `room`, `on_behalf_of`, `agent`, `paths`, `intent`, `mode`, and `expires_at`. Overlapping claims from different sessions conflict when they target the same repository and at least one is exclusive. Conflicts are advisory. Renew and release require the holder's member token, Room, and original unprefixed `session_id`. Renew sets the expiry to the current time plus `ttl_seconds`, which can shorten the lease. Release takes an optional `outcome`, with `expired` reserved for the hub.

Any authenticated claim operation in an existing Room sweeps lapsed claims. The hub appends their releases in the original holders' names. Renew changes the stored lease, so readers of the event log still expire the claim at its original deadline. [Room rules O1, E5, and E8](../spec/room/README.md#order-expiry-reconnection-and-errors) describe these semantics.

For paged replay, pass the highest sequence number received as the next cursor. A cursor at or beyond the latest event returns an empty array.

Open the GET stream with one `last_seq` query parameter and no request body. The same cursor rules apply to replay and streaming. The hub authenticates the request before sending any frames. Stream responses use `Content-Type: application/x-ndjson` and `Cache-Control: no-store`. The hub sends events after the cursor in order and then sends new events as they arrive. A blank response line is a heartbeat. The daemon opens a new GET from its saved cursor after EOF, timeout, or a `behind` envelope. Disable response buffering for the stream route on your reverse proxy.

The Worker ends the response with clean EOF when it reaches its page call budget or stream deadline. The daemon reconnects quietly after clean EOF. A page read failure before streaming starts returns an HTTP error status and a JSON error body. After streaming starts, either hub aborts the response body if a page read fails. The daemon reports either failure and waits one second before trying again. If an in-stream page read detects revocation while the response is writable and before any stream deadline, the hub sends an `unauthorized` envelope and closes the stream. The stream can end with clean EOF before a page read detects revocation. On the next GET with the revoked token, the Go hub returns HTTP `401`. The Worker returns HTTP `401` if its first authenticated page read detects the revocation before that GET's deadline. If the deadline arrives first, the Worker returns an empty HTTP `200`.

Upgrade each hub to a version that serves the GET stream before upgrading its daemons. Daemons from this release require the GET stream to receive Room events. On legacy POST streams, older daemons keep the request body open and send a v1 `resume` envelope. A second `resume` replaces the subscription on the same stream. A proxy serving legacy POST must forward the request and response concurrently.

| Error | Meaning |
|---|---|
| `400` | The request failed validation. |
| `401` | The bearer token is missing, invalid, or revoked. |
| `403` | The caller lacks the required role or tried to post a reserved event type. |
| `404` | The project, policy, Room, or active claim is unavailable to this caller. |
| `409` | The proposed policy version conflicts with the current version. |
| `413` | The body exceeds 1 MiB for policies or 64 KiB for Room operations. |

## Worker dashboard

The Worker serves the dashboard at `/admin/` on the configured HTTPS origin. The Go hub uses the CLI and bearer API. Dashboard responses use `Cache-Control: no-store` and `Referrer-Policy: no-referrer`.

Send one lead bearer to sign in. Use `Origin` set to the hub's exact origin, `Content-Type: application/json`, and an empty JSON object. Sign-in creates an eight-hour session and returns `member_id`, `expires_at`, and `csrf`. The response sets the session cookie, which works only on the dashboard. Every session-authenticated write, including sign-out, requires the hub's exact origin and the session's CSRF value in `X-CSRF-Token`. Read routes also accept HEAD.

| Method and path | Result |
|---|---|
| `POST /admin/api/sign-in` | Start a lead session. |
| `GET /admin/api/session` | Get the current session and its CSRF value. |
| `POST /admin/api/sign-out` | End the session. Send an empty body. Returns `204`. |
| `GET /admin/api/projects` | List projects with `after` and `limit`. |
| `POST /admin/api/projects` | Add a project from `{id, repo}`. |
| `GET /admin/api/members` | List member sync observations using the shared member query parameters. |
| `DELETE /admin/api/members/{member}` | Revoke a member. Send an empty body. |
| `GET /admin/api/invites` | List invites with `after` and `limit`. |
| `POST /admin/api/invites` | Create an invite with the shared invite fields. Returns `201` with the public `invite` and a one-time `link`. |
| `POST /admin/api/invites/{id}/approve` | Approve a bound claim. Send an empty body. |
| `DELETE /admin/api/invites/{id}` | Revoke an invite. Send an empty body. |
| `GET /admin/api/projects/{project}/policy` | Get the current signed bundle and version. |
| `POST /admin/api/projects/{project}/policy/preview` | Validate a draft and list its declared write grants by role. |
| `PUT /admin/api/projects/{project}/policy` | Publish a higher version and return the signed bundle. |
| `GET /admin/api/projects/{project}/policy/history` | List published versions, times, and actors with `before` and `limit`. |
| `GET /admin/api/rooms/{project}/events` | Read Room envelopes after `last_seq` with `limit`. Poll with the returned `last_seq` to follow live events. |
| `GET /admin/api/audit` | Read audit entries with `before` and `limit`, newest first. |
| `GET /admin/api/audit/export` | Download the full signed audit export. The matching signature is in `OpenPlexer-Audit-Checkpoint`. |

Project, policy history, Room, and audit pages default to 25 items and allow up to 100. For replay, start at `last_seq=0`. For the next page, pass `next_cursor` as the route's cursor parameter. A null cursor marks the end. Dashboard policy and Room reads leave member sync observations unchanged.

## Invite links

The lead shares `https://hub.example.com/join/<code>#fp=<fingerprint>` through a trusted private channel. The code is 32 random bytes in unpadded base64url. The CLI sends it only in the redeem POST body. Paste the link into the hidden join prompt. Opening it in a browser can expose the code in access logs. HTTPS is required away from loopback. The CLI refuses redirects. [Join a team from an invite](onboarding.md#developer-claim-the-invite)

The fingerprint is the lowercase SHA-256 hex digest of the canonical UTF-8 JSON for `{"keys":[...]}` from the policy JWKS at `/.well-known/jwks.json`. The CLI accepts a nonempty public P-256 key set up to 64 KiB. It checks the coordinates and requires unique, nonempty key IDs. Each normalized key has only `kty`, `crv`, `kid`, `x`, and `y`. The keys are sorted by `kid` in UTF-8 byte order. JSON whitespace and input key order do not change the fingerprint. The audit JWKS has a separate trust path. [Canonical JSON](../spec/canonical-json/README.md)

When staging changes the advertised key set, give members the new fingerprint through the same trusted channel. For a pending invite or a receipt within its recovery window, update the fingerprint on the original link so the same laptop can retry. [Join and key rotation design](onboarding-design.md#3-link-key-trust-and-join-95)

## Export the audit log

The hub writes one chain for the team. It writes each audit record in the same state update as its action. The log covers `member.added`, `member.removed`, `project.added`, `policy.updated`, and `event.policy-denied`. The log also covers invite creation, requests, approval, redemption, and revocation. A denial record links to its Room event and includes the member's claimed decision time in `meta.decided_at` when available.

Run `bin/openplexer-hub export-audit --data-dir ./hub-data --out ./audit-export` to write the JSON export, signed checkpoint, and checkpoint JWKS. The command works with the server stopped. The HTTP export requires the `lead` role, which is the single-team hub's admin role. An ordinary member receives `403`. [Export and verify an audit log](audit.md).

To export from a running hub, use a lead token.

```sh
bin/openplexer-hub export --hub "$hub" --token-file "$tokens/lee.token" --out ./audit-export
```

`export-audit` also accepts `--hub`. Both forms save `export.json`, `checkpoint.jws`, and `jwks.json` as private files. Both preserve existing files. The command fetches the checkpoint JWKS after downloading the export.

## Data directory and operational limits

Use one server on one host per data directory. The hub uses a file lock to coordinate the server and CLI, and atomically replaces `state.json` when it changes. Hub requests and admin commands read the snapshot into memory. Room history and audit records accumulate, so disk use, memory use, and write time grow.

Protect `state.json` and its backups. It contains the separate ES256 policy and checkpoint private keys, member token hashes, policies, Room history, claims, and the audit chain. Back it up to preserve the keys, the stable team ID, Room sequence numbers, and audit history. The hub initializes audit state in older data directories on the first audited action, export, or checkpoint key request. The audit chain starts with the first audited action. The hub keeps the public checkpoint key history. The local daemon filters posts before sending them. The hub validates event schemas. Server-side content filtering remains open for direct API callers. Keep sensitive material out of Room bodies. The [trust model](trust-model.md#decisions-settled-by-the-single-team-hub) records these choices.

With 50 members, five projects, and 5,000 Room events, the Go disk benchmark wrote 682 bytes per update for a member file, 34,552 for a team file, and 1,672,250 for the main snapshot. The Go hub keeps one private file per member in `member-sync/` and scans those small files at startup and daily, while reads hide values at 30 days.

# Trust model

> [!NOTE]
> This page describes the design OpenPlexer ports from the existing TypeScript implementation and records which choices have shipped. A paragraph that starts with **Existing implementation** states what that implementation does at commit `7d80045a`. **OpenPlexer** describes the Go implementation. **OpenPlexer design** records a choice settled by the scope or a plan issue. **Recommendation** marks a proposal. A paragraph with no label is an overview, advice to the reader, reasoning such as a comparison of options, or a property of git or of hashing that holds for any implementation. A list or a table belongs to the paragraph that introduces it. Each tag such as (S6) names a file in the existing implementation, which is not public. [Sources](#sources) lists the files. [Open decisions](#open-decisions) lists what is not settled.

This page is for a developer who decides whether to install the hooks, and for the security reviewer who advises them. It explains what the design guarantees, what it does not, and the reason for each limit. [Concepts](concepts.md) defines the parts, and the [glossary](glossary.md) defines the shared terms. The [architecture and privacy guide](architecture-and-privacy.md) summarizes these guarantees and describes what the Go implementation sends and stores.

## What the hooks guarantee, in short

OpenPlexer provides these guarantees.

- When an installed hook runs and finishes, it can block a write that the policy denies if the hook recognizes the target before the tool runs. The coding agent receives the reason.
- With a hub configured, the daemon can send filtered Room posts with paths, identifiers, and prose. OpenPlexer sends no file contents or raw tool payloads as part of its protocol.
- A load or sync verifies a policy before storing it. The gate verifies the stored signature against the local key set when it opens. It can keep using that policy while the hub is unreachable.
- With a trusted checkpoint, a verifier can check that the records' nine hash-covered fields, in chain order, match the signed history through the checkpoint's record count. Display fields such as `id` can change without affecting this check. [Audit verification limits](audit.md#what-the-verifier-cannot-prove).

The hooks do not give you these things.

- Protection from a person or a program that sets out to get around the gate. The daemon runs as your OS user. Anything that runs as your OS user can stop the daemon, edit its files, or write through a path that the hooks do not see.
- A guarantee that no code and no secret reaches the hub. The filters on free text are heuristics.
- Proof that an audit log is complete. Without a checkpoint, nothing shows that the end of the log was not cut off, or that the whole log was not rebuilt.

## It protects against agent overreach, not against a malicious insider

**Existing implementation.** The security summary scopes the system to accidental agent overreach and to coordination between people. It states that the system does not protect against a malicious insider, a compromised developer account, or an administrator who controls the hub database (S1). The threat test plan treats Room authors, agent-written text, and client-supplied identifiers as untrusted input. It treats team administrators and the hub operator as trusted. It puts a same-user bypass of the daemon and a malicious database administrator outside the prevention claim (S2).

**Existing implementation.** The code agrees with that scope. ADR 0002 records local prevention as not achievable, because the daemon runs as the same OS user as the coding agent (S6). The hub keeps the private key that signs policy in its own database, so whoever controls that database can sign a policy (S28).

**Existing implementation.** Room text reaches the context of other developers' coding agents, so a Room author can try to steer another agent with it. The existing implementation quotes and frames that text. Its threat test plan states that heuristics miss attacks and that framing is not a permission boundary (S2).

**OpenPlexer design.** OpenPlexer keeps that scope. The gate constrains the coding agent. The cases it is built for are an agent that follows a prompt into code that another team owns, and two agents that start the same work. The design trusts the developer who runs the coding agent, the team lead who operates the hub, and the hub's database. It treats every string that an agent or a Room author writes as untrusted input.

A tool that runs as the developer cannot hold a boundary against the developer. That boundary needs the daemon to run as another OS user, or needs hooks in configuration that only an administrator can write.

**Existing implementation.** ADR 0002 names Claude Code's managed settings as the only route to real local prevention for Claude Code. It puts that route out of scope, because it needs an elevated install on each OS (S6).

**Recommendation.** Leave the managed-settings route out of the foundation. It changes what an install costs a developer, so it needs a decision of its own. [Open decisions](#open-decisions) lists it.

## Metadata and agent prose leave the machine, file contents do not

### What the existing daemon sends

**Existing implementation.** The daemon sends these classes of data to the hub.

| Data | When | What a reviewer should know |
|---|---|---|
| Handshake | On each connection | The agent's bearer token, the protocol versions, the client name and version, and the capabilities that the adapter reports (S13). The capabilities are self-reported and not attested (S1). |
| Presence | While connected | Active or idle state, and the number of write records not yet delivered (S13). |
| Claims | When an agent claims work, or after a write | Project-relative paths, the intent text, the item, the duration, the claim mode, the repository identifier, and an `implicit` flag. The flag marks a claim that the daemon made by itself after a write (S13). |
| Room prose | When an agent or a person posts | Status summaries, decisions, questions, answers, and blocked notices (S7). The daemon filters the text first. [Free-text filtering is a heuristic](#free-text-filtering-is-a-heuristic) explains the limits. |
| Denials | When the gate denies an action | The action, the path, the rule, and the area (S18). An area is a named set of path patterns in the policy (S26). A path outside the project goes as an absolute local path. For a denied command, the event carries a shortened copy of the refused command, at most 200 characters (S22). |
| Write records | After a covered write | The repository identifier, the branch, the project-relative path, the git blob id, the tool, the session, and the time (S15). |
| Read receipts | After Room content reaches the agent | The ids of the Room events that were shown to the agent (S5). |
| Injection counters | After context is injected | The hook name and the number of characters injected. The counter carries no text of the digest, which is the summary of Room activity that the hooks inject into the agent's context (S1, S36). |
| Policy requests | On connect | The project id, to fetch the policy bundle and the overrides (S24). An override is a temporary permission for one area that lasts for one use, for one piece of work, or until a set time (S26). The daemon also sends an unauthenticated request for the hub's public keys (S23, S11). |

**Existing implementation.** The repository identifier is a name the developer configures. Without one, it is the git remote URL with the scheme, the credentials, and the port removed, such as `github.com/Org/Repo`. Without a remote, it is the name of the repository directory (S14).

A git blob id is a hash of a file's contents. It reveals no contents. Anyone who holds a copy of the file can still confirm that it matches, and a short file with few possible contents can be guessed from its blob id. These are properties of git, not of the implementation.

**Existing implementation.** The telemetry contract excludes file contents, diffs, patch text, and raw tool input and output (S1). The one exception is the refused command in a command denial. A tool summary carries an operation and a path, such as `edited api/handler.go` (S7). For a Codex `apply_patch`, the adapter sends the paths that the patch names, and never the patch text (S1, S3).

**Existing implementation.** The hub stores Room history, write records, policies, and audit records in its database, with no scheduled deletion. Data stays until an operator removes it (S1).

### What OpenPlexer sends

**OpenPlexer.** Local hooks and file-based policy use need no network. When configured for a hub, `policy sync` fetches policy on demand, and the daemon fetches it on startup and periodically. The daemon sends authenticated Room resumes and queued posts to the configured hub. A hook can queue a reduced `policy.denied` event for a policy verdict with a valid session ID. The local decision log stays on the machine. OpenPlexer sends no background metrics, write records, blob IDs, read receipts, or injection counters.

**OpenPlexer.** The daemon sends only the approved fields for the post types it supports. The authenticated HTTP requests carry the project or Room ID in the route and use member bearer authorization. Queued posts carry an idempotency key. The public JWKS request carries no bearer token. [Decisions settled by the hub connection](#decisions-settled-by-the-hub-connection).

### Phase 7 Room context design

**OpenPlexer design.** Each developer can enable Room context for a hub home. The default is off. The daemon saves a private local view from the authenticated Room stream. The context command, supported agent hooks, and installer-managed local MCP server read it. A cached view can be out of date. The Room's team-wide access also applies to questions addressed to one member. [Room view and delivery design](agent-context-design.md)

**OpenPlexer design.** The context command, hooks, and MCP use the same Room framing. Each quoted JSON row uses display-safe attribution from the authenticated member and the event's reported agent ID. The display can show `[omitted]` for either value. The daemon's secret and code checks run on full display fields before storage and again before rendering. Each field, row, and frame has a display limit. Hook output places Room text only in the advisory context field. [Framing and safety](agent-context-design.md#2-room-text-as-data-150)

Framing is not a permission boundary. A model can still follow a harmful suggestion from the Room. Policy still decides every action the gate checks. The agent's own approval flow still applies. A claim, including an exclusive claim, can cause an advisory warning. [Overlap warnings](agent-context-design.md#6-warn-before-overlapping-writes-154)

**OpenPlexer design.** The daemon sends filtered implicit claim requests, renewals, and session-end releases. MCP can queue explicit claim operations and filtered decisions, questions, and answers. With context enabled, decisions can also carry filtered scope paths or patterns. The digest, prompt deltas, ranking inputs, and delivery state stay on the machine. An agent that receives text can pass it to its model provider or save it in a transcript under that agent's settings. [Planned outbound fields](architecture-and-privacy.md#planned-room-context)

### Free-text filtering is a heuristic

**Existing implementation.** Before an event leaves, the daemon scans every string in it for known secret patterns, and drops the whole event when it finds one (S7, S8). For the prose events, such as status and decision events, it also replaces fenced code and code-shaped prose with a placeholder. The hub runs both checks again before it stores an ordinary event (S10).

**Existing implementation.** Denials and overrides feed the audit log, so the daemon never drops them for their content. It replaces a field that contains a detected secret with a redaction marker, cuts strings at 300 characters, and marks the event as flagged when its text looks like code (S9).

**Existing implementation.** The security summary states these limits (S1).

- Prose can contain code or a secret that the heuristics do not recognize. Known patterns are not a complete credential detector.
- Some fields are not checked for code, and short signatures are allowed by design (S4, S7).
- Text that the hub rejects has already reached the hub's memory.
- A program that holds the agent's credential can send to the hub directly and skip the daemon's filters. The hub's checks still run, but they are the same heuristics.

**Existing implementation.** A secret that the detector misses in a denial or an override goes into the audit log, which is append-only and hash-chained. Removing the secret later breaks the chain from that record onward (S9).

**OpenPlexer.** The daemon rejects posts with recognized secret or code patterns in prose and checks identifiers and path fields separately. For queued denials it uses a fixed rule and omits unsafe targets. The hub validates events but does not repeat the daemon's content checks. The hub audit record for a denial links to the Room event and leaves out its body.

Treat the Room as a shared channel that the hub operator can read. The filters catch the common accident, such as a pasted token or a code block, and no more than that. Do not put credentials, source code, or personal data in Room prose.

### The sent log shows what left the machine

**Existing implementation.** Each process that uses the daemon's code to talk to the hub appends every WebSocket frame and every HTTP request to a local log in the daemon's home directory. Each entry has the time, the channel, the destination origin, the message type, the size, and the payload text. HTTP entries also carry the headers that the daemon set. The log replaces credential fields and the `authorization` header with `[redacted]`. When it cannot parse a message that carries a credential, it withholds that message's whole payload. It changes nothing else. It logs an HTTP request before it sends it, so a failed request appears too. The log rotates at 4 MiB and keeps five files (S11). A `sent` subcommand of the existing command-line tool filters the log by time, type, and channel, and prints either a readable view or raw JSON lines (S1, S12).

**Existing implementation.** The log is evidence from a daemon that behaves as designed. It lives in a directory that your OS user can write, and it does not record traffic from a program that skips the daemon's code. The security summary describes how to check the log against a capture from a logging proxy between the daemon and the hub (S1).

**OpenPlexer.** The daemon has no sent log. The local audit log records policy decisions, and the Room outbox holds filtered posts pending delivery. Neither records all requests that the daemon sends.

**Recommendation.** Port the sent log. It is the only record on the developer's machine of what the daemon sent, so it is how a developer checks the claims in this section without extra tools.

## The gate stops what the hooks show it, and nothing else

### Hook coverage differs for each coding agent

**Existing implementation.** The two adapters cover different tools. In the table, a private area is an area that the policy denies for reading and writing unless a role or an override grants it (S26). The system area is a built-in area that holds the coding agent's settings, the MCP config, the git hooks, and the daemon's project files. It refuses every write through a covered tool, and no override opens it (S6).

| | Claude Code | Codex (`codex-cli` 0.164.0) |
|---|---|---|
| Tools that reach the gate before they run | `Write`, `Edit`, and `Bash` (S17) | `Bash` and `apply_patch` (S3) |
| Writes recorded after they run | The same tools | The same tools |
| Reads of a private area | Denied by a native `Read` deny rule that the adapter writes into the Claude Code settings (S17) | Not enforced. Codex has no equivalent rule (S3). |
| Reads through the shell, such as `cat` | Not checked. The hooks never evaluate a `read` action (S18). | Not checked |
| Before any hook runs | Nothing beyond the install | The user trusts the project and approves each hook in Codex. Until then, no hook runs (S3). |
| A config change during a session | The `ConfigChange` hook blocks a change to a settings file in the system area (S6) | No such event. Codex marks an edited hook as modified and stops running it until the user approves it again (S3). |

**OpenPlexer.** The installed hooks run before the tool call. Claude Code covers `Write`, `Edit`, `NotebookEdit`, and `Bash`. Codex covers `Bash` and `apply_patch`. The hooks evaluate covered writes and evaluate shell commands as commands when the verified policy role lists command grants. Neither adapter gates reads or evaluates `git.push` as a policy action. [Claude Code hooks](hooks-claude-code.md#what-the-hook-sees), [Codex hooks](hooks-codex.md#what-the-hook-sees).

### Actions outside the hooks are not seen

**Existing implementation.** The gate sees only the tool calls that the hook matchers name. These actions do not reach it.

- An MCP tool call, and a Codex hosted tool (S3, S17).
- A call to a file tool that the hook matcher does not name. That call is not gated (S17).
- A program that the developer or the agent starts outside the coding agent's tools.
- A write to a path outside the project tree. The policy governs only project-relative paths. The one exception is the daemon's home directory, which the gate protects when a policy is loaded (S18).
- Git operations that get around the git hooks. The git hooks are advisory, and a process that controls its own environment or writes the repository's internals gets around them (S6).

**OpenPlexer.** Calls outside the configured hook matchers do not reach the gate. For a matched call, the hook blocks a recognized write if it cannot resolve the call's working directory to a project. With a recognized working directory, a write to an unguarded path outside every recognized project makes no file-policy query. The hook blocks writes it recognizes to guarded paths. A hook cannot stop work done by a process outside the coding agent.

### Shell write checks

**Existing implementation.** The check before a shell command recognizes common explicit destinations. A command that writes through an interpreter, a script, or a destination built at run time is not seen before it runs (S18).

**Existing implementation.** After the command, the daemon compares the working tree with a snapshot from before the command, and judges each changed path the way the gate judges a target. A denied path produces a warning to the agent and a denial event, but the file is already written (S19). If the snapshot does not finish in time, the check after the command records nothing for that command (S20). On Windows, Codex runs shell commands in PowerShell, which the check before the command covers poorly, so most PowerShell writes reach only the check after the command (S3).

**Existing implementation.** The check after the command uses the tree snapshot code of the write ledger (S20). Its warning tells the agent that the GitHub check will reject the change (S19).

**OpenPlexer.** The hooks recognize some shell write targets before execution. There is no check after the command. A write that the hook cannot find is outside this coverage. [Decisions settled by the hook adapters](#decisions-settled-by-the-hook-adapters).

### When a hook fails

**Existing implementation.** A hook that throws an error or runs past its time budget allows the action and logs a notice (S21). ADR 0002 calls this deliberate, so that a broken daemon does not stop the agent, and notes that an attacker can trigger it (S6). With no verified policy on disk, the gate allows every action (S25). Two cases fail closed. Under a policy, the gate denies an `apply_patch` whose patch text it cannot parse. The gate also evaluates a token without a member id as an unknown member, and denies that member's writes (S18).

**OpenPlexer.** With no verified policy, the hook denies every call that it judges. Claude Code blocks a call when the installed hook fails, because the entry sets `onFailure` to `block`. Codex has no such option. The hook tries to end with exit status 2 before the agent's timeout. A Codex hook whose binary is missing or killed can still let the call run. [Decisions settled by install and the hook command](#decisions-settled-by-install-and-the-hook-command) gives each case.

### The same OS user can undo all of it

**Existing implementation.** ADR 0002 lists what a program running as the developer can do. It can stop the daemon, remove or edit the hooks, edit the daemon's state files, and run a shell that the hooks do not observe (S6).

**Existing implementation.** The daemon verifies a policy's signature when the policy arrives, and the hooks read the stored copy without checking the signature again (S23). The daemon's policy, keys, and tamper-detection state are files that the same OS user can write. A program that edits or removes them changes what the gate enforces, and some of those changes produce no report (S6, S23). With no stored policy, the gate allows everything (S25).

**Existing implementation.** The gate denies writes to the daemon's home directory through covered tools (S18), and the system area protects the agent's config files from covered tools (S6). A shell outside the hooks gets past both.

**OpenPlexer design.** The Phase 1 hook denies a write through a gated tool to the OpenPlexer home and to the hook settings files of both agents, before it asks the policy and also with no policy. A program that runs as the developer, or a write that the hook does not see, gets past it.

### Tamper detection reports a bypass, it does not prevent one

**Existing implementation.** ADR 0002 provides three detections (S6).

- **System area edits.** For Claude Code, the `ConfigChange` hook runs when a settings or skills file changes during a session. When the file is in the system area, the hook blocks the change and posts a denial. The block stops the session from applying the change. It does not revert the file.
- **Drift.** When a hook runs, the daemon compares the coding agent's settings with what the daemon last wrote, and posts a status event when they differ. Detection runs inside the hooks, so it stops when the hooks stop.
- **Stale presence.** The hub marks a member stale after 90 seconds without a frame from its daemon (S16). A killed daemon becomes visible to the team. A stale mark does not say why the daemon went quiet.

Detection is the most that the design can offer against the same OS user. It turns a silent bypass into a visible one in the common cases. A program that targets the daemon can still stop the detection or give it false state.

**OpenPlexer design.** Phase 1 ports none of the three detections. [Open decisions](#open-decisions) records why.

## Policy signatures and local trust

### Signature and key distribution

**Existing implementation.** The hub signs the canonical JSON of the bundle as a compact JWS with ES256 (S29). The header carries the key id and a `typ` value that marks the JWS as a policy (S28). The daemon verifies the JWS against a JSON Web Key Set (JWKS), checks the `typ`, and uses the verified payload as the bundle (S23). The unsigned copy of the bundle that travels beside the JWS is only compared by version (S24).

**Existing implementation.** The daemon gets the JWKS from the hub's `/.well-known/jwks.json`, at the same origin it gets the bundle from, and caches it in its home directory. It tries the cached keys first and fetches again only when they fail (S23). Four facts follow from the code.

- A party that can serve the bundle at the hub URL can serve the keys too. Trust in a policy today is trust in the connection to the hub URL.
- The hub signs every bundle that it serves with its current key (S29). After a rotation, the first bundle that a daemon receives fails against the cached keys, so the daemon fetches the keys again and replaces its cache (S23). Until that happens, the cache still holds the retired key, and a bundle signed with the retired key still verifies on that daemon. Nothing revokes a key. The hub keeps publishing a retired key for a grace period, so a cache fetched during that period holds the retired key too (S28).
- One key signs both agent tokens and policy bundles. The `typ` header tells them apart (S28).
- Overrides are not signed. The daemon takes an override from a push on its authenticated connection or from an HTTP fetch, and stores it next to the bundle (S24, S23).

**OpenPlexer.** The gate verifies a bundle against the key set that the developer pins locally, with or without a hub. On sync the bundle must verify against both the hub's advertised JWKS and the local pin. A party controlling the hub URL or network path cannot make a key outside the pin pass verification. The gate rechecks stored signatures when it opens, so removing the signer from the pin stops enforcement of its bundles. An operator holding a pinned private key can sign policy that passes the signature check. The operator supplies the JWKS for `configure --keys` through a trusted channel.

A private invite supplies both the origin and the fingerprint of the policy key set. Join compares the fingerprint before sending the code or any bearer. Someone who replaces the whole link can substitute their own origin and keys. If delivery is in doubt, confirm the origin and fingerprint with the lead over a trusted channel. A lead who requires approval confirms the public invite ID with the intended recipient before approving the bound claim. The developer trusts the hub to serve the current policy and handle authenticated requests. A compromised hub sees bearer requests, can withhold policy, and can serve an older signed bundle that passes the local floor. Control of a pinned signer also permits signing new policy. [Team onboarding](onboarding.md) [Local policy gate](local-policy.md).

### Offline policy

**Existing implementation.** With the hub unreachable, the daemon keeps enforcing the last bundle that it verified, and it can verify a new bundle against the cached keys. It refuses a bundle with a lower version for the same project, which stops a replay of an older policy. A verified bundle for another project replaces the stored one, and the daemon drops the old project's overrides (S23). The daemon accepts such a bundle only when the agent's mission belongs to that project. A mission is the existing implementation's name for a piece of work in a project that agent sessions join (S24).

**OpenPlexer.** A hub-connected home uses a verified cached policy up to its freshness limit. A stale hook tries one bounded sync and blocks covered actions if the policy stays stale. Each project has a version floor that survives key or config changes and removal of the stored policy. Load and sync refuse lower versions and different content at the floor version. A hub home requires bundles to match its configured project. A file-based home can switch projects when no policy is in force. [Issue 20](https://github.com/Multiplexer-si/OpenPlexer/issues/20) and [what a load accepts](local-policy.md#what-a-load-accepts).

### Policy freshness and the local clock

**Existing implementation.** A bundle carries a version and a project id, and no issue time or expiry (S26). The daemon enforces a bundle until a newer one arrives, however long that takes. While a machine is offline, it keeps the old rules. A member whom a lead removed from a role keeps that role's grants on that machine, and an override that a lead revoked stays in force until the next connection. An override with an end time expires by the local clock (S27).

**OpenPlexer.** The hub-connected gate measures age from the last authenticated policy fetch. The default is five minutes. It uses the laptop's wall clock and the local limit in the home configuration. A missing or future confirmation is stale. Moving the clock back within the confirmation window reduces the measured age. The laptop owner controls the home configuration, registry, pinned keys, hooks, and clock. These are part of the local trust model.

The bundle format has no signed freshness field. A successful authenticated sync can confirm the same version again. A file load or daemon restart cannot extend a hub confirmation. A local-only home uses a separate age advisory, 14 days by default, and keeps using the verified file bundle. [Offline and stale](local-policy.md#offline-and-stale)

### What a same-user attacker can still do with the policy

**Existing implementation.** A program that runs as the developer can still do these things.

- Edit or remove the daemon's policy and key files, and so change what the gate enforces (S23, S25).
- Write a validly signed older bundle into the policy file, which rolls the policy back (S23).
- Make a hook time out or crash, so that the hook fails open (S21).
- Use the agent's credential to post to the Room as that agent, outside the daemon's filters (S1).

Such a program cannot change what another developer's daemon enforces, and it cannot produce a bundle that verifies against the hub's real key. It cannot change the hub's policy or the audit log without hub credentials.

**OpenPlexer.** The gate stores a signed token and verifies it each time it opens. Load and sync use the version floor even after a key or config change or removal of `policy.json`. A program running as the same user can lower or remove the floor. An older signed bundle can then pass admission if the policy in force permits it. Writing an older token straight into `policy.json` can also roll back enforcement if the token passes the reopen checks. The hook guards the OpenPlexer home from covered writes. When a call reaches the gate with no verified policy, it tries to record `policy.unenforced` in the local audit log. A program running as the same user can replace the key set or edit the audit log. [The states of a policy](local-policy.md#the-states-of-a-policy).

## The audit chain proves the records agree, not that the log is complete

### What the hash covers

**Existing implementation.** The hub keeps one chain for each team. The existing implementation calls a team a workspace, so the hash input that names the team is `workspace_id` (S31, S34). The hash of a record is SHA-256 over two inputs, in this order (S31).

1. The hash of the previous record, as 64 lowercase hexadecimal characters. The first record uses 64 zeros.
2. The canonical JSON of the record's fields `workspace_id`, `actor_member_id`, `agent_session_id`, `action`, `target`, `reason`, `meta`, `flagged`, and `created_at`.

**Existing implementation.** Canonical JSON sorts object keys by UTF-16 code units at every depth, keeps array order, and drops whitespace and undefined members (S30). `created_at` is an ISO-8601 string with millisecond precision (S31). Because `flagged` is hashed, the moderation flag cannot be removed without breaking the chain.

**Existing implementation.** The hash does not cover the record's numeric id, which orders the chain in the database. It does not cover the fields that the API derives when it reads a record, `result` and `agent_member_id` (S31, S35). The database enforces the append-only rule, so a database administrator can lift it (S34).

### What a verifier can prove from a chain alone

A verifier that holds only the chain can prove two things for each record. Its contents match its hash, and it names the hash of the record before it. So a change to one field of a record, a record removed from the middle, a record inserted, and two records swapped all break the chain at that point. That holds only while nobody recomputes the hashes after the change. The hash uses no key, so anyone who can write the records can recompute every later hash.

The chain alone cannot prove these things.

- **Completeness.** A chain cut off after record *n* is a valid chain of *n* records.
- **That it was not replaced.** Someone who can write the store can rebuild the whole chain from the genesis hash with altered records, and every hash checks.
- **That the records are true.** The chain holds what the hub wrote. A denial that a daemon never sent, and an action outside the hooks, have no record.
- **When a record was written.** `created_at` comes from the hub's clock.

### The existing verifier starts from genesis and has no checkpoint

**Existing implementation.** The verifier reads one team's records from the hub database in id order, starts from the genesis hash, and reports the first record whose link or hash is wrong (S32, S33). It takes no checkpoint as input, and it does not read an export. The hub's export, in JSON or CSV, carries `prev_hash` and `hash` for each record (S35). The export lists records newest first and accepts filters, so a filtered export is a subset whose links do not join. The CSV form leaves out `workspace_id`, which is a hash input. It also puts an apostrophe before a cell that starts with `=`, `+`, `-`, or `@`, to stop spreadsheet formulas (S36). A verifier cannot recompute the hashes from a CSV export as written.

**OpenPlexer.** The standalone verifier checks a JSON export offline. It reverses the newest-first array and checks the chain from genesis. A failed check identifies the rule and the record or checkpoint when the rule has that location. Without a checkpoint, a valid result states that completeness is not proven. [Issue 25](https://github.com/Multiplexer-si/OpenPlexer/issues/25), [audit usage and limits](audit.md#verify-offline).

### How a verifier obtains a trusted checkpoint

A checkpoint pairs a position in the chain, the record count, with the tip hash, which is the hash of the record at that position. With a checkpoint, the verifier checks that the export holds a record at that position with that hash. That proves the export extends the history that the checkpoint saw. A log that someone cut off before the checkpoint fails, and so does a log in which someone changed any record up to the checkpoint. Records after the newest checkpoint stay unanchored.

The hard part is where the checkpoint comes from, so that the hub operator cannot rewrite it too. There are three options.

**A signed tip hash that the hub publishes.** The hub signs a small object that holds the team, the record count, the tip hash, and the time, and serves it with each export or pushes it to every connected daemon. The verifier checks the signature offline against a public key. A later rewrite becomes provable. Two signed checkpoints for the same count with different hashes are evidence, signed with the hub's own key, that the history changed. On its own, a signed checkpoint proves nothing against the operator, who holds the key and can sign a checkpoint for a rebuilt chain. It has value only when someone outside the hub keeps the old checkpoints.

**Tip hashes that the team records outside the hub.** A lead copies the tip hash into a place that the team already protects, such as a commit in a reviewed repository, or each daemon keeps the tip hashes that it receives. The record is independent of the hub. With a copy on each developer's machine, a rewrite has to get past every developer. An unsigned hash is only a claim by whoever recorded it, though, and the hub operator can dispute it. A manual step is also easy to skip.

**An external timestamping service.** The hub submits the tip hash to an RFC 3161 timestamp authority or to a public transparency log, and stores the receipt. This is the strongest evidence of when the chain had that state, and it is independent of the team. It adds a third party and a network dependency to a hub that a single team runs for itself. The verifier needs the authority's certificate or the log's public key, and an outage of the service leaves gaps.

All three options can be checked offline. A hash committed to a repository needs only the repository, and an RFC 3161 token verifies against the authority's certificate. What a signature adds is attribution. The hub cannot disown a checkpoint that it signed, so a kept checkpoint that the chain contradicts is evidence against the hub, and not only a claim by whoever kept it.

**OpenPlexer.** The hub signs a checkpoint for each export. The verifier takes a trusted checkpoint JWKS and zero or more checkpoints. Pushing checkpoints to daemons and keeping them in daemon storage are later work. [Decisions settled by the audit contract](#decisions-settled-by-the-audit-contract).

A daemon holds no chain, so it cannot check that a new checkpoint extends an old one. On its own, a daemon detects only two different checkpoints at the same count. The proof of a rewrite comes when a verifier compares a kept checkpoint with the chain that it is given. If the chain has no record at the checkpoint's count with the checkpoint's tip hash, the chain is not the history that the hub signed earlier. That is why a daemon must keep the old checkpoints. A daemon that kept only the latest few would lose them to a hub that rebuilds the chain and pushes a few checkpoints with higher counts.

**OpenPlexer.** The hub keeps publishing every checkpoint signing public key. A keeper stores the checkpoint JWKS with the checkpoints. The verifier can use a trusted kept copy of the old key offline. To show a rewrite to someone else, that person also needs evidence that the hub published the key. A keeper could invent both a key and a checkpoint.

## Open decisions

Each item below is a compatibility or trust decision that is not settled. The issue named with an item is the one that it belongs to.

- **Whether a bundle carries a signed issue time.** Phase 6 keeps the v1 format and uses local time from authenticated hub sync for freshness. A signed issue time would need a versioned bundle field and a way to handle an unchanged bundle. [Policy age design](onboarding-design.md#7-policy-age-and-the-gate-96).
- **What a bundle for another project does once a daemon follows missions.** A file-based home can switch projects when no policy is in force. The new project's version floor still applies. The hub daemon binds its home to one project. Automatic switching stays open until missions have their own authorization contract. [Issue 20](https://github.com/Multiplexer-si/OpenPlexer/issues/20).
- **Whether the gate detects a rollback written into `policy.json`.** Load and sync check the project floor after key changes, config changes, or removal of `policy.json`. Reopen still enforces an older token written directly into `policy.json` if it passes the reopen checks. A same-user edit to the floor can also allow a rollback through load or sync when no newer policy is in force. Detecting a same-user rollback remains open. It needs a trusted version floor outside that user's writable files. [Issue 20](https://github.com/Multiplexer-si/OpenPlexer/issues/20).
- **Whether OpenPlexer offers the managed-settings route.** Hooks in Claude Code's managed settings give real local prevention, but they need an elevated install on each OS. The Phase 1 `install` writes the user and project files only. An elevated install belongs with the platform packages. [Issue 29](https://github.com/Multiplexer-si/OpenPlexer/issues/29).
- **Whether tamper detection ports.** Phase 1 has no `ConfigChange` block and no drift check. A drift check compares a settings file with the last write of the daemon. The Phase 1 `install` keeps no copy of the bytes that it wrote. Its install journal records only the agent, the hook file, the project root, and the outermost thing that it added, and `uninstall` finds the entry by its command. The hook denies a write to the settings files through a gated tool. A person or another program can still change those files.
- **Whether private-area reads stay unenforced where they are today.** The hooks judge no read, so a private area is readable through both agents. The existing implementation protects Claude Code's `Read` tool with a native deny rule that its install writes. The Phase 1 `install` writes none. Open. Copying private areas into Claude Code settings on sync needs a proven translation to native rules and a way to preserve user-owned settings. Codex has no equivalent rule, and neither agent has a check of a read through the shell. [Issue 20](https://github.com/Multiplexer-si/OpenPlexer/issues/20), which delivers policy updates.
- **Which hook versions support Room delivery.** Phase 7 settles which events and fields to try. Real-agent checks still need to establish context delivery, advisory warning behavior, and which successful tool writes can produce claims. [Agent context open questions](agent-context-design.md#open-questions)
- **Whether the sent log ports.** Open. A sent log needs its own retention and credential-redaction rules. [Issue 20](https://github.com/Multiplexer-si/OpenPlexer/issues/20).
- **Whether the hub repeats the content filters.** The single-team hub validates Room events and removes the client-supplied `flagged` field. Server-side secret and code detection stays open until there are shared detector fixtures for clients and hub admission. [Issue 19](https://github.com/Multiplexer-si/OpenPlexer/issues/19) and [issue 20](https://github.com/Multiplexer-si/OpenPlexer/issues/20).
- **Whether read receipts are part of the Room contract.** The existing daemon reports which Room events reached the agent, and the scope list does not name receipts. [Issue 20](https://github.com/Multiplexer-si/OpenPlexer/issues/20) tracks the choice. Decided by the operator on 2026-11-18: version 1 sends no read receipts. [The Room contract](../spec/room/README.md#defaults-that-wait-for-the-operator) records the default and its reason.
- **The undecided event types.** The owner decides on `request`, `handoff.*`, `artifact`, `ledger.adopted`, and `check.timeout-pass`, and each would add data that leaves the machine. [Issue 4](https://github.com/Multiplexer-si/OpenPlexer/issues/4) tracks the choice. Decided by the operator on 2026-11-18: version 1 skips and counts all nine events. [The Room contract](../spec/room/README.md#defaults-that-wait-for-the-operator) records the default and its reason.
- **The wire format of the digest.** The digest is in scope as daemon behavior but not as a v1 contract, and it is the path by which Room text reaches the model. [Issue 20](https://github.com/Multiplexer-si/OpenPlexer/issues/20) tracks the choice. Decided by the operator on 2026-11-18: version 1 defines no digest message. [The Room contract](../spec/room/README.md#defaults-that-wait-for-the-operator) records the default and its reason.
- **Whether the Go filters must match the existing detectors case for case.** Exact parity stays open. The Go daemon rejects posts with recognized secrets or code-shaped prose, including short type signatures. A shared detector corpus would pin the remaining differences. Until then, keep source and credentials out of Room text. [Issue 20](https://github.com/Multiplexer-si/OpenPlexer/issues/20).
- **How to remove a secret that reached the audit log.** The operator kept this decision open on 2026-11-19. An append-only chain cannot drop a hashed field without breaking its hash and every later hash. [Issue 23](https://github.com/Multiplexer-si/OpenPlexer/issues/23).

## Decisions settled by the audit contract

The operator made these decisions on 2026-11-19. [Issue 23](https://github.com/Multiplexer-si/OpenPlexer/issues/23), [audit contract](../spec/audit/README.md).

- **Checkpoint format.** An ES256 compact JWS signs the version, workspace ID, count, tip hash, and issue time. Its protected `typ` is distinct from the policy bundle's.
- **Checkpoint signing keys.** The hub signs checkpoints with a dedicated ES256 key and `kid`. It publishes every checkpoint public key it has used in a checkpoint JWKS. Keepers store the JWKS next to the checkpoints.
- **Distribution.** The hub ships a signed checkpoint with each export. A later phase will push checkpoints to connected daemons. Each daemon will keep every checkpoint it receives.
- **Verification.** The verifier checks the export and each checkpoint's signature, workspace, count, and tip. Two authenticated tips at the same workspace and count must agree. Without a checkpoint, the result says completeness is not proven.
- **JSON exports.** The verifier reverses the newest-first export. A nonempty filtered export that omits genesis or leaves a gap fails the chain check. An empty export or a contiguous prefix needs a later checkpoint to detect a missing suffix. CSV verification stays out of scope.
- **Hash compatibility.** Version 1 keeps the existing hash inputs. It uses the previous hash as hexadecimal text followed by canonical JSON with UTF-16 key order and the reference's string and number rules. [Canonical JSON contract](../spec/canonical-json/README.md).
- **Workspace identity.** `workspace_id` names the team. A single-team hub uses one stable ID for its team in audit records and checkpoints.

## Decisions settled by the hub connection

[Issue 20](https://github.com/Multiplexer-si/OpenPlexer/issues/20) connects the gate and Room client to the hub.

- **Policy keys and revocation.** Enrollment requires an explicit JWKS pin. A sync verifies the signed bundle against the advertised JWKS and against the pin. Operators remove retired or revoked keys by re-pinning. Removing the signer invalidates a cached bundle at the next gate open.
- **Transport.** The agent accepts HTTPS and loopback HTTP. Requests refuse redirects. The public JWKS request carries no member token.
- **Credentials.** The developer installs the member bearer token in `config.json` with mode `0600`. The hub authenticates Room authors from that token. A token stays valid until the operator removes the member, and the developer can install a replacement with `configure --token-file`. A revoked token blocks authenticated network requests immediately. A hub-connected gate can still evaluate its cached bundle until the local age limit. Removing a policy grant takes a higher bundle version and a successful sync.
- **Overrides.** A permission-widening override requires its own signed contract. Until that exists, the gate ignores override inputs, including anything reported in Room events.
- **Denials.** The hook queues the action and a filtered policy target. The adapter makes a write target inside a recognized project relative to its project root before the policy check, even when the tool input names an absolute path. The Room can receive that relative path if it passes the content filter. The filter uses `[omitted]` for `exec` and `git.push` and for any resulting policy target that is still absolute or otherwise unsafe. The Room gets a fixed reason. Command text and detailed rules stay local.
- **Repository identifier.** Use the ID the lead set with `add-project -repo`. The sole repository in the signed bundle supplies the ID for file queries. The daemon derives no identifier from the Git remote or directory.
- **Room delivery.** The daemon resumes a Room stream with its saved cursor and writes received events to standard output. The hub offers an advisory claim API. The installed hooks currently use local policy. Phase 7 specifies opt-in Room context and overlap warnings. [Phase 7 Room context design](#phase-7-room-context-design)
- **Outbound data.** The daemon filters supported Room posts before queueing and again before sending. It makes policy and JWKS requests, sends Room resume envelopes with a cursor, and posts Room events with idempotency keys. There are no presence, ledger, metrics, audit export, or raw tool payloads on this connection.

## Decisions settled by the single-team hub

The [single-team hub](hub.md) implements these choices from [issue 19](https://github.com/Multiplexer-si/OpenPlexer/issues/19).

- **Where the hub keeps its keys.** Initialization generates separate ES256 policy and checkpoint keys. The hub keeps both private keys in its owner-only state file and serves each set of public keys at its own JWKS endpoint. Bearer tokens are random and the hub stores SHA-256 token hashes. Automatic key rotation stays open. Daemon re-pinning is explicit.
- **What the hub operator controls.** The operator can manage members, read and change the hub's stored state, withhold updates, and sign policy and checkpoints with the hub's keys. All active members can access every project and Room in the team. The hub protocol gives the operator no access to local files or controls for replacing a client's pin. Revoking a token cuts off authenticated requests. A cached hub policy can still decide actions until the client age limit. A checkpoint kept outside the hub can expose a rewrite of the history it covers. [How a verifier obtains a trusted checkpoint](#how-a-verifier-obtains-a-trusted-checkpoint).
- **What the hub retains.** The hub keeps all Room history and the latest signed policy for each project. Released leases leave the active store. The next authenticated claim operation in an existing Room removes expired leases and records their expiry in Room history. Revocation removes the member's token hash and sync observations. The hub keeps the last policy fetch and last live Room connection observations for up to 30 days. [Member sync state privacy](architecture-and-privacy.md#member-sync-state) The hub also keeps the team audit chain and signs a checkpoint at export. Room and audit history have no automatic pruning. [Issue 24](https://github.com/Multiplexer-si/OpenPlexer/issues/24), [audit export](audit.md#export-from-the-hub).

## Decisions settled by the hook adapters

The adapters of [issue 14](https://github.com/Multiplexer-si/OpenPlexer/issues/14) settle these items. [Claude Code hooks](hooks-claude-code.md) and [Codex hooks](hooks-codex.md) list what each hook sees and what it does not.

- **Which tools each adapter's hooks match.** The Claude Code hook matches `Write`, `Edit`, `NotebookEdit`, and `Bash`. The Codex hook matches `Bash` and `apply_patch`. Each list is the table of tools in the adapter, and the matcher string of the hook entry is built from that table, so the two cannot differ. The lists were checked against the hook documentation of Claude Code 2.1.326 and Codex 0.167.1. The existing implementation leaves `NotebookEdit` out of its matcher, and the new adapter adds it, because Claude Code 2.1.326 has that tool and it writes a file. No tool outside the two lists is gated, and every such tool is a gap that the two pages name.
- **Whether the check after a shell command survives without the write ledger.** It does not. The existing check needs the tree snapshot of the write ledger, which the foundation leaves out, and no adapter of this repository takes a snapshot. A shell command is judged before it runs, by the files that the line names. A write that the line does not name is not seen, and nothing looks at the tree after the command.
- **Whether the git hooks port.** They do not. The scope of the adapters is the hooks of the coding agents. The git hooks are advisory, they run inside git and not inside the agent, and a push or a commit that an agent starts reaches the agent hooks only as a shell command.
- **Whether the adapters fail closed on what they cannot read.** They do. An input that is not JSON, a call to a gated tool whose target field is missing, and an `apply_patch` that Codex would not accept are blocked with exit status 2. The existing implementation lets a missing target pass, and it denies an unreadable patch only when a bundle is stored. [The hook-process item in the open decisions](#open-decisions) holds what remains open.

## Decisions settled by install and the hook command

[Issue 15](https://github.com/Multiplexer-si/OpenPlexer/issues/15) settles these items. [Claude Code hooks](hooks-claude-code.md) and [Codex hooks](hooks-codex.md) give the setup, the removal, and the limits.

- **What the gate does with no verified policy.** The hook fails closed. When no policy is loaded, when the stored policy does not verify, or when the gate cannot read its configuration, the hook denies every call that it judges, with a reason that says what to do. It then judges every shell command as a command, because the role of the member is not known. A call that makes no query still passes, such as a call to a tool that the matcher does not name, or a write outside the project. The gate records each denied call as `policy.unenforced`, unless it cannot read its configuration. The existing gate allows everything with no policy, so a removed or edited `policy.json` would switch enforcement off. The cost is a blocked agent between `install` and the first `policy load`, and `install` warns about it.
- **Whether the hook process fails closed when it cannot answer.** It does, except where Codex gives it no way. The entry that `install` writes for Claude Code sets `onFailure` to `block`, so a hook that cannot start, crashes, prints bad output, or runs past its timeout of 5 seconds blocks the call. That needs Claude Code 2.1.295 or later. For both agents, the hook ends itself with exit status 2 after 4 seconds, and a Go panic exits with status 2. A call that the policy allows but the gate cannot record is denied. In Codex, a hook whose binary is missing or that is killed lets the call run. [Issue 17](https://github.com/Multiplexer-si/OpenPlexer/issues/17) tests the real agents.
- **Whether the hook protects the OpenPlexer home and its own entry.** It does. The hook denies a write through a gated tool into the OpenPlexer home, and to the user and project settings files of both agents. These are `settings.json` and `settings.local.json` of Claude Code, and `hooks.json` and `config.toml` of Codex. It denies them before it asks the policy, and also with no policy. A write into the home could replace the key set, change the member, or roll the policy back to an older signed bundle. A write to a settings file could remove the hook or switch every hook off. The policy cannot cover these files, because the user files are outside the project. The cost is that an agent cannot change these files when the developer asks it to. The existing implementation guards its home only when a policy is stored. A shell command is covered only as far as the hook reads it: the target of a redirection, the arguments of `tee`, `touch`, `rm`, `mkdir`, `rmdir`, and `truncate`, the destination of `cp`, `ln`, and `install`, every source and the destination of `mv` and of `git mv`, and the files of `sed -i`. So `mv ~/.claude/settings.json /tmp/s.json` is denied, as `rm ~/.claude/settings.json` is. The hook does not see these, and each of them can change or remove a guarded file:
  - A target with a variable, a command substitution, or a wildcard.
  - A write by a program that a command starts, such as `python3 -c`, `bash -c`, or `openplexer install` itself.
  - A command that follows another word or an opening parenthesis, such as `sudo rm`, `env rm`, `X=1 rm`, `(rm ...)`, or `then rm`, and a command that the hook does not read, such as `git rm` or `git checkout`. For `git mv`, the hook knows the options `-C`, `-c`, `--git-dir`, `--work-tree`, `--namespace`, `--config-env`, and `--attr-source` before `mv`.
  - A command that removes or moves a directory above a guarded file, such as `rm -rf ~/.claude` or `mv ~/.claude /tmp/c`. The hook guards the OpenPlexer home as a directory, and each settings file as a file.
  - A command that copies or moves a file into the directory of a settings file and names only the directory, such as `cp settings.json ~/.claude/`.
  - A path that reaches the file by another spelling: through a symbolic link, through the firmlink `/System/Volumes/Data` of macOS, or as `/tmp` for a home under `/private/tmp`.
  - A relative path after `cd`.
- **How the hook finds the project.** The hook reads each path from a project root. It finds the root of the `cwd` of the call, and the root of each file that the call writes, by one rule, and it judges a write by the project that holds the written file. So a write from a linked worktree into its main checkout is judged as a path of the main checkout, a write from a recorded project into a recorded project around it is judged from the outer root, and the guard covers the project settings files of both. A write to a file that no project holds is not judged, as in the existing implementation, whose fixtures pin that. A write to a file whose project the hook cannot tell is denied. A project-scope `install` records its project directory in the install journal, in the `installs` directory of the OpenPlexer home, and the root is the nearest recorded directory at or above the `cwd` of the call. The existing implementation does the same with its journal. So a `.git` below a recorded project, such as a submodule or one that an agent creates, does not move the root, and the hook of a user-scope install uses the same record. With no recorded root, the root is the outermost directory at or above `cwd` that holds `.git`. A submodule lies below that directory, and so does a repository that an agent makes with `git init web` or `mkdir web/.git`. So neither moves the root, and a write that climbs out of one is judged. A linked worktree of the outermost repository is the root while `cwd` is inside it, so a path in `.claude/worktrees/x` is judged as the same path of the repository. An agent can write a `.git` file with a write that the policy allows, so the file alone does not make a worktree. The git directory of the outermost repository must hold the record of the worktree in its `worktrees` directory, and the `commondir` and `gitdir` files of the record must name that git directory and the `.git` file. A worktree of a submodule, a worktree of another repository, and a worktree that a person moved by hand fail that check, and the root stays the outermost repository. With no `.git`, the root is the one directory that holds `.claude`, `.codex`, or `.mcp.json`. The home directory and the file system root are never the root, as in the existing implementation. The hook does not run `git`, and it does not read `GIT_DIR` or `GIT_WORK_TREE`, because the agent sets the environment of a call. A bare repository holds no `.git`, so it is not a root. The hook denies every write and every judged command in three cases, and the reason gives the `install` command that records the root. It finds no root. Two directories hold an agent directory and none holds `.git`. A directory above the outermost `.git` holds only an agent directory, where a `git init` below a project with no repository would otherwise make the root smaller. The rule has two costs. An agent that can write into the `.git` directory of the repository can register a worktree, and the policy then judges a path of that directory without its prefix. A `.git` that lies above the repository by accident becomes the root, and the policy then judges each path with a longer prefix. A recorded root wins in each case. The existing implementation takes the nearest `.git` in a project that its journal does not know, which is every project whose hooks a person added by hand, and a write that climbs out of a submodule there is not judged. With no root at all it reads each path from `cwd`. The hook guards the OpenPlexer home, so a write that the hook reads cannot change the journal, and that includes a move of a record or of the `installs` directory. A write that the hook does not see can change it, as it can change the policy file, and the item above lists those writes. One of them is an agent that runs `openplexer install <agent> --project .` inside a submodule: it records the submodule as a root, so the policy then judges a path of the submodule without its prefix. A write that climbs out of the submodule is still judged, by the project that holds the written file. Two installs of one hook file at the same time keep the record, because `install` and `uninstall` lock the journal on macOS and Linux.
- **A path in another spelling.** The hook finds the project of a written file from the path as the call spells it, so it asks the file system and does not compare the path with the root of `cwd`. On a file system that ignores case, a path that spells the root in another case is in the same project. With the root at `/Users/dev/CaseProj`, `Write /Users/dev/caseproj/api/server.ts` and `rm /Users/dev/caseproj/api/server.ts` are judged as `api/server.ts`. The existing implementation passes both. A path through a symbolic link to a project directory is judged in the same way. A path through a symbolic link that lies outside every project, to a file inside a project, is not judged, because the hook does not resolve links. Below the root, the policy matches `Api/server.ts` to the area of `api/**`, and the guard of the OpenPlexer home ignores case.
- **How install and uninstall keep the configuration of the developer.** `install` adds one entry and keeps every other byte of the file. `uninstall` finds the entry by its command, a binary named exactly `openplexer` or `openplexer.exe` with `hook <agent>`, so it removes the entry after the developer moved or edited it, and it does not remove a hook that runs a binary with a longer name. The install journal records, for each hook file, the outermost thing that `install` added: a group, the event list, the `hooks` object, the document of a file that held no JSON value, or the file. `uninstall` removes an emptied container only if `install` added it, and it deletes the file only if `install` created it. With no record it removes the emptied containers and keeps the file. The existing implementation restores a snapshot of the file and skips a file that the developer changed after the install.

## Sources

Each path is relative to the root of the existing TypeScript implementation at commit `7d80045a`.

| Tag | Path | What it shows |
|---|---|---|
| S1 | `docs/security/summary.md` | The scope, the data that leaves the machine, the limits of filtering, and the sent log |
| S2 | `docs/security/threat-tests.md` | Trusted and untrusted parties, and the remaining limit for each threat |
| S3 | `docs/security/agent-support.md` | Codex hook coverage, trust and approval, and known gaps |
| S4 | `docs/security/short-signatures.md` | The short interface signature that prose may carry |
| S5 | `docs/adr/0001-interfaces.md` | The daemon messages and the read receipts |
| S6 | `docs/adr/0002-tamper-detection.md` | The same-user posture, tamper detection, and its gaps |
| S7 | `apps/daemon/src/strip/outbound.ts` | The daemon's outbound filter and the tool summary |
| S8 | `packages/protocol/src/content-filters.ts` | The shared secret and code detectors |
| S9 | `packages/protocol/src/audit-sanitize.ts` | Redaction and truncation of audit-bound events |
| S10 | `apps/hub/src/room/moderation.ts` | The hub's repeat of the content checks |
| S11 | `apps/daemon/src/sent-log.ts` | The sent log, its redaction, and its rotation |
| S12 | `apps/daemon/src/sent-format.ts` | The readable view of the sent log |
| S13 | `apps/daemon/src/sync/client.ts` | The handshake, presence, and claim messages |
| S14 | `apps/daemon/src/ledger/blob.ts` | The repository identifier and the blob id |
| S15 | `apps/daemon/src/ledger/sender.ts` | The fields of a write record |
| S16 | `apps/hub/src/ws/presence.ts` | The 90-second stale mark |
| S17 | `apps/daemon/src/adapters/claude-code/settings.ts` | The Claude Code hook matchers and the native deny rules |
| S18 | `apps/daemon/src/adapters/claude-code/hooks/pre-tool.ts` | Target extraction, the gate order, and the denial event |
| S19 | `apps/daemon/src/adapters/claude-code/hooks/shell-flags.ts` | The check after a shell command |
| S20 | `apps/daemon/src/adapters/claude-code/hooks/shell-writes.ts` | The tree snapshot and its time limit |
| S21 | `apps/daemon/src/adapters/claude-code/hook-runner.ts` | Fail-open behavior and the time budget |
| S22 | `apps/daemon/src/adapters/claude-code/hooks/exec-filter.ts` | The 200-character limit on a refused command |
| S23 | `apps/daemon/src/policy/store.ts` | The policy file, JWS verification, and the key cache |
| S24 | `apps/daemon/src/policy/sync.ts` | Bundle and override handling on push and on connect |
| S25 | `apps/daemon/src/policy/gate.ts` | No verified bundle means no gate |
| S26 | `packages/protocol/src/policy/types.ts` | The fields of a bundle and of an override |
| S27 | `packages/protocol/src/policy/evaluate.ts` | Override expiry against the local clock |
| S28 | `apps/hub/src/identity/agent-tokens.ts` | The hub's signing key, its storage, and its rotation |
| S29 | `apps/hub/src/policy/service.ts` | The JWS over the canonical JSON of the bundle |
| S30 | `apps/hub/src/policy/canonical.ts` | The canonical JSON rules |
| S31 | `apps/hub/src/audit/log.ts` | The hash inputs and the genesis hash |
| S32 | `apps/hub/src/audit/verify.ts` | The chain walk from genesis |
| S33 | `apps/hub/scripts/audit-verify.ts` | The verifier reads the database, not an export |
| S34 | `apps/hub/migrations/0008_audit.up.sql` | The audit table and its triggers |
| S35 | `apps/hub/src/api/audit.ts` | The export order, filters, and derived fields |
| S36 | `packages/protocol/src/observability.ts` | The CSV columns, the CSV cell rule, and the injection counter |

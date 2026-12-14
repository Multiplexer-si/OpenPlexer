# Connected home, daemon and Room

## Sub-features

- `policy sync` fetches and verifies hub policy. `policy status` shows the home, role, age limit and daemon heartbeat.
- `daemon --quiet` maintains the Room cursor and refreshes policy. A second daemon cannot lock the same cursor.
- `room post` accepts a Room event on stdin. `service status --home <home>` reports service state.

## How to get to it (user POV)

Use a published [hub policy](hub.md) and trusted keys. Run `openplexer --home <home> configure --hub <origin> --project prj-shop --member mem-ana --keys <jwks> --token-file <file>`. Use the same home for `policy sync` and `daemon --quiet`. In another terminal run `openplexer --home <home> room post < spec/room/v1/examples/room-event/status.json`.

## Driving it with verify.sh

Run `verify.sh <ref> build team`. Expect `team exit=0` and only `ok` steps in `team.log`. The backend can write `src/app.ts` but cannot write `README.md`. The heartbeat appears and the hub receives the post. The cursor names the hub, room and member and records a `last_seq` of at least 1. TERM stops the daemon cleanly and removes `daemon.pid`. The daemon starts again from the saved cursor. The journey checks the cursor after each stop. The journey also checks [joining](join.md) and a hub outage.

## Gotchas

- HTTP is permitted only on loopback. A home with a hub URL refuses another hub, project or member. An offline home can change members or connect for the first time.
- The default maximum policy age is five minutes. `configure --max-policy-age` accepts one minute to one hour.
- The daemon can append `policy.confirmed` every 15 seconds. Avoid exact audit sequences.
- Failed sync leaves the last verified policy in force. The journey moves the unsigned `hub_confirmed_at` back three minutes. That exceeds the configured one-minute limit but stays within the five-minute default. Status and check-session exit 3. A write fails closed with exit 5.
- Unlike local status, check-session can try to refresh stale hub policy. Stop the hub before testing stale behavior.
- Service status queries a manager. The journey supplies stand-ins that report no installed service.

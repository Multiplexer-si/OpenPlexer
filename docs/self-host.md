# Self-host the OpenPlexer hub

Set up one project for your team, verify its first signed policy, and keep the hub running for your team. Any hosted free-tier limits apply to the hosted service. Apache-2.0 places no team-size restriction on self-hosting. [License](../LICENSE)

## Choose a hub

Use the Go hub below if you want to run the server and keep its data and backups on infrastructure you manage. Use the Cloudflare hub if you want Cloudflare to run the HTTPS service and store team data in a SQLite Durable Object on Workers Paid. Developer setup is the same on both. [Compare the hubs](hub.md#choose-a-hub) · [Deploy to Cloudflare](cloudflare.md)

## Get the binaries and service files

Use a Linux or macOS host with a local filesystem that supports file locks and atomic renames. Install jq and curl 7.55.0 or later. The service installation steps require `sudo`. For remote access, you also need a DNS name and an HTTPS reverse proxy on the hub host.

Start with [Build from source](#build-from-source). The onboarding commands need the source build from that section.

## Initialize the data directory and publish a policy

Start with a new data directory. `init` creates `state.json` and generates the signing key. Create one lead for recovery and remote policy administration. The setup saves the lead token in a fresh private directory.

```sh
data_dir="$hub_root/data"
project=prj-demo
repo=example-team/hello

mkdir -m 700 "$data_dir" &&
"$hub" init -data-dir "$data_dir" &&
tokens=$(umask 077 && mktemp -d "$hub_root/tokens.XXXXXX") &&
(
  umask 077 &&
  "$hub" add-member -data-dir "$data_dir" -id mem-lee -role lead > "$tokens/mem-lee.token"
) &&
"$hub" add-project -data-dir "$data_dir" -id "$project" -repo "$repo" &&
jq --arg project "$project" --arg repo "$repo" \
	'.project_id = $project | .repos = [$repo]' \
	"$hub_root/minimal.json" > "$hub_root/bundle.json" &&
"$hub" publish-policy -data-dir "$data_dir" -project "$project" -file "$hub_root/bundle.json"
```

The file holds the token that `add-member` prints once. Keep it private. This initial policy has no member grants. After a developer joins, publish a higher version with their grants. [Policy format](../spec/policy/README.md)

## Verify the hub on loopback

Start the hub in the background and keep this shell open for the remaining commands.

```sh
listen=127.0.0.1:8787
hub_url="http://$listen"
"$hub" serve -data-dir "$data_dir" -listen "$listen" > "$hub_root/hub.log" 2>&1 &
hub_pid=$!
```

Fetch the public key set and a signed bundle using the lead token. The local CLI should report `policy: verified`. `OPENPLEXER_HOME` puts the check in an isolated directory.

```sh
curl --noproxy 127.0.0.1 --fail --silent --show-error --max-time 2 \
	--retry 5 --retry-connrefused --retry-delay 1 \
	"$hub_url/.well-known/jwks.json" -o "$hub_root/keys.json"
{
  printf 'Authorization: Bearer '
  cat "$tokens/mem-lee.token"
} |
  curl --noproxy 127.0.0.1 --fail --silent --show-error --max-time 2 --header @- \
    "$hub_url/api/v1/projects/$project/policy.bundle" -o "$hub_root/lead.bundle.json"
OPENPLEXER_HOME="$hub_root/check-lead" openplexer \
  configure --keys "$hub_root/keys.json" --member mem-lee
OPENPLEXER_HOME="$hub_root/check-lead" openplexer \
  policy load "$hub_root/lead.bundle.json"
```

If curl cannot connect, check `hub.log` in `hub_root`. Stop the test hub before starting the service.

```sh
kill "$hub_pid"
wait "$hub_pid" 2>/dev/null || :
```

From the checkout, `deploy/smoke.sh` checks manual enrollment and policy verification for three members in a temporary directory. If the OS denies the loopback bind, the script explains the failure and exits `77`.

## Install the service

Choose the steps for your host. On the first installation, copy the initialized data directory to `/var/lib/openplexer`. If that path already holds hub state, use the upgrade steps instead. Once the service starts, use `/var/lib/openplexer` for admin commands and backups. The copy in `hub_root` is a snapshot from before the service started.

### Linux with systemd

Run the service under its own account. Use `sudo -u openplexer` to run admin commands that access the service data directory.

```sh
sudo useradd --system --user-group --home-dir /var/lib/openplexer --shell /usr/sbin/nologin openplexer
sudo install -d -m 0700 -o openplexer -g openplexer /var/lib/openplexer
sudo cp -pR "$data_dir/." /var/lib/openplexer/
sudo chown -R openplexer:openplexer /var/lib/openplexer
sudo mkdir -p /usr/local/bin
sudo install -m 0755 "$hub" /usr/local/bin/openplexer-hub
sudo install -m 0644 "$hub_root/openplexer-hub.service" /etc/systemd/system/openplexer-hub.service
sudo systemctl daemon-reload
sudo systemctl enable --now openplexer-hub
sudo systemctl status openplexer-hub
```

Read service logs with `sudo journalctl -u openplexer-hub`. [systemd unit](../deploy/openplexer-hub.service)

### macOS with launchd

Use a LaunchDaemon so the hub starts at boot. Run these commands from the hub operator's regular account. The plist sets the service to run as that account.

```sh
sudo install -d -m 0700 -o "$(id -un)" -g "$(id -gn)" /var/lib/openplexer
sudo cp -pR "$data_dir/." /var/lib/openplexer/
sudo mkdir -p /usr/local/bin
sudo install -m 0755 "$hub" /usr/local/bin/openplexer-hub
plist=/Library/LaunchDaemons/com.openplexer.hub.plist
sudo install -o root -g wheel -m 0644 "$hub_root/com.openplexer.hub.plist" "$plist"
sudo plutil -replace UserName -string "$(id -un)" "$plist"
plutil -lint "$plist"
sudo launchctl bootstrap system "$plist"
sudo launchctl print system/com.openplexer.hub
```

Read service errors in `/var/lib/openplexer/hub.log`. [LaunchDaemon plist](../deploy/com.openplexer.hub.plist)

## Give teammates an HTTPS URL

Use HTTPS for any connection off the hub host. The agent's hub transport requires TLS for non-loopback URLs. Keep the hub listener on `127.0.0.1:8787` and expose the reverse proxy on the network.

For a public DNS name, point its records at the host and allow inbound TCP ports `80` and `443` to Caddy. Install Caddy on the same host and set its Caddyfile to the following, replacing `hub.example.com` with your DNS name. Caddy obtains and renews the TLS certificate. [Install Caddy](https://caddyserver.com/docs/install) · [Automatic HTTPS](https://caddyserver.com/docs/automatic-https)

```caddyfile
hub.example.com {
	reverse_proxy 127.0.0.1:8787
}
```

Load the Caddyfile into Caddy's service. Check `https://hub.example.com/.well-known/jwks.json` from a teammate's machine to confirm the certificate and proxy work. [Run Caddy as a service](https://caddyserver.com/docs/running)

## Enroll teammates

Use [Team onboarding](onboarding.md#lead-prepare-the-signed-policy) once the HTTPS origin is reachable and the first signed policy is ready. Skip the disposable hub setup. Use your HTTPS origin and the live data directory, `/var/lib/openplexer`. On Linux, define the guide's lead helper to run commands as the service account.

```sh
hub_admin() {
  if [ "$1" = publish-policy ]; then
    sudo -u openplexer /bin/sh -c '
      cat | /usr/local/bin/openplexer-hub "$@" --data-dir /var/lib/openplexer
    ' sh "$@"
  else
    sudo -u openplexer /usr/local/bin/openplexer-hub "$@" --data-dir /var/lib/openplexer
  fi
}
```

For grant publication, the lead's shell opens the private draft. The helper passes it through a pipe created by the service account.

On macOS, define the guide's Go helper with the live data directory and run it as the hub owner. The developer follows the same join, hook trust, and login service steps as a Worker member.

For manual recovery, create a replacement credential for a free member ID. If that member already has a credential, remove it first and decide which policy grants to keep. Save the replacement in a fresh private file.

```sh
umask 077
recovery=$(mktemp -d "$hub_root/recovery.XXXXXX") &&
  sudo -u openplexer /usr/local/bin/openplexer-hub add-member \
    --data-dir /var/lib/openplexer --id mem-ana > "$recovery/member.token"
```

On macOS, run the command as the hub owner without `sudo -u openplexer`. Send the token privately and send the project ID, member ID, HTTPS origin, and trusted public keys. The developer can [configure the recovered connection](local-policy.md#connect-to-a-team-hub). They can also [load a signed file](local-policy.md#load-a-signed-file) for local-only recovery.

The Go hub has no signing key rotation command at this commit. If an operator replaces its policy key set, give existing developers the updated public keys through a trusted channel. They run `openplexer configure --keys` with that file and sync again. Create new invites with the new fingerprint and [recover outstanding links](onboarding.md#recover-a-join-or-stale-policy).

On the hub host, export the team's audit log so a reviewer can verify it offline. [Export and verify an audit log](audit.md)

## Back up and upgrade

Stop the hub and pause admin commands before taking a backup. On Linux, use `sudo systemctl stop openplexer-hub`. On macOS, use `sudo launchctl bootout system /Library/LaunchDaemons/com.openplexer.hub.plist`.

Save each archive in a fresh private directory.

```sh
backup_dir=$(umask 077 && mktemp -d "$hub_root/backup.XXXXXX") &&
backup="$backup_dir/openplexer-$(date +%Y%m%d-%H%M%S).tar" &&
(umask 077 && sudo tar -C /var/lib -cf - openplexer > "$backup")
```

Store the archive securely off the hub host. It contains the signing private key, token hashes, the current signed policies, Room history, and active claims. To restore on the same host, stop the service, move the existing data directory aside, and extract with `sudo tar -C /var/lib -xpf "$backup"`. Check that `/var/lib/openplexer` is private and owned by the service account before restarting. Restoring an older backup also rolls back policy versions, membership, and Room sequence numbers.

For an upgrade, build the intended source commit and set `hub` to the path of the new binary. Stop and back up the service, then replace the installed binary with `sudo install -m 0755 "$hub" /usr/local/bin/openplexer-hub`. Reuse the data directory so the signing keys survive the upgrade. To resume service after a backup, restore, or upgrade, run `sudo systemctl start openplexer-hub` on Linux or `sudo launchctl bootstrap system /Library/LaunchDaemons/com.openplexer.hub.plist` on macOS. Fetch the keys and bundle again to check the running hub.

## Operate within the hub's limits

Run one hub process on one host per data directory. All active members can access every project and Room in the single team. Each operation reads the whole state snapshot into memory. The hub keeps Room history indefinitely, so disk use, memory use, and write time grow as events accumulate. Keep secrets and code out of Room event bodies. The hub validates the event schema and leaves content checks to the team. The signing key is created at initialization and key rotation is pending. [Data directory and operational limits](hub.md#data-directory-and-operational-limits)

## Build from source

[Build the binaries](onboarding.md#build-the-binaries). The commands leave you in the source checkout. Copy the example policy and service files.

```sh
umask 077
hub_root="$HOME/openplexer-hub"
mkdir -p "$hub_root"
hub="$HOME/openplexer-source/bin/openplexer-hub"
cp spec/policy/v1/examples/bundle/minimal.json deploy/openplexer-hub.service deploy/com.openplexer.hub.plist "$hub_root/"
```

Continue with [Initialize the data directory and publish a policy](#initialize-the-data-directory-and-publish-a-policy).

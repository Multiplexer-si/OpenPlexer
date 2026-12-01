package doclinks

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/multiplexer-si/openplexer/internal/hub"
	"github.com/multiplexer-si/openplexer/internal/testbin"
)

func TestOnboardingEntryPoints(t *testing.T) {
	for _, page := range []struct{ path, guide string }{
		{"README.md", "docs/onboarding.md"},
		{"docs/hub.md", "onboarding.md"},
		{"docs/install.md", "onboarding.md"},
		{"docs/self-host.md", "onboarding.md"},
		{"docs/cloudflare.md", "onboarding.md"},
		{"docs/working.md", "onboarding.md"},
	} {
		t.Run(page.path, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(moduleRoot, page.path))
			if err != nil {
				t.Fatal(err)
			}
			guide, err := os.ReadFile(filepath.Join(moduleRoot, filepath.Dir(page.path), page.guide))
			if err != nil {
				t.Fatal(err)
			}
			anchors := headingAnchors(string(guide))
			found := false
			for _, match := range link.FindAllStringSubmatch(string(data), -1) {
				file, anchor, _ := strings.Cut(match[1], "#")
				if file != page.guide {
					continue
				}
				found = true
				if anchor != "" && !anchors[anchor] {
					t.Errorf("onboarding guide has no anchor %q", anchor)
				}
			}
			if !found {
				t.Error("missing a link to the team onboarding guide")
			}
		})
	}
}

func TestOnboardingJoinAndServiceGuidance(t *testing.T) {
	for _, check := range []struct {
		name, heading, phrase, requirement string
	}{
		{"git-suffix", "Developer: finish joining",
			"When the project records a remote URL, match the repository path, including any `.git` suffix.",
			"remote paths must match including the Git suffix"},
		{"ssh-remote", "Developer: finish joining",
			"For SSH, match the resolved repository path and use the same SSH account in both addresses.",
			"SSH remotes must match the resolved path and use the same account"},
		{"home-alias", "Developer: finish joining",
			"If you specified `--home`, you can use a different spelling that identifies the same destination on that filesystem.",
			"a pending join with an explicit home can resume through an equivalent path"},
		{"legacy-service", "Developer: run the login service",
			"An older service can start a daemon that appears to be running in the foreground. " +
				"Reinstall proceeds in that case only if the service manager confirms it owns the daemon process.",
			"a legacy reinstall needs service manager ownership"},
	} {
		t.Run(check.name, func(t *testing.T) {
			if !strings.Contains(docSection(t, "onboarding.md", check.heading), check.phrase) {
				t.Error(check.requirement)
			}
		})
	}
}

func TestOnboardingCloudflareRedeployGuidance(t *testing.T) {
	section := docSection(t, "cloudflare.md", "10. Redeploy")
	const check = "Check that the wrapping binding your signing keys use is listed. " +
		"After the rotation in step 8, check for `WRAP_KEY_V2`."
	if !strings.Contains(section, check) {
		t.Error("the redeploy check must name the wrapping binding in use and specify WRAP_KEY_V2 after rotation")
	}
}

func TestOnboardingSourcePin(t *testing.T) {
	const want = "c0ea123889947069e0288496728409d3ef0459a7"
	script := shExample(t, "onboarding.md", "Build the binaries")
	_, checkout, found := strings.Cut(script, "\n  git checkout --detach ")
	pin, _, end := strings.Cut(checkout, " &&\n")
	if !found || !end {
		t.Fatal("missing detached source checkout in the build example")
	}
	if pin != want {
		t.Errorf("source pin = %q, want %s", pin, want)
	}
	cloudflare := docSection(t, "cloudflare.md", "1. Get an account and build the binaries")
	if !strings.Contains(cloudflare, "(onboarding.md#build-the-binaries) to check out `"+want[:7]+"`") {
		t.Error("the Cloudflare build instructions must point to the same source pin")
	}
	t.Run("ancestor", func(t *testing.T) {
		if _, err := os.Stat(filepath.Join(moduleRoot, ".git")); os.IsNotExist(err) {
			t.Skip("source tree has no Git metadata")
		}
		t.Setenv("HOME", t.TempDir())
		shallow := exec.CommandContext(t.Context(), "git", "-C", moduleRoot, "rev-parse", "--is-shallow-repository")
		out, err := shallow.Output()
		if err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(string(out)) == "true" {
			t.Skip("shallow checkout may omit the pinned ancestor")
		}
		ancestor := exec.CommandContext(t.Context(), "git", "-C", moduleRoot, "merge-base", "--is-ancestor", pin, "HEAD")
		if err := ancestor.Run(); err != nil {
			t.Errorf("source pin %q must be an ancestor of HEAD: %v", pin, err)
		}
	})
}

func TestOnboardingCloudflareGuide(t *testing.T) {
	for _, check := range []struct {
		name, heading string
		phrases       []string
	}{
		{"lead-setup", "6. Connect each developer and their agent", []string{
			"(onboarding.md#set-the-lead-variables) to create `lab` and set `project`, `member`, and `repo`",
			"set `origin=\"$hub\"` and keep the `lead_token` from step 4",
			"Define the [Worker `hub_admin` helper](onboarding.md#define-the-worker-lead-helper)",
			"Continue at [Lead: issue a private invite](onboarding.md#lead-issue-a-private-invite)",
		}},
		{"skip-first-bundle", "6. Connect each developer and their agent", []string{
			"Skip the local hub setup and [Sign the first bundle](onboarding.md#sign-the-first-bundle)",
			"Step 5 already published version 1",
		}},
		{"audit-denial", "7. Export and verify the audit log", []string{
			"Run `openplexer daemon` from the joined checkout or keep the [login service](onboarding.md#developer-run-the-login-service) running",
			"Before the export contains a denial for the example member, `jq` prints `false` and exits 1.",
			"Export again after the denial reaches the hub. The `jq` check then prints `true`.",
		}},
		{"hostname", "2. Choose the Worker name and hostname", []string{
			"keep `HUB_HOSTNAME = \"hub.example.com\"` for the first deploy",
		}},
		{"set-hostname", "3. Set secrets and deploy", []string{
			"If `HUB_HOSTNAME` is still `hub.example.com`, replace it with the hostname from the URL printed by the first `npm run deploy`. Run `npm run deploy` again.",
		}},
		{"routing-settings", "2. Choose the Worker name and hostname", []string{
			"Add `workers_dev` and `preview_urls` above `[vars]`",
		}},
		{"worker-name", "3. Set secrets and deploy", []string{
			"Before you set secrets or deploy, print the Worker name from `wrangler.toml`. Check that it matches the name you chose in step 2.",
			"If the Worker does not exist, the first `secret put` creates it with the configured name. " +
				"With input redirected from the file, Wrangler proceeds without asking you to confirm.",
		}},
		{"bootstrap-confirmation", "4. Create the lead accounts and project", []string{
			"Wrangler asks for confirmation before deleting the bootstrap secret",
		}},
		{"save-policy", "6. Connect each developer and their agent", []string{
			`cp "$lab/policy-v2.json" "$credentials/policy.json"`,
		}},
		{"ci-versions", "1. Get an account and build the binaries", []string{
			"Install Node 24 and npm 11, the versions used in CI",
		}},
	} {
		t.Run(check.name, func(t *testing.T) {
			section := docSection(t, "cloudflare.md", check.heading)
			for _, phrase := range check.phrases {
				if !strings.Contains(section, phrase) {
					t.Errorf("Cloudflare guide section %q omits %q", check.heading, phrase)
				}
			}
		})
	}
}

func TestOnboardingCloudflareWorkerName(t *testing.T) {
	script := shExample(t, "cloudflare.md", "3. Set secrets and deploy")
	if !strings.HasPrefix(script, "awk ") {
		t.Fatal("the first example must show how to print the configured Worker name before running Wrangler")
	}
	t.Setenv("HOME", t.TempDir())
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", script)
	// Use a stand-in config so the test cannot contact Wrangler or use a real deployment name.
	cmd.Dir = t.TempDir()
	const config = "name = \"test-worker\"\n[vars]\n[[durable_objects.bindings]]\nname = \"TEAM_HUB\"\n"
	if err := os.WriteFile(filepath.Join(cmd.Dir, "wrangler.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.Output(); err != nil || string(out) != "name = \"test-worker\"\n" {
		t.Errorf("Worker name check should print only the configured name: %v", err)
	}
}

func TestOnboardingCloudflareAuditDenialFilter(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("the Cloudflare example requires jq")
	}
	script := shExample(t, "cloudflare.md", "7. Export and verify the audit log")
	filter := script[strings.LastIndex(script, "\n")+1:]
	if !strings.HasPrefix(filter, "jq ") {
		t.Fatal("the audit example must end with the jq denial check")
	}
	t.Setenv("HOME", t.TempDir())
	for _, check := range []struct {
		name, export, stdout string
		exit                 int
	}{
		{"empty", `{"entries":[]}`, "false\n", 1},
		{"unrelated-entries", `{"entries":[
			{"action":"event.policy-denied","actor_member_id":"mem-ben"},
			{"action":"invite.redeemed","actor_member_id":"mem-ana"}
		]}`, "false\n", 1},
		{"matching-denial", `{"entries":[{"action":"event.policy-denied","actor_member_id":"mem-ana"}]}`, "true\n", 0},
	} {
		t.Run(check.name, func(t *testing.T) {
			audit := t.TempDir()
			if err := os.WriteFile(filepath.Join(audit, "export.json"), []byte(check.export), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("audit", audit)
			cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", filter)
			out, err := cmd.Output()
			if exit := cmd.ProcessState.ExitCode(); string(out) != check.stdout || exit != check.exit {
				t.Errorf("documented jq check printed %q with exit %d, want %q with exit %d (%v)", out, exit, check.stdout, check.exit, err)
			}
		})
	}
}

func TestOnboardingEdgeCaseGuidance(t *testing.T) {
	const backoff = "After a failed automatic sync, `openplexer policy check-session` skips retries " +
		"during a five-second back-off for that home."
	const retry = "Run `openplexer policy sync` to retry at once"
	for _, check := range []struct {
		name, page, heading string
		phrases             []string
	}{
		{"discarded-approval", "onboarding.md", "Recover a join or stale policy", []string{
			"In the same checkout, run `openplexer join --discard-pending`. " +
				"Expect `discarded the pending join` or `no pending join`. " +
				"This clears the local reservation and staged state. " +
				"If the invite was waiting for approval, the hub still lists it as `pending_approval` after discard. " +
				"The same link returns HTTP 409 even from the same checkout. " +
				"The lead must revoke the invite and issue a new link.",
		}},
		{"conflict-reservation", "onboarding.md", "Recover a join or stale policy", []string{
			"A join that returns HTTP 409 leaves a local reservation. " +
				"The first discard after the conflict prints `discarded the pending join`. " +
				"Discard that reservation before using the new link.",
		}},
		{"discard-recovery", "onboarding.md", "Recover a join or stale policy", []string{
			"If the home is already in place and awaits registration, resume with the same link. " +
				"A redeemed invite can recover the same pending claim for 24 hours while its original credential is active.",
		}},
		{"onboarding-back-off", "onboarding.md", "Recover a join or stale policy", []string{
			backoff,
			"Restore access to the hub or check with the lead about credentials or keys. " +
				retry + ". Expect `policy: verified` and a new hub confirmation.",
		}},
		{"walkthrough-back-off", "working.md", "Check freshness with the daemon stopped", []string{
			backoff,
			retry + " when the hub is reachable.",
		}},
		{"worker-lead-row", "onboarding.md", "Developer: sync and check access", []string{
			"After sync, expect a row like `mem-ana  role member  policy v2  last check-in just now`. " +
				"In the Worker trial, the list also shows `mem-lee  role lead  no recent observation`. " +
				"With a running daemon the developer's row may also show `last Room connection just now`.",
		}},
	} {
		t.Run(check.name, func(t *testing.T) {
			section := docSection(t, check.page, check.heading)
			for _, phrase := range check.phrases {
				if !strings.Contains(section, phrase) {
					t.Errorf("%s section %q omits %q", check.page, check.heading, phrase)
				}
			}
		})
	}
}

func docSection(t *testing.T, page, heading string) string {
	t.Helper()
	doc, err := os.ReadFile(filepath.Join(moduleRoot, "docs", page))
	if err != nil {
		t.Fatal(err)
	}
	_, section, found := strings.Cut(string(doc), "\n## "+heading+"\n")
	if !found {
		t.Fatalf("missing section %q in %s", heading, page)
	}
	section, _, _ = strings.Cut(section, "\n## ")
	return section
}

func shExample(t *testing.T, page, heading string) string {
	t.Helper()
	section := docSection(t, page, heading)
	_, block, found := strings.Cut(section, "\n```sh\n")
	if script, _, closed := strings.Cut(block, "\n```"); found && closed {
		return script
	}
	t.Fatalf("missing shell example in %s, section %q", page, heading)
	return ""
}

func onboardingHubBinary(t *testing.T) string {
	t.Helper()
	dir, err := testbin.Dir("openplexer-hub")
	if err != nil {
		t.Fatal(err)
	}
	if dir != "" {
		return filepath.Join(dir, "openplexer-hub")
	}
	bin := filepath.Join(t.TempDir(), "openplexer-hub")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", bin, "./apps/openplexer-hub")
	build.Dir = moduleRoot
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build openplexer-hub: %v\n%s", err, out)
	}
	return bin
}

func TestOnboardingPolicyCommands(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("shell examples require Linux or macOS")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("test_hub", onboardingHubBinary(t))
	const project, repo = "prj-demo", "example-team/hello"
	seed := func(t *testing.T) *hub.Store {
		t.Helper()
		dir := t.TempDir()
		t.Setenv("test_data", dir)
		s := hub.Open(dir)
		if err := s.Init(); err != nil {
			t.Fatal(err)
		}
		if err := s.AddProject(project, repo); err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"mem-ana", "mem-ben"} {
			if _, err := s.AddMember(id, hub.Member); err != nil {
				t.Fatal(err)
			}
		}
		return s
	}

	t.Run("linux-lead", func(t *testing.T) {
		s := seed(t)
		t.Setenv("lab", t.TempDir())
		t.Setenv("project", project)
		serviceHub := filepath.Join(t.TempDir(), "service-hub")
		const serviceCLI = `#!/bin/sh
test -p /dev/stdin || { echo 'service account needs its own pipe' >&2; exit 1; }
exec "$test_hub" "$@"
`
		if err := os.WriteFile(serviceHub, []byte(serviceCLI), 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("test_service_hub", serviceHub)
		helper := shExample(t, "self-host.md", "Enroll teammates")
		helper = strings.NewReplacer("/usr/local/bin/openplexer-hub", `"$test_service_hub"`,
			"/var/lib/openplexer", `"$test_data"`).Replace(helper)
		// Model the account boundary without invoking sudo. A path in the
		// lead's private directory is unreadable to the service account.
		const sudo = `sudo() {
  test "$1" = -u && test "$2" = openplexer || return 1
  shift 2
  for arg do
    case "$arg" in "$lab"/*) echo 'service account cannot open the private draft' >&2; return 1 ;; esac
  done
  "$@"
}`
		script := "umask 077\n" + sudo + "\n" + helper + "\n" + shExample(t, "onboarding.md", "Lead: publish the grant")
		cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", script)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("Linux publication: %v\n%s", err, out)
		}
		if version, err := s.PolicyVersion(project); err != nil || version != 2 {
			t.Fatalf("published version = %d, error %v, want 2", version, err)
		}
	})

	t.Run("cloudflare-revoke", func(t *testing.T) {
		if _, err := exec.LookPath("jq"); err != nil {
			t.Skip("the Cloudflare example requires jq")
		}
		// Run the same CLI commands against the Go data directory without HTTP.
		shimDir := t.TempDir()
		const localCLI = `#!/bin/sh
command=$1
test "$2" = --hub && test "$4" = --token-file || exit 1
shift 5
exec "$test_hub" "$command" --data-dir "$test_data" "$@"
`
		if err := os.WriteFile(filepath.Join(shimDir, "openplexer-hub"), []byte(localCLI), 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", shimDir+string(os.PathListSeparator)+os.Getenv("PATH"))
		t.Setenv("hub", "https://hub.example.test")
		t.Setenv("lead_token", filepath.Join(shimDir, "unused.token"))
		script := shExample(t, "cloudflare.md", "9. Revoke a member")
		const base = `{"version":2,"project_id":"prj-demo","repos":["example-team/hello"],
			"areas":[{"name":"app","patterns":["src/**"]}],
			"roles":{"dev":{"read":[],"write":["app"],"exec":[]}},
			"members":{"mem-ana":"dev","mem-ben":"dev"}`
		const grants = `,"temporary_grants":[
			{"member_id":"mem-ana","area":"app","actions":["write"],"scope":"mission","mission_id":"work"},
			{"member_id":"mem-ben","area":"app","actions":["write"],"scope":"mission","mission_id":"work"}]`
		for _, name := range []string{"with-grants", "without-grants", "rejected-publication"} {
			t.Run(name, func(t *testing.T) {
				s := seed(t)
				draft := base + "}"
				var keep []string
				if name == "with-grants" {
					draft = base + grants + "}"
					keep = []string{"mem-ben"}
				}
				if _, err := s.PublishPolicy(project, []byte(draft)); err != nil {
					t.Fatal(err)
				}
				if name == "rejected-publication" {
					newer := strings.Replace(draft, `"version":2`, `"version":4`, 1)
					if _, err := s.PublishPolicy(project, []byte(newer)); err != nil {
						t.Fatal(err)
					}
				}
				dir := t.TempDir()
				path := filepath.Join(dir, "policy.json")
				if err := os.WriteFile(path, []byte(draft), 0600); err != nil {
					t.Fatal(err)
				}
				t.Setenv("credentials", dir)
				cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", script)
				out, runErr := cmd.CombinedOutput()
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				page, err := s.ListMembers(project, "")
				if err != nil {
					t.Fatal(err)
				}
				if len(page.Members) != 1 || page.Members[0].MemberID != "mem-ben" {
					t.Fatal("hub roster must keep only mem-ben after revocation")
				}
				if name == "rejected-publication" {
					if runErr == nil || string(data) != draft {
						t.Fatal("rejected publication must fail and preserve the saved draft")
					}
					return
				}
				if runErr != nil || len(out) != 0 {
					t.Fatalf("revocation and publication: %v\n%s", runErr, out)
				}
				var saved struct {
					Version int64             `json:"version"`
					Members map[string]string `json:"members"`
					Grants  []struct {
						Member string `json:"member_id"`
					} `json:"temporary_grants"`
				}
				if err := json.Unmarshal(data, &saved); err != nil {
					t.Fatal(err)
				}
				var members []string
				for _, grant := range saved.Grants {
					members = append(members, grant.Member)
				}
				if saved.Version != 3 || len(saved.Members) != 1 || saved.Members["mem-ben"] != "dev" || !slices.Equal(members, keep) {
					t.Error("saved draft must keep only the other member's role and grants at version 3")
				}
				if version, err := s.PolicyVersion(project); err != nil || version != saved.Version {
					t.Fatalf("hub version = %d, error %v, saved draft version %d", version, err, saved.Version)
				}
			})
		}
	})
}

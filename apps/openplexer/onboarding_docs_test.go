package main

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestOnboardingPolicySyncExample(t *testing.T) {
	guide, err := os.ReadFile("../../docs/onboarding.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, found := strings.Cut(string(guide), "\n## Developer: sync and check access\n")
	_, block, hasBlock := strings.Cut(section, "\n```text\n")
	example, _, closed := strings.Cut(block, "```")
	if !found || !hasBlock || !closed {
		t.Fatal("missing policy sync output example")
	}
	t.Setenv("HOME", t.TempDir())
	home := filepath.Join(t.TempDir(), "home")
	t.Setenv("OPENPLEXER_HOME", home)
	fixture := newAgeHub(t, home, "https://hub.example.test")
	fixture.publish(2, true)
	testAgeTransport(t, func(req *http.Request) (*http.Response, error) {
		return ageResponse(fixture.store.Handler(), req)
	})
	c := cli{t: t, now: loadedAt}
	code, out, stderr := c.run("policy", "sync")
	if code != exitOK || stderr != "" {
		t.Fatalf("policy sync exited %d or wrote to stderr", code)
	}
	want := strings.NewReplacer("prj-demo", "prj-shop", "role dev", "role backend",
		"<time>", loadedAt.Format(time.RFC3339Nano), "<path>", home).Replace(example)
	if out != want {
		actual := strings.Split(out, "\n")
		for i, line := range strings.Split(want, "\n") {
			if i >= len(actual) || actual[i] != line {
				t.Fatalf("policy sync output differs from the example at %q", line)
			}
		}
		t.Fatal("policy sync printed extra lines")
	}
}

func TestJoinPrivacyGuideRequests(t *testing.T) {
	guide, err := os.ReadFile("../../docs/architecture-and-privacy.md")
	if err != nil {
		t.Fatal(err)
	}
	c, _, _, _ := joinCLI(t)
	transport := http.DefaultTransport
	type request struct {
		method, path string
		authorized   bool
	}
	var requests []request
	testAgeTransport(t, func(req *http.Request) (*http.Response, error) {
		requests = append(requests, request{req.Method, req.URL.Path, req.Header.Get("Authorization") != ""})
		return transport.RoundTrip(req)
	})
	if code, _, _ := c.run("join", "--link-stdin"); code != exitOK {
		t.Fatalf("join exited %d", code)
	}
	keys := request{http.MethodGet, "/.well-known/jwks.json", false}
	if !slices.Equal(requests, []request{
		keys, {http.MethodPost, "/api/v1/invites/redeem", false}, keys,
		{http.MethodGet, "/api/v1/projects/demo/policy.bundle", true}, keys,
	}) {
		t.Fatal("join must check public keys before redemption, check them again before the authenticated policy fetch, and verify the returned policy with public keys")
	}
	var policyRow, keysRow string
	for line := range strings.SplitSeq(string(guide), "\n") {
		switch {
		case strings.Contains(line, "`GET /api/v1/projects/{project}/policy.bundle`"):
			policyRow = line
		case strings.Contains(line, "`GET /.well-known/jwks.json`"):
			keysRow = line
		}
	}
	const policyWhen = "| During the initial sync in `join`, on `policy sync`, during a hook refresh, " +
		"on daemon startup, and every 15 seconds while the daemon runs |"
	const policyRequest = "The project ID in the route and the member bearer token in the authorization header. No request body."
	if !strings.Contains(policyRow, policyWhen) || !strings.Contains(policyRow, policyRequest) {
		t.Error("privacy guide omits the authenticated policy request during join")
	}
	const keysWhen = "| Before redemption and during `join` to check the fingerprint before the policy fetch. " +
		"Also during each sync that gets a policy response with a signed token. |"
	const keysRequest = "A request for the public policy JSON Web Key Set (JWKS). No bearer token or request body."
	if !strings.Contains(keysRow, keysWhen) || !strings.Contains(keysRow, keysRequest) {
		t.Error("privacy guide omits the public key check before the join policy fetch")
	}
}

package doclinks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
			for _, match := range link.FindAllStringSubmatch(string(data), -1) {
				file, anchor, _ := strings.Cut(match[1], "#")
				if file != page.guide {
					continue
				}
				guide, err := os.ReadFile(filepath.Join(moduleRoot, filepath.Dir(page.path), file))
				if err != nil {
					t.Fatal(err)
				}
				if anchor != "" && !headingAnchors(string(guide))[anchor] {
					t.Errorf("onboarding guide has no anchor %q", anchor)
				}
				return
			}
			t.Error("missing a link to the team onboarding guide")
		})
	}
}

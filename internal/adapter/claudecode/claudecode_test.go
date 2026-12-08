package claudecode

import (
	"strings"
	"testing"

	"github.com/multiplexer-si/openplexer/internal/adapter/hook"
	"github.com/multiplexer-si/openplexer/internal/policy"
)

func TestClaimEditRequiresStructuredHunks(t *testing.T) {
	call, err := hook.ParseCall([]byte(`{"tool_name":"Edit","cwd":"/checkout","tool_input":{"file_path":"example.txt"}}`))
	if err != nil {
		t.Fatal("could not parse the Edit input")
	}
	const hunk = `{"oldStart":1,"oldLines":1,"newStart":1,"newLines":1,"lines":["-old","+new"]}`
	for _, test := range []struct {
		name, patch string
		want        bool
	}{
		{"valid", `[` + hunk + `]`, true},
		{"boolean", `[false]`, false},
		{"mixed", `[` + hunk + `,false]`, false},
		{"null hunk", `[null]`, false},
		{"missing members", `[{}]`, false},
		{"empty patch", `[]`, false},
		{"mistyped lines", `[ {"oldStart":1,"oldLines":1,"newStart":1,"newLines":1,"lines":[null]} ]`, false},
		{"unexpected members", `[` + strings.Replace(hunk, `"oldStart"`, `"other":0,"oldStart"`, 1) + `]`, false},
		{"wrong case", `[` + strings.Replace(hunk, `"oldStart"`, `"OldStart"`, 1) + `]`, false},
		{"duplicate member", `[` + strings.Replace(hunk, `"oldStart"`, `"oldStart":1,"oldStart"`, 1) + `]`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := []byte(`{"filePath":"example.txt","structuredPatch":` + test.patch + `}`)
			if got := postSuccess(call, response); got != test.want {
				t.Errorf("Edit confirmation = %t, want %t", got, test.want)
			}
		})
	}
}

func TestMatcherNamesTheGatedTools(t *testing.T) {
	if got, want := Agent.Matcher(), "Bash|Edit|NotebookEdit|Write"; got != want {
		t.Fatalf("Matcher() = %q, want %q", got, want)
	}
}

func TestNotebookEditIsAWrite(t *testing.T) {
	var asked []policy.Query
	evaluate := func(q policy.Query) policy.Result {
		asked = append(asked, q)
		return policy.Result{Decision: policy.Deny, Rule: "no"}
	}
	input := `{"hook_event_name":"PreToolUse","tool_name":"NotebookEdit","cwd":"/p","tool_input":{"notebook_path":"/p/data/a.ipynb","new_source":"x"}}`
	out := Agent.Handle([]byte(input), hook.Env{Repo: "app", Member: "m"}, hook.FirstDeny(evaluate))
	if len(asked) != 1 || asked[0].Action != policy.Write || asked[0].Path != "data/a.ipynb" {
		t.Fatalf("queries = %+v, want one write of data/a.ipynb", asked)
	}
	if out.Stdout == "" || out.ExitCode != 0 {
		t.Fatalf("output = %+v, want a deny verdict", out)
	}
}

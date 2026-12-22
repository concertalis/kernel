package kernel

import (
	"strings"
	"testing"
)

func TestProblemKindString(t *testing.T) {
	t.Parallel()

	type kindCase struct { //nolint:govet // fieldalignment: table fields read in logical order
		kind ProblemKind
		want string
	}
	for _, tc := range []kindCase{
		{InvalidBundle, "invalid bundle"},
		{DuplicateBundle, "duplicate bundle"},
		{UnknownRequirement, "unknown requirement"},
		{Cycle, "cycle"},
		{InactiveRequirement, "inactive requirement"},
		{UnknownRole, "unknown role"},
		{InvalidService, "invalid service"},
		{InvalidSetting, "invalid setting"},
		{ProblemKind(0), "unknown problem"},
	} {
		if got := tc.kind.String(); got != tc.want {
			t.Errorf("ProblemKind(%d).String(): got %q, want %q", tc.kind, got, tc.want)
		}
	}
}

func TestProblemsError(t *testing.T) {
	t.Parallel()

	if got := (Problems{}).Error(); got != "" {
		t.Errorf("Error on an empty slice: got %q, want an empty string", got)
	}
	problem := Problem{Kind: InvalidBundle, Bundle: "app.a", Detail: "bad id"}
	if got, want := problem.Error(), "invalid bundle: app.a: bad id"; got != want {
		t.Errorf("Problem.Error(): got %q, want %q", got, want)
	}
	problems := Problems{problem, {Kind: Cycle, Bundle: "app.b", Detail: "cycle among app.a, app.b"}}
	text := problems.Error()
	if !strings.Contains(text, "2 kernel problems:") {
		t.Errorf("Problems.Error(): got %q, want a count header", text)
	}
	if !strings.Contains(text, "  invalid bundle: app.a: bad id\n  cycle: app.b: cycle among app.a, app.b") {
		t.Errorf("Problems.Error(): got %q, want one indented line per problem", text)
	}
}

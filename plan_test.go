package kernel

import (
	"strings"
	"testing"
)

func TestPlanOrder(t *testing.T) {
	t.Parallel()

	bundles := []Bundle{
		{ID: "app.http", Requires: []string{"app.kernel"}},
		{ID: "app.kernel", Requires: []string{"app.config"}},
		{ID: "app.config"},
		{ID: "app.console"},
	}
	order, problems := Plan(bundles)
	if problems != nil {
		t.Fatalf("Plan: %v", problems)
	}
	position := make(map[string]int, len(order))
	for i, id := range order {
		position[id] = i
	}
	for _, bundle := range bundles {
		for _, required := range bundle.Requires {
			if position[required] >= position[bundle.ID] {
				t.Errorf("%s starts before its requirement %s in %v", bundle.ID, required, order)
			}
		}
	}
	if len(order) != len(bundles) {
		t.Errorf("Plan: got %d bundles, want %d", len(order), len(bundles))
	}
}

func TestPlanDeterministic(t *testing.T) {
	t.Parallel()

	bundles := []Bundle{{ID: "a.b"}, {ID: "a.a"}, {ID: "a.c"}}
	first, _ := Plan(bundles)
	second, _ := Plan([]Bundle{{ID: "a.c"}, {ID: "a.b"}, {ID: "a.a"}})
	if strings.Join(first, ",") != strings.Join(second, ",") {
		t.Errorf("Plan order depends on input order: %v vs %v", first, second)
	}
	if first[0] != "a.a" {
		t.Errorf("Plan: got %v, want lexical order among ready bundles", first)
	}
}

func TestPlanProblems(t *testing.T) {
	t.Parallel()

	type planCase struct {
		bundle string
		name   string
		want   ProblemKind
	}

	cases := []planCase{
		{"app.http", "duplicate bundle", DuplicateBundle},
		{"app.http", "unknown requirement", UnknownRequirement},
		{"app.a", "cycle", Cycle},
	}
	for _, tc := range cases {
		var bundles []Bundle
		switch tc.name {
		case "duplicate bundle":
			bundles = []Bundle{{ID: "app.http"}, {ID: "app.http"}}
		case "unknown requirement":
			bundles = []Bundle{{ID: "app.http", Requires: []string{"app.nope"}}}
		case "cycle":
			bundles = []Bundle{
				{ID: "app.a", Requires: []string{"app.b"}},
				{ID: "app.b", Requires: []string{"app.a"}},
			}
		}
		order, problems := Plan(bundles)
		if order != nil {
			t.Errorf("%s: got an order %v, want none", tc.name, order)
		}
		if problems == nil {
			t.Fatalf("%s: got nil problems", tc.name)
		}
		found := false
		for _, problem := range problems {
			if problem.Kind == tc.want && problem.Bundle == tc.bundle {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: %v does not contain %s for %s", tc.name, problems, tc.want, tc.bundle)
		}
	}
}

func TestPlanInvalidBundle(t *testing.T) {
	t.Parallel()

	order, problems := Plan([]Bundle{{ID: ""}})
	if order != nil {
		t.Errorf("Plan: got %v, want no order", order)
	}
	if len(problems) == 0 || problems[0].Kind != InvalidBundle {
		t.Errorf("Plan: got %v, want an invalid bundle problem", problems)
	}
	if !strings.Contains(problems.Error(), "kernel problems:") {
		t.Errorf("Error: got %q", problems.Error())
	}
}

func TestPlanEmpty(t *testing.T) {
	t.Parallel()

	order, problems := Plan(nil)
	if problems != nil {
		t.Fatalf("Plan(nil): %v", problems)
	}
	if len(order) != 0 {
		t.Errorf("Plan(nil): got %v, want an empty order", order)
	}
}

func TestPlanCycleNamesEveryMember(t *testing.T) {
	t.Parallel()

	order, problems := Plan([]Bundle{
		{ID: "app.a", Requires: []string{"app.b"}},
		{ID: "app.b", Requires: []string{"app.c"}},
		{ID: "app.c", Requires: []string{"app.a"}},
		{ID: "app.solo"},
	})
	if order != nil {
		t.Fatalf("Plan: got order %v, want none", order)
	}
	if len(problems) != 1 || problems[0].Kind != Cycle {
		t.Fatalf("Plan: got %v, want one cycle problem", problems)
	}
	for _, member := range []string{"app.a", "app.b", "app.c"} {
		if !strings.Contains(problems[0].Detail, member) {
			t.Errorf("cycle detail %q does not name %s", problems[0].Detail, member)
		}
	}
	if strings.Contains(problems[0].Detail, "app.solo") {
		t.Errorf("cycle detail %q names a bundle that is not in the cycle", problems[0].Detail)
	}
}

func TestPlanProblemsSortedDeterministically(t *testing.T) {
	t.Parallel()

	bundles := []Bundle{
		{ID: "app.c", Requires: []string{"app.z"}},
		{ID: "app.a", Requires: []string{"app.y", "app.x"}},
	}
	_, first := Plan(bundles)
	_, second := Plan([]Bundle{bundles[1], bundles[0]})
	if first.Error() != second.Error() {
		t.Errorf("Plan problems depend on input order:\n%s\nvs\n%s", first, second)
	}
	for i := 1; i < len(first); i++ {
		prev, cur := first[i-1], first[i]
		if prev.Kind > cur.Kind || (prev.Kind == cur.Kind && prev.Bundle > cur.Bundle) ||
			(prev.Kind == cur.Kind && prev.Bundle == cur.Bundle && prev.Detail > cur.Detail) {
			t.Errorf("problems are not sorted at %d: %v then %v", i, prev, cur)
		}
	}
}

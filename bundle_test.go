package kernel

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/concertalis/config"
	"github.com/concertalis/container"
)

func TestBundleValidate(t *testing.T) {
	t.Parallel()

	good := Bundle{ID: "app.http", Requires: []string{"app.kernel"}}
	if err := good.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}

	for _, tc := range []struct {
		name   string
		bundle Bundle
	}{
		{"empty id", Bundle{}},
		{"uppercase", Bundle{ID: "App.Http"}},
		{"self requirement", Bundle{ID: "app.http", Requires: []string{"app.http"}}},
		{"duplicate requirement", Bundle{ID: "app.http", Requires: []string{"a.b", "a.b"}}},
		{"bad requirement", Bundle{ID: "app.http", Requires: []string{"A.B"}}},
	} {
		if err := tc.bundle.Validate(); err == nil {
			t.Errorf("%s: got nil, want an error", tc.name)
		}
	}
}

func TestNewOrder(t *testing.T) {
	t.Parallel()

	bundles := []Bundle{
		{ID: "app.http", Requires: []string{"app.kernel"}},
		{ID: "app.kernel", Requires: []string{"app.config"}},
		{ID: "app.config"},
		{ID: "app.console"},
	}
	k, err := New(bundles, Options{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	want := []string{"app.config", "app.console", "app.kernel", "app.http"}
	if got := k.Order(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("Order: got %v, want %v", got, want)
	}
	if got := k.Phase(); got != ValidateGraph {
		t.Errorf("Phase after New: got %s, want %s", got, ValidateGraph)
	}

	shuffled := []Bundle{bundles[3], bundles[1], bundles[0], bundles[2]}
	other, err := New(shuffled, Options{})
	if err != nil {
		t.Fatalf("New shuffled: %v", err)
	}
	if got := other.Order(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("Order depends on input order: got %v, want %v", got, want)
	}

	order := k.Order()
	order[0] = "changed"
	if got := k.Order(); got[0] != "app.config" {
		t.Errorf("Order returns a live slice: got %v", got)
	}
}

func TestNewEmpty(t *testing.T) {
	t.Parallel()

	k, err := New(nil, Options{})
	if err != nil {
		t.Fatalf("New(nil): %v", err)
	}
	if got := k.Order(); len(got) != 0 {
		t.Errorf("Order: got %v, want empty", got)
	}
	if got := k.Phase(); got != ValidateGraph {
		t.Errorf("Phase: got %s, want %s", got, ValidateGraph)
	}
}

func TestNewCopiesSlices(t *testing.T) {
	t.Parallel()

	serviceKey := container.Key{Type: "ServiceA"}
	dependencyKey := container.Key{Type: "ServiceB"}
	bundles := []Bundle{
		{
			ID:       "app.b",
			Services: []container.Descriptor{{Provider: "newB", Provides: dependencyKey, Lifetime: container.Singleton}},
		},
		{
			ID:            "app.a",
			Requires:      []string{"app.b"},
			Roles:         []Role{Role("http")},
			Services:      []container.Descriptor{{Provider: "newA", Provides: serviceKey, Requires: []container.Key{dependencyKey}, Lifetime: container.Singleton}},
			Settings:      config.Schema{Definitions: []config.Definition{{Key: "app.a.port"}}},
			Contributions: []Contribution{{Kind: "route", ID: "GET /"}},
			Opaque:        true,
		},
	}
	opts := Options{Roles: []Role{Role("http")}}
	k, err := New(bundles, opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	bundles[0].ID = "changed.b"
	bundles[0].Services[0].Provider = "changedB"
	bundles[0].Services[0].Provides.Type = "ChangedB"
	bundles[1].Requires[0] = "changed"
	bundles[1].Roles[0] = "changed"
	bundles[1].Services[0].Provider = "changedA"
	bundles[1].Services[0].Provides.Type = "ChangedA"
	bundles[1].Services[0].Requires[0].Type = "ChangedB"
	bundles[1].Settings.Definitions[0].Key = "changed.key"
	bundles[1].Contributions[0].ID = "changed contribution"
	bundles[1].Contributions[0].Kind = "changed"
	opts.Roles[0] = "changed"
	bundles = append(bundles, Bundle{ID: "app.extra"})
	_ = bundles

	if got := strings.Join(k.Order(), ","); got != "app.b,app.a" {
		t.Errorf("Order changed after caller mutation: got %s", got)
	}
	a, ok := k.bundles["app.a"]
	if !ok {
		t.Fatal("kernel lost app.a")
	}
	if a.Requires[0] != "app.b" || a.Roles[0] != Role("http") {
		t.Errorf("bundle slices changed after caller mutation: %+v", a)
	}
	if a.Services[0].Provider != "newA" || a.Services[0].Provides.Type != "ServiceA" || a.Services[0].Requires[0].Type != "ServiceB" {
		t.Errorf("service descriptors changed after caller mutation: %+v", a.Services)
	}
	if a.Settings.Definitions[0].Key != "app.a.port" {
		t.Errorf("settings definitions changed after caller mutation: %+v", a.Settings)
	}
	if a.Contributions[0] != (Contribution{Kind: "route", ID: "GET /"}) {
		t.Errorf("contributions changed after caller mutation: %+v", a.Contributions)
	}
	if b, ok := k.bundles["app.b"]; !ok || b.ID != "app.b" {
		t.Errorf("bundle ID changed after caller mutation: %+v", b)
	}
	if len(k.opts.Roles) != 1 || k.opts.Roles[0] != Role("http") {
		t.Errorf("Options.Roles changed after caller mutation: %+v", k.opts.Roles)
	}
}

func TestNewRunsNoHooks(t *testing.T) {
	t.Parallel()

	calls := 0
	hook := func(context.Context) error {
		calls++
		return errors.New("hook must not run in New")
	}
	_, err := New([]Bundle{{
		ID: "app.a",
		Hooks: Hooks{
			Instantiate: hook,
			Start:       hook,
			Ready:       hook,
			Serve:       hook,
			Drain:       hook,
			Stop:        hook,
			Close:       hook,
		},
	}}, Options{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if calls != 0 {
		t.Errorf("New ran %d hooks, want 0", calls)
	}
}

func TestNewContainerValidation(t *testing.T) {
	t.Parallel()

	keyA := container.Key{Type: "A"}
	keyB := container.Key{Type: "B"}
	bundleWith := func(services ...container.Descriptor) []Bundle {
		return []Bundle{{ID: "app.a", Services: services}}
	}
	type serviceCase struct { //nolint:govet // fieldalignment: table fields read in logical order
		name        string
		bundles     []Bundle
		wantSubject string
		wantDetail  string
	}
	for _, tc := range []serviceCase{
		{
			name: "invalid descriptor",
			bundles: bundleWith(container.Descriptor{
				Provides: keyA, Lifetime: container.Singleton,
			}),
			wantSubject: "A",
			wantDetail:  "invalid descriptor",
		},
		{
			name: "missing binding",
			bundles: bundleWith(container.Descriptor{
				Provider: "newA", Provides: keyA, Requires: []container.Key{keyB}, Lifetime: container.Singleton,
			}),
			wantSubject: "B",
			wantDetail:  "missing binding",
		},
		{
			name: "duplicate provider",
			bundles: bundleWith(
				container.Descriptor{Provider: "newA1", Provides: keyA, Lifetime: container.Singleton},
				container.Descriptor{Provider: "newA2", Provides: keyA, Lifetime: container.Singleton},
			),
			wantSubject: "A",
			wantDetail:  "duplicate provider",
		},
		{
			name: "cycle",
			bundles: bundleWith(
				container.Descriptor{Provider: "newA", Provides: keyA, Requires: []container.Key{keyB}, Lifetime: container.Singleton},
				container.Descriptor{Provider: "newB", Provides: keyB, Requires: []container.Key{keyA}, Lifetime: container.Singleton},
			),
			wantSubject: "A",
			wantDetail:  "cycle",
		},
		{
			name: "scope leak",
			bundles: bundleWith(
				container.Descriptor{Provider: "newA", Provides: keyA, Requires: []container.Key{keyB}, Lifetime: container.Singleton},
				container.Descriptor{Provider: "newB", Provides: keyB, Lifetime: container.Scoped},
			),
			wantSubject: "B",
			wantDetail:  "scope leak",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			k, err := New(tc.bundles, Options{})
			if err == nil {
				t.Fatalf("New: got kernel %v, want an error", k)
			}
			var problems Problems
			if !errors.As(err, &problems) {
				t.Fatalf("New error type: got %T, want Problems", err)
			}
			for _, problem := range problems {
				if problem.Kind != InvalidService {
					continue
				}
				if problem.Bundle == tc.wantSubject && strings.Contains(problem.Detail, tc.wantDetail) {
					return
				}
			}
			t.Errorf("problems %v do not contain invalid service %s %s", problems, tc.wantSubject, tc.wantDetail)
		})
	}
}

func TestNewSettingsValidation(t *testing.T) {
	t.Parallel()

	type settingCase struct { //nolint:govet // fieldalignment: table fields read in logical order
		name    string
		bundles []Bundle
		want    string
	}
	for _, tc := range []settingCase{
		{
			name: "malformed key",
			bundles: []Bundle{{ID: "app.a", Settings: config.Schema{
				Definitions: []config.Definition{{Key: "App.Port"}},
			}}},
			want: "schema.key",
		},
		{
			name: "duplicate key across bundles",
			bundles: []Bundle{
				{ID: "app.a", Settings: config.Schema{Definitions: []config.Definition{{Key: "app.port"}}}},
				{ID: "app.b", Settings: config.Schema{Definitions: []config.Definition{{Key: "app.port"}}}},
			},
			want: "duplicate app.port",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			k, err := New(tc.bundles, Options{})
			if err == nil {
				t.Fatalf("New: got kernel %v, want an error", k)
			}
			var problems Problems
			if !errors.As(err, &problems) {
				t.Fatalf("New error type: got %T, want Problems", err)
			}
			for _, problem := range problems {
				if problem.Kind == InvalidSetting && problem.Bundle == "-" && strings.Contains(problem.Detail, tc.want) {
					return
				}
			}
			t.Errorf("problems %v do not contain invalid setting %q", problems, tc.want)
		})
	}
}

func TestNewReturnsEveryProblem(t *testing.T) {
	t.Parallel()

	keyA := container.Key{Type: "A"}
	missing := container.Key{Type: "Missing"}
	bundles := []Bundle{
		{ID: "app.a", Requires: []string{"app.b"}},
		{ID: "app.b", Requires: []string{"app.a"}},
		{
			ID: "app.http",
			Services: []container.Descriptor{{
				Provider: "newA", Provides: keyA, Requires: []container.Key{missing}, Lifetime: container.Singleton,
			}},
			Settings: config.Schema{Definitions: []config.Definition{{Key: "Bad.Key"}}},
		},
	}

	first, err := New(bundles, Options{})
	if err == nil {
		t.Fatalf("New: got kernel %v, want an error", first)
	}
	var problems Problems
	if !errors.As(err, &problems) {
		t.Fatalf("New error type: got %T, want Problems", err)
	}
	want := map[ProblemKind]bool{Cycle: false, InvalidService: false, InvalidSetting: false}
	for _, problem := range problems {
		if _, ok := want[problem.Kind]; ok {
			want[problem.Kind] = true
		}
	}
	for kind, found := range want {
		if !found {
			t.Errorf("problems %v do not include %s", problems, kind)
		}
	}
	for i := 1; i < len(problems); i++ {
		prev, cur := problems[i-1], problems[i]
		if prev.Kind > cur.Kind || (prev.Kind == cur.Kind && prev.Bundle > cur.Bundle) ||
			(prev.Kind == cur.Kind && prev.Bundle == cur.Bundle && prev.Detail > cur.Detail) {
			t.Errorf("problems are not sorted at %d: %v then %v", i, prev, cur)
		}
	}

	reversed := []Bundle{bundles[2], bundles[1], bundles[0]}
	_, otherErr := New(reversed, Options{})
	if otherErr == nil {
		t.Fatal("New reversed: got nil error")
	}
	if otherErr.Error() != err.Error() {
		t.Errorf("problems depend on input order:\n%s\nvs\n%s", err, otherErr)
	}
}

func TestNewValidatesServicesWhenPlanFails(t *testing.T) {
	t.Parallel()

	keyA := container.Key{Type: "A"}
	missing := container.Key{Type: "Missing"}
	_, err := New([]Bundle{
		{ID: "app.a", Services: []container.Descriptor{{
			Provider: "newA", Provides: keyA, Requires: []container.Key{missing}, Lifetime: container.Singleton,
		}}},
		{ID: "app.a"},
	}, Options{})
	if err == nil {
		t.Fatal("New: got nil error")
	}
	var problems Problems
	if !errors.As(err, &problems) {
		t.Fatalf("New error type: got %T, want Problems", err)
	}
	kinds := make(map[ProblemKind]bool)
	for _, problem := range problems {
		kinds[problem.Kind] = true
	}
	if !kinds[DuplicateBundle] {
		t.Errorf("problems %v do not include %s", problems, DuplicateBundle)
	}
	if !kinds[InvalidService] {
		t.Errorf("problems %v do not include %s", problems, InvalidService)
	}
}

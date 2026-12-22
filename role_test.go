package kernel

import (
	"context"
	"errors"
	"go/build"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"

	"github.com/concertalis/config"
	"github.com/concertalis/container"
)

func makeRoleBundle(id string, roles []Role, requires []string, log *eventLog) Bundle {
	record := func(action string) HookFunc {
		return func(context.Context) error {
			log.add(id + ":" + action)
			return nil
		}
	}
	return Bundle{
		ID:       id,
		Requires: requires,
		Roles:    roles,
		Hooks: Hooks{
			Instantiate: record("instantiate"),
			Start:       record("start"),
			Ready:       record("ready"),
			Drain:       record("drain"),
			Stop:        record("stop"),
			Close:       record("close"),
		},
	}
}

func TestRoleConstants(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		role Role
		want string
	}{
		{RoleHTTP, "http"},
		{RoleWorker, "worker"},
		{RoleScheduler, "scheduler"},
		{RoleConsole, "console"},
	} {
		if got := string(tc.role); got != tc.want {
			t.Errorf("role: got %q, want %q", got, tc.want)
		}
	}
}

func TestTwoRolesInOneKernelRunBoth(t *testing.T) {
	t.Parallel()

	log := &eventLog{}
	bundles := []Bundle{
		makeRoleBundle("app.console", []Role{RoleConsole}, []string{"app.core"}, log),
		makeRoleBundle("app.worker", []Role{RoleWorker}, []string{"app.core"}, log),
		makeRoleBundle("app.http", []Role{RoleHTTP}, []string{"app.core"}, log),
		makeRoleBundle("app.core", nil, nil, log),
	}
	k, err := New(bundles, Options{Roles: []Role{RoleHTTP, RoleWorker}})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if got, want := strings.Join(k.Order(), ","), "app.core,app.http,app.worker"; got != want {
		t.Fatalf("Order: got %q, want %q", got, want)
	}
	if err := k.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := k.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	got := log.all()
	for _, id := range []string{"app.core", "app.http", "app.worker"} {
		for _, action := range []string{"instantiate", "start", "ready", "drain", "stop", "close"} {
			event := id + ":" + action
			found := false
			for _, candidate := range got {
				if candidate == event {
					found = true
				}
			}
			if !found {
				t.Errorf("hook %s did not run in %v", event, got)
			}
		}
	}
	for _, event := range got {
		if strings.HasPrefix(event, "app.console:") {
			t.Errorf("inactive console bundle hook ran: %s", event)
		}
	}
}

func TestRolesFromSameBundlesRunSeparately(t *testing.T) {
	t.Parallel()

	makeBundles := func(log *eventLog) []Bundle {
		return []Bundle{
			makeRoleBundle("app.core", nil, nil, log),
			makeRoleBundle("app.http", []Role{RoleHTTP}, []string{"app.core"}, log),
			makeRoleBundle("app.worker", []Role{RoleWorker}, []string{"app.core"}, log),
		}
	}
	for _, tc := range []struct {
		role    Role
		want    string
		exclude string
	}{
		{RoleHTTP, "app.http", "app.worker"},
		{RoleWorker, "app.worker", "app.http"},
	} {
		t.Run(string(tc.role), func(t *testing.T) {
			t.Parallel()
			log := &eventLog{}
			k, err := New(makeBundles(log), Options{Roles: []Role{tc.role}})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if err := k.Start(context.Background()); err != nil {
				t.Fatalf("Start: %v", err)
			}
			if err := k.Shutdown(context.Background()); err != nil {
				t.Fatalf("Shutdown: %v", err)
			}
			got := strings.Join(log.all(), ",")
			if !strings.Contains(got, tc.want+":start") {
				t.Errorf("selected role bundle %s did not start: %s", tc.want, got)
			}
			if strings.Contains(got, tc.exclude+":") {
				t.Errorf("inactive bundle %s ran: %s", tc.exclude, got)
			}
		})
	}
}

func TestConsoleRoleNeverCallsHTTPBundleHooks(t *testing.T) {
	t.Parallel()

	log := &eventLog{}
	broken := container.Key{Type: "Broken"}
	missing := container.Key{Type: "Missing"}
	httpBundle := Bundle{
		ID:    "app.http",
		Roles: []Role{RoleHTTP},
		Services: []container.Descriptor{{
			Provider: "newBroken", Provides: broken, Requires: []container.Key{missing}, Lifetime: container.Singleton,
		}},
		Settings: config.Schema{Definitions: []config.Definition{{Key: "Bad.Key"}}},
		Hooks: Hooks{
			Instantiate: func(context.Context) error { log.add("http:instantiate"); return nil },
			Start:       func(context.Context) error { log.add("http:start"); return nil },
			Ready:       func(context.Context) error { log.add("http:ready"); return nil },
			Serve:       func(context.Context) error { log.add("http:serve"); return nil },
			Drain:       func(context.Context) error { log.add("http:drain"); return nil },
			Stop:        func(context.Context) error { log.add("http:stop"); return nil },
			Close:       func(context.Context) error { log.add("http:close"); return nil },
		},
	}
	console := makeRoleBundle("app.console", []Role{RoleConsole}, []string{"app.core"}, log)
	console.Hooks.Serve = func(context.Context) error { log.add("app.console:serve"); return nil }
	bundles := []Bundle{
		makeRoleBundle("app.core", nil, nil, log),
		httpBundle,
		console,
	}
	k, err := New(bundles, Options{Roles: []Role{RoleConsole}})
	if err != nil {
		t.Fatalf("New with console role: %v", err)
	}
	if got := log.all(); len(got) != 0 {
		t.Fatalf("New ran hooks: %v", got)
	}
	if got, want := strings.Join(k.Order(), ","), "app.core,app.console"; got != want {
		t.Fatalf("Order: got %q, want %q", got, want)
	}
	if err := k.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := k.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	got := log.all()
	for _, event := range got {
		if strings.HasPrefix(event, "http:") {
			t.Errorf("HTTP bundle hook ran under console role: %s", event)
		}
	}
	wantEvents := []string{
		"app.core:instantiate", "app.core:start", "app.core:ready",
		"app.console:instantiate", "app.console:start", "app.console:ready",
		"app.console:serve",
		"app.console:drain", "app.core:drain",
		"app.console:stop", "app.core:stop",
		"app.console:close", "app.core:close",
	}
	gotSet := make(map[string]bool, len(got))
	for _, event := range got {
		gotSet[event] = true
	}
	for _, event := range wantEvents {
		if !gotSet[event] {
			t.Errorf("console run missing event %s in %v", event, got)
		}
	}
}

func TestActiveRequiresInactiveIsProblem(t *testing.T) {
	t.Parallel()

	log := &eventLog{}
	bundles := []Bundle{
		makeRoleBundle("app.core", nil, nil, log),
		makeRoleBundle("app.http", []Role{RoleHTTP}, []string{"app.core"}, log),
		makeRoleBundle("app.console", []Role{RoleConsole}, []string{"app.http"}, log),
	}
	k, err := New(bundles, Options{Roles: []Role{RoleConsole}})
	if err == nil {
		t.Fatalf("New: got kernel %v, want an error", k)
	}
	var problems Problems
	if !errors.As(err, &problems) {
		t.Fatalf("New error type: got %T, want Problems", err)
	}
	found := false
	for _, problem := range problems {
		if problem.Kind == UnknownRequirement && problem.Bundle == "app.console" {
			t.Errorf("inactive requirement reported as unknown: %v", problem)
		}
		if problem.Kind == InactiveRequirement && problem.Bundle == "app.console" {
			found = true
			if !strings.Contains(problem.Detail, "app.http") {
				t.Errorf("inactive requirement detail %q does not name app.http", problem.Detail)
			}
		}
	}
	if !found {
		t.Errorf("problems %v do not contain an inactive requirement for app.console", problems)
	}
	if got := log.all(); len(got) != 0 {
		t.Errorf("hooks ran while New failed: %v", got)
	}

	t.Run("unknown requirement stays unknown", func(t *testing.T) {
		t.Parallel()
		_, err := New([]Bundle{{ID: "app.a", Requires: []string{"app.missing"}}}, Options{})
		if err == nil {
			t.Fatal("New: got nil, want an error")
		}
		var problems Problems
		if !errors.As(err, &problems) {
			t.Fatalf("New error type: got %T, want Problems", err)
		}
		for _, problem := range problems {
			if problem.Kind == UnknownRequirement && problem.Bundle == "app.a" && strings.Contains(problem.Detail, "app.missing") {
				return
			}
		}
		t.Errorf("problems %v do not contain an unknown requirement for app.a", problems)
	})
}

func TestUnknownRoleProblem(t *testing.T) {
	t.Parallel()

	k, err := New([]Bundle{
		{ID: "app.a", Roles: []Role{RoleHTTP}},
	}, Options{Roles: []Role{RoleHTTP, Role("htp")}})
	if err == nil {
		t.Fatalf("New: got kernel %v, want an error", k)
	}
	var problems Problems
	if !errors.As(err, &problems) {
		t.Fatalf("New error type: got %T, want Problems", err)
	}
	if len(problems) != 1 || problems[0].Kind != UnknownRole || problems[0].Bundle != "htp" {
		t.Errorf("problems: got %v, want one unknown role problem for htp", problems)
	}
}

func TestNewReturnsRoleProblemsWithOtherProblems(t *testing.T) {
	t.Parallel()

	keyA := container.Key{Type: "A"}
	missing := container.Key{Type: "Missing"}
	bundles := []Bundle{
		{ID: "app.db", Roles: []Role{RoleWorker}},
		{
			ID:       "app.http",
			Roles:    []Role{RoleHTTP},
			Requires: []string{"app.db"},
			Services: []container.Descriptor{{
				Provider: "newA", Provides: keyA, Requires: []container.Key{missing}, Lifetime: container.Singleton,
			}},
			Settings: config.Schema{Definitions: []config.Definition{{Key: "Bad.Key"}}},
		},
	}
	opts := Options{Roles: []Role{RoleHTTP, Role("htp")}}
	k, err := New(bundles, opts)
	if err == nil {
		t.Fatalf("New: got kernel %v, want an error", k)
	}
	var problems Problems
	if !errors.As(err, &problems) {
		t.Fatalf("New error type: got %T, want Problems", err)
	}
	want := map[ProblemKind]bool{
		InactiveRequirement: false,
		UnknownRole:         false,
		InvalidService:      false,
		InvalidSetting:      false,
	}
	for _, problem := range problems {
		if problem.Kind == UnknownRequirement {
			t.Errorf("inactive requirement was reported as unknown: %v", problem)
		}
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

	reversed := []Bundle{bundles[1], bundles[0]}
	_, otherErr := New(reversed, opts)
	if otherErr == nil {
		t.Fatal("New reversed: got nil error")
	}
	if otherErr.Error() != err.Error() {
		t.Errorf("role problems depend on input order:\n%s\nvs\n%s", err, otherErr)
	}
}

func TestEmptyRolesAndEmptySelectionAllActive(t *testing.T) {
	t.Parallel()

	t.Run("empty selection selects every role", func(t *testing.T) {
		t.Parallel()
		log := &eventLog{}
		bundles := []Bundle{
			makeRoleBundle("app.c", nil, nil, log),
			makeRoleBundle("app.a", []Role{RoleHTTP}, nil, log),
			makeRoleBundle("app.b", []Role{RoleWorker}, nil, log),
		}
		k, err := New(bundles, Options{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if got, want := strings.Join(k.Order(), ","), "app.a,app.b,app.c"; got != want {
			t.Fatalf("Order: got %q, want %q", got, want)
		}
		if err := k.Start(context.Background()); err != nil {
			t.Fatalf("Start: %v", err)
		}
		if err := k.Shutdown(context.Background()); err != nil {
			t.Fatalf("Shutdown: %v", err)
		}
		got := strings.Join(log.all(), ",")
		for _, id := range []string{"app.a", "app.b", "app.c"} {
			if !strings.Contains(got, id+":start") {
				t.Errorf("bundle %s did not start with empty selection: %s", id, got)
			}
		}
	})

	t.Run("bundle with no roles is active in every selection", func(t *testing.T) {
		t.Parallel()
		log := &eventLog{}
		k, err := New([]Bundle{
			makeRoleBundle("app.a", nil, nil, log),
			makeRoleBundle("app.b", []Role{RoleHTTP}, nil, log),
		}, Options{Roles: []Role{RoleHTTP}})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if got, want := strings.Join(k.Order(), ","), "app.a,app.b"; got != want {
			t.Fatalf("Order: got %q, want %q", got, want)
		}
		if err := k.Start(context.Background()); err != nil {
			t.Fatalf("Start: %v", err)
		}
		if err := k.Shutdown(context.Background()); err != nil {
			t.Fatalf("Shutdown: %v", err)
		}
		got := strings.Join(log.all(), ",")
		for _, id := range []string{"app.a", "app.b"} {
			if !strings.Contains(got, id+":start") {
				t.Errorf("bundle %s did not start: %s", id, got)
			}
		}
	})
}

func TestOptionsRolesCopied(t *testing.T) {
	t.Parallel()

	log := &eventLog{}
	bundles := []Bundle{
		makeRoleBundle("app.http", []Role{RoleHTTP}, nil, log),
		makeRoleBundle("app.worker", []Role{RoleWorker}, nil, log),
	}
	opts := Options{Roles: []Role{RoleHTTP}}
	k, err := New(bundles, opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	opts.Roles[0] = RoleWorker
	if got, want := strings.Join(k.Order(), ","), "app.http"; got != want {
		t.Errorf("Order after mutating Options.Roles: got %q, want %q", got, want)
	}
	if len(k.opts.Roles) != 1 || k.opts.Roles[0] != RoleHTTP {
		t.Errorf("stored Options.Roles: got %v, want [http]", k.opts.Roles)
	}
	if err := k.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := k.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	got := strings.Join(log.all(), ",")
	if !strings.Contains(got, "app.http:start") || strings.Contains(got, "app.worker:") {
		t.Errorf("hooks after mutating Options.Roles: %s", got)
	}
}

func TestDoesNotImportOSSignal(t *testing.T) {
	t.Parallel()

	pkg, err := build.ImportDir(".", 0)
	if err != nil {
		t.Fatalf("build.ImportDir: %v", err)
	}
	if len(pkg.GoFiles) == 0 {
		t.Fatal("build.ImportDir found no non-test Go files")
	}
	fset := token.NewFileSet()
	for _, name := range pkg.GoFiles {
		file, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parser.ParseFile(%s): %v", name, err)
		}
		for _, imp := range file.Imports {
			if imp.Path == nil {
				continue
			}
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("%s import path %s: %v", name, imp.Path.Value, err)
			}
			if path == "os/signal" {
				t.Errorf("%s imports os/signal; signal handling belongs to the executable", name)
			}
		}
	}
	for _, file := range pkg.CgoFiles {
		t.Errorf("unexpected cgo file %s in the kernel package", file)
	}
}

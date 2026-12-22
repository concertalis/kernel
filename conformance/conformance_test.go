package conformance_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/concertalis/kernel"
	"github.com/concertalis/kernel/conformance"
)

func TestAllFixture(t *testing.T) {
	t.Parallel()

	conformance.All(t, conformance.FixtureBundle)
}

func TestConformanceReportsBadBundle(t *testing.T) {
	t.Parallel()

	t.Run("invalid bundle", func(t *testing.T) {
		t.Parallel()
		report := &conformance.Report{}
		conformance.All(report, func() kernel.Bundle {
			return kernel.Bundle{ID: "Bad.ID"}
		})
		if err := report.Err(); err == nil {
			t.Fatal("All reported no failures for an invalid bundle")
		}
		joined := strings.Join(report.Failures, "\n")
		if !strings.Contains(joined, "Validate") {
			t.Errorf("failures do not report validation: %s", joined)
		}
		if !strings.Contains(joined, "New") {
			t.Errorf("failures do not report the building failure: %s", joined)
		}
	})

	t.Run("failing start hook", func(t *testing.T) {
		t.Parallel()
		report := &conformance.Report{}
		conformance.All(report, func() kernel.Bundle {
			return kernel.Bundle{
				ID: "app.bad",
				Hooks: kernel.Hooks{
					Start: func(context.Context) error { return errors.New("start failed") },
				},
			}
		})
		if err := report.Err(); err == nil {
			t.Fatal("All reported no failures for a failing Start hook")
		}
		joined := strings.Join(report.Failures, "\n")
		if !strings.Contains(joined, "Start") || !strings.Contains(joined, "start failed") {
			t.Errorf("failures do not report the start failure: %s", joined)
		}
	})
}

func writeModule(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(content), 0o600); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	return dir
}

func TestFrameworkFreeAcceptsModule(t *testing.T) {
	t.Parallel()

	dir := writeModule(t, "module example.com/adapter\n\ngo 1.27\n\nrequire github.com/concertalis/container v0.2.0\n")
	if err := conformance.FrameworkFree(dir); err != nil {
		t.Fatalf("FrameworkFree rejected a module without the framework distribution: %v", err)
	}
}

func TestFrameworkFreeRejectsFrameworkDistribution(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		mod  string
	}{
		{
			name: "exact module",
			mod:  "module example.com/adapter\n\ngo 1.27\n\nrequire github.com/concertalis/concertalis v0.1.0\n",
		},
		{
			name: "subpackage",
			mod:  "module example.com/adapter\n\ngo 1.27\n\nrequire github.com/concertalis/concertalis/http v0.1.0\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := writeModule(t, tc.mod)
			if err := conformance.FrameworkFree(dir); err == nil {
				t.Fatal("FrameworkFree accepted a module that names the framework distribution")
			}
		})
	}
}

func TestKernelModuleIsFrameworkFree(t *testing.T) {
	t.Parallel()

	if err := conformance.FrameworkFree(".."); err != nil {
		t.Fatal(err)
	}
}

func TestReportCollectsFailures(t *testing.T) {
	t.Parallel()

	report := &conformance.Report{}
	report.Errorf("first")
	report.Errorf("second %d", 2)
	err := report.Err()
	if err == nil {
		t.Fatal("report.Err returned nil after failures")
	}
	if !strings.Contains(err.Error(), "first") || !strings.Contains(err.Error(), "second 2") {
		t.Errorf("report.Err = %q, want both failures", err)
	}
	empty := &conformance.Report{}
	if err := empty.Err(); err != nil {
		t.Fatalf("empty report.Err = %v, want nil", err)
	}
}

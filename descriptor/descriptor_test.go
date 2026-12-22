package descriptor_test

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/concertalis/contracts"
	"github.com/concertalis/kernel"
	"github.com/concertalis/kernel/descriptor"
)

var update = flag.Bool("update", false, "rewrite the golden files")

func testSpan(line uint32) contracts.SourceSpan {
	return contracts.SourceSpan{
		File:        "internal/app/bundles.go",
		StartLine:   line,
		StartColumn: 2,
		EndLine:     line,
		EndColumn:   24,
	}
}

func sampleRequest() descriptor.Request {
	return descriptor.Request{
		Revision: "9f2c1a",
		Declarations: []descriptor.Declaration{
			{
				Bundle: kernel.Bundle{
					ID:       "app.http",
					Requires: []string{"app.db", "app.core"},
					Roles:    []kernel.Role{kernel.RoleScheduler, kernel.RoleHTTP},
					Contributions: []kernel.Contribution{
						{Kind: "route", ID: "GET /users"},
						{Kind: "command", ID: "migrate"},
					},
					Opaque: true,
				},
				Span:          testSpan(12),
				Evidence:      descriptor.EvidenceDeclared,
				ModuleVersion: "v0.2.0",
			},
			{
				Bundle:        kernel.Bundle{ID: "app.db"},
				Span:          testSpan(20),
				Evidence:      descriptor.EvidenceVerifiedStatic,
				ModuleVersion: "",
			},
			{
				Bundle:        kernel.Bundle{ID: "app.core"},
				Span:          testSpan(30),
				Evidence:      "",
				ModuleVersion: "v0.2.0",
			},
		},
	}
}

func validDeclaration() descriptor.Declaration {
	return descriptor.Declaration{
		Bundle:        kernel.Bundle{ID: "app.core"},
		Span:          testSpan(10),
		Evidence:      descriptor.EvidenceDeclared,
		ModuleVersion: "v0.2.0",
	}
}

func goldenBytes(t *testing.T, descriptors []descriptor.Descriptor) []byte {
	t.Helper()
	data, err := descriptor.JSON(descriptors)
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	return append(data, '\n')
}

func TestSchemaVersion(t *testing.T) {
	t.Parallel()

	got := descriptor.SchemaVersion()
	want := contracts.SchemaVersion{Major: 1}
	if got != want {
		t.Fatalf("SchemaVersion() = %s, want %s", got, want)
	}
	if got.String() != "1.0.0" {
		t.Fatalf("SchemaVersion().String() = %q, want 1.0.0", got.String())
	}
}

func TestEvidenceValidate(t *testing.T) {
	t.Parallel()

	for _, evidence := range []descriptor.Evidence{
		descriptor.EvidenceVerifiedStatic,
		descriptor.EvidenceDeclared,
		descriptor.EvidenceObservedRuntime,
		descriptor.EvidenceInferred,
		descriptor.EvidenceUnknown,
	} {
		if err := evidence.Validate(); err != nil {
			t.Errorf("Evidence(%q).Validate(): %v", evidence, err)
		}
	}
	for _, evidence := range []descriptor.Evidence{"", "guessed"} {
		err := evidence.Validate()
		if err == nil {
			t.Errorf("Evidence(%q).Validate(): got nil, want an error", evidence)
			continue
		}
		if !errors.Is(err, descriptor.ErrInvalid) {
			t.Errorf("Evidence(%q).Validate(): got %v, want ErrInvalid", evidence, err)
		}
	}
}

func TestExportMatchesGolden(t *testing.T) {
	t.Parallel()

	descriptors, err := descriptor.Export(sampleRequest())
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	got := goldenBytes(t, descriptors)
	path := filepath.Join("testdata", "bundles.golden.json")
	if *update {
		if mkdirErr := os.MkdirAll(filepath.Dir(path), 0o755); mkdirErr != nil {
			t.Fatalf("create testdata: %v", mkdirErr)
		}
		if writeErr := os.WriteFile(path, got, 0o644); writeErr != nil {
			t.Fatalf("write golden: %v", writeErr)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v", path, err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("descriptors do not match %s\n--- got ---\n%s\n--- want ---\n%s", path, got, want)
	}
}

func TestJSONIsByteStable(t *testing.T) {
	t.Parallel()

	first, err := descriptor.Export(sampleRequest())
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	second, err := descriptor.Export(sampleRequest())
	if err != nil {
		t.Fatalf("Export again: %v", err)
	}
	firstBytes, err := descriptor.JSON(first)
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	firstAgain, err := descriptor.JSON(first)
	if err != nil {
		t.Fatalf("JSON again: %v", err)
	}
	if !bytes.Equal(firstBytes, firstAgain) {
		t.Fatal("descriptor JSON is not byte-stable across two runs")
	}
	secondBytes, err := descriptor.JSON(second)
	if err != nil {
		t.Fatalf("JSON second export: %v", err)
	}
	if !bytes.Equal(firstBytes, secondBytes) {
		t.Fatal("two exports of the same request produced different JSON")
	}

	reversed := sampleRequest()
	reversed.Declarations[0], reversed.Declarations[2] = reversed.Declarations[2], reversed.Declarations[0]
	http0 := reversed.Declarations[2]
	http0.Bundle = reversed.Declarations[2].Bundle
	slices.Reverse(http0.Bundle.Requires)
	slices.Reverse(http0.Bundle.Roles)
	slices.Reverse(http0.Bundle.Contributions)
	reversed.Declarations[2] = http0
	reversedDescriptors, err := descriptor.Export(reversed)
	if err != nil {
		t.Fatalf("Export reversed: %v", err)
	}
	reversedBytes, err := descriptor.JSON(reversedDescriptors)
	if err != nil {
		t.Fatalf("JSON reversed: %v", err)
	}
	if !bytes.Equal(firstBytes, reversedBytes) {
		t.Fatal("declaration or slice order changed the exported JSON")
	}
	if bytes.Contains(firstBytes, []byte("null")) {
		t.Fatalf("exported JSON contains null instead of empty arrays:\n%s", firstBytes)
	}
}

func TestExportErrorsReturnNoDescriptors(t *testing.T) {
	t.Parallel()

	base := validDeclaration()
	withoutSpan := base
	withoutSpan.Span = contracts.SourceSpan{}
	badSpan := base
	badSpan.Span = contracts.SourceSpan{File: "internal/app/bundles.go"}
	badEvidence := base
	badEvidence.Evidence = descriptor.Evidence("guessed")
	badBundle := base
	badBundle.Bundle = kernel.Bundle{ID: "Bad.ID"}
	selfRequirement := base
	selfRequirement.Bundle = kernel.Bundle{ID: "app.core", Requires: []string{"app.core"}}
	unknownRequirement := base
	unknownRequirement.Bundle = kernel.Bundle{ID: "app.http", Requires: []string{"app.missing"}}
	cycleA := base
	cycleA.Bundle = kernel.Bundle{ID: "app.a", Requires: []string{"app.b"}}
	cycleB := base
	cycleB.Bundle = kernel.Bundle{ID: "app.b", Requires: []string{"app.a"}}

	//nolint:govet // fieldalignment: the table fields read in case order
	tests := []struct {
		name    string
		request descriptor.Request
		want    error
	}{
		{"empty input", descriptor.Request{}, descriptor.ErrNoDeclarations},
		{"missing span", descriptor.Request{Declarations: []descriptor.Declaration{withoutSpan}}, descriptor.ErrMissingSpan},
		{"invalid span", descriptor.Request{Declarations: []descriptor.Declaration{badSpan}}, descriptor.ErrInvalid},
		{"invalid evidence", descriptor.Request{Declarations: []descriptor.Declaration{badEvidence}}, descriptor.ErrInvalid},
		{"invalid bundle", descriptor.Request{Declarations: []descriptor.Declaration{badBundle}}, descriptor.ErrInvalid},
		{"self requirement", descriptor.Request{Declarations: []descriptor.Declaration{selfRequirement}}, descriptor.ErrInvalid},
		{"duplicate bundle id", descriptor.Request{Declarations: []descriptor.Declaration{base, base}}, descriptor.ErrInvalid},
		{"unknown requirement", descriptor.Request{Declarations: []descriptor.Declaration{unknownRequirement}}, descriptor.ErrInvalid},
		{"cycle", descriptor.Request{Declarations: []descriptor.Declaration{cycleA, cycleB}}, descriptor.ErrInvalid},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			descriptors, err := descriptor.Export(tc.request)
			if !errors.Is(err, tc.want) {
				t.Fatalf("Export error = %v, want %v", err, tc.want)
			}
			if len(descriptors) != 0 {
				t.Fatalf("Export returned %d descriptors on error, want none", len(descriptors))
			}
		})
	}
}

func TestValidateRejectsMalformedDescriptors(t *testing.T) {
	t.Parallel()

	exported, err := descriptor.Export(sampleRequest())
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	valid := exported[2]

	//nolint:govet // fieldalignment: the table fields read in case order
	cases := []struct {
		name   string
		mutate func(*descriptor.Descriptor)
	}{
		{"zero schema version", func(d *descriptor.Descriptor) {
			d.SchemaVersion = contracts.SchemaVersion{}
		}},
		{"wrong kind", func(d *descriptor.Descriptor) {
			d.Kind = descriptor.NodeKind("service")
		}},
		{"empty id", func(d *descriptor.Descriptor) { d.ID = "" }},
		{"wrong id prefix", func(d *descriptor.Descriptor) { d.ID = "config:" + d.Name }},
		{"id subject mismatch", func(d *descriptor.Descriptor) { d.ID = "bundle:other" }},
		{"zero source span", func(d *descriptor.Descriptor) { d.SourceSpan = contracts.SourceSpan{} }},
		{"invalid source span", func(d *descriptor.Descriptor) {
			d.SourceSpan = contracts.SourceSpan{File: "internal/app/bundles.go"}
		}},
		{"unknown evidence", func(d *descriptor.Descriptor) { d.Evidence = descriptor.Evidence("guessed") }},
		{"invalid bundle id", func(d *descriptor.Descriptor) {
			d.Name = "Bad.ID"
			d.ID = "bundle:Bad.ID"
		}},
		{"self requirement", func(d *descriptor.Descriptor) {
			d.Requires = []string{d.Name}
		}},
		{"invalid requirement", func(d *descriptor.Descriptor) {
			d.Requires = []string{"Bad.ID"}
		}},
		{"duplicate requirement", func(d *descriptor.Descriptor) {
			d.Requires = []string{"app.core", "app.core"}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			record := valid
			if record.Requires != nil {
				record.Requires = slices.Clone(record.Requires)
			}
			tc.mutate(&record)
			err := record.Validate()
			if err == nil {
				t.Fatal("Validate accepted a malformed descriptor")
			}
			if !errors.Is(err, descriptor.ErrInvalid) {
				t.Fatalf("Validate error = %v, want ErrInvalid", err)
			}
			if encoded, jsonErr := descriptor.JSON([]descriptor.Descriptor{record}); jsonErr == nil || encoded != nil {
				t.Errorf("JSON accepted a malformed descriptor: bytes=%q err=%v", encoded, jsonErr)
			}
		})
	}
}

func TestExportIDsAndFields(t *testing.T) {
	t.Parallel()

	descriptors, err := descriptor.Export(sampleRequest())
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	wantIDs := []string{"bundle:app.core", "bundle:app.db", "bundle:app.http"}
	if len(descriptors) != len(wantIDs) {
		t.Fatalf("descriptors = %d, want %d", len(descriptors), len(wantIDs))
	}
	for i, record := range descriptors {
		if record.ID != wantIDs[i] {
			t.Errorf("descriptors[%d].ID = %q, want %q", i, record.ID, wantIDs[i])
		}
		if record.Kind != descriptor.NodeBundle {
			t.Errorf("descriptor %q kind = %q, want %q", record.ID, record.Kind, descriptor.NodeBundle)
		}
		if record.SchemaVersion != descriptor.SchemaVersion() {
			t.Errorf("descriptor %q schema_version = %s, want %s", record.ID, record.SchemaVersion, descriptor.SchemaVersion())
		}
		if record.Revision != "9f2c1a" {
			t.Errorf("descriptor %q revision = %q, want 9f2c1a", record.ID, record.Revision)
		}
		if err := record.Validate(); err != nil {
			t.Errorf("descriptor %q Validate: %v", record.ID, err)
		}
	}
	core := descriptors[0]
	if core.Name != "app.core" || core.Evidence != descriptor.EvidenceDeclared || core.ModuleVersion != "v0.2.0" || core.Opaque {
		t.Errorf("core descriptor fields: %+v", core)
	}
	if core.Requires == nil || len(core.Requires) != 0 || core.Roles == nil || len(core.Roles) != 0 ||
		core.Contributions == nil || len(core.Contributions) != 0 {
		t.Errorf("core empty collections should be non-nil: %+v", core)
	}
	db := descriptors[1]
	if db.Name != "app.db" || db.Evidence != descriptor.EvidenceVerifiedStatic || db.ModuleVersion != "" {
		t.Errorf("db descriptor fields: %+v", db)
	}
	http := descriptors[2]
	if http.Name != "app.http" || http.Evidence != descriptor.EvidenceDeclared || http.ModuleVersion != "v0.2.0" || !http.Opaque {
		t.Errorf("http descriptor fields: %+v", http)
	}
	if want := []string{"app.core", "app.db"}; !slices.Equal(http.Requires, want) {
		t.Errorf("http requires = %v, want %v", http.Requires, want)
	}
	if want := []string{"http", "scheduler"}; !slices.Equal(http.Roles, want) {
		t.Errorf("http roles = %v, want %v", http.Roles, want)
	}
	wantContributions := []descriptor.Contribution{
		{Kind: "command", ID: "migrate"},
		{Kind: "route", ID: "GET /users"},
	}
	if !slices.Equal(http.Contributions, wantContributions) {
		t.Errorf("http contributions = %v, want %v", http.Contributions, wantContributions)
	}
	if http.SourceSpan != testSpan(12) {
		t.Errorf("http source span = %+v, want %+v", http.SourceSpan, testSpan(12))
	}
}

func TestExportAllowsEmptyModuleVersion(t *testing.T) {
	t.Parallel()

	request := sampleRequest()
	for i := range request.Declarations {
		request.Declarations[i].ModuleVersion = ""
	}
	descriptors, err := descriptor.Export(request)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	for _, record := range descriptors {
		if record.ModuleVersion != "" {
			t.Errorf("descriptor %q module_version = %q, want empty", record.ID, record.ModuleVersion)
		}
		if err := record.Validate(); err != nil {
			t.Errorf("Validate rejected an empty module_version: %v", err)
		}
	}
}

func TestExportRunsNoHooks(t *testing.T) {
	t.Parallel()

	var calls atomic.Int64
	hook := func(context.Context) error {
		calls.Add(1)
		panic("descriptor export ran a hook")
	}
	bundle := kernel.Bundle{
		ID: "app.core",
		Hooks: kernel.Hooks{
			Instantiate: hook,
			Start:       hook,
			Ready:       hook,
			Serve:       hook,
			Drain:       hook,
			Stop:        hook,
			Close:       hook,
		},
	}
	request := descriptor.Request{
		Revision: "9f2c1a",
		Declarations: []descriptor.Declaration{{
			Bundle:        bundle,
			Span:          testSpan(10),
			Evidence:      descriptor.EvidenceDeclared,
			ModuleVersion: "v0.2.0",
		}},
	}
	descriptors, err := descriptor.Export(request)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if len(descriptors) != 1 {
		t.Fatalf("descriptors = %d, want 1", len(descriptors))
	}
	if got := calls.Load(); got != 0 {
		t.Errorf("Export ran %d hooks, want 0", got)
	}
}

func TestNodeBundleMatchesIntelligenceContract(t *testing.T) {
	t.Parallel()

	if descriptor.NodeBundle != "bundle" {
		t.Fatalf("NodeBundle = %q, want bundle", descriptor.NodeBundle)
	}
	if got := strings.ReplaceAll(strings.ToLower(string(descriptor.NodeBundle)), " ", "-"); got != "bundle" {
		t.Fatalf("kind prefix = %q, want bundle", got)
	}

	adrPath := filepath.Join("..", "..", "intelligence", "docs", "adr", "0001-public-contract.md")
	adr, err := os.ReadFile(adrPath)
	if errors.Is(err, os.ErrNotExist) {
		t.Skipf("%s is not checked out; the cross-repo kind check needs the sibling", adrPath)
	}
	if err != nil {
		t.Fatalf("read intelligence ADR: %v", err)
	}
	for _, want := range []string{
		"NodeBundle",
		"twenty-six node kinds",
		"The prefix is the node kind literal lowercased",
		"`<kind-prefix>:<subject>`",
	} {
		if !bytes.Contains(adr, []byte(want)) {
			t.Errorf("intelligence ADR does not state %q", want)
		}
	}

	schemaPath := filepath.Join("..", "..", "intelligence", "schema.go")
	source, err := os.ReadFile(schemaPath)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		t.Fatalf("read intelligence schema: %v", err)
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, schemaPath, source, 0)
	if err != nil {
		t.Fatalf("parse intelligence schema: %v", err)
	}
	found := false
	ast.Inspect(file, func(node ast.Node) bool {
		spec, ok := node.(*ast.ValueSpec)
		if !ok {
			return true
		}
		for i, name := range spec.Names {
			if name.Name != "NodeBundle" || i >= len(spec.Values) {
				continue
			}
			if lit, ok := spec.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING && lit.Value == "\"bundle\"" {
				found = true
			}
		}
		return true
	})
	if !found {
		t.Error("intelligence schema.go does not declare NodeBundle as \"bundle\"")
	}
	if !bytes.Contains(source, []byte("func (k NodeKind) IDPrefix() string")) ||
		!bytes.Contains(source, []byte("ReplaceAll(strings.ToLower(string(k)), \" \", \"-\")")) {
		t.Error("intelligence schema.go does not derive kind prefixes by lowercasing and replacing spaces with hyphens")
	}
}

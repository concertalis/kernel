// Package descriptor exports the bundle nodes the intelligence graph ingests.
//
// Each declaration becomes one bundle node carrying the schema version,
// kind-prefixed ID, source span, evidence category, module version, revision,
// requirements, roles, contributions and opaque flag. Export reads declarations
// and never runs a hook, calls a constructor or reads configuration. The node
// kind literal is copied from the intelligence contract as a pinned string
// constant rather than imported from that module, which kernel must not depend
// on; a cross-check test keeps the copy honest. The wire form is byte-stable so
// a stored graph can be compared with a fresh export.
package descriptor

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/concertalis/contracts"
	"github.com/concertalis/kernel"
)

// SchemaVersion is the schema version this package writes. A major-only version
// marshals as the number 1.
func SchemaVersion() contracts.SchemaVersion {
	return contracts.SchemaVersion{Major: 1}
}

// NodeKind is an intelligence node kind.
type NodeKind string

// NodeBundle is the bundle node kind from the intelligence contract. It is the
// literal intelligence declares as NodeBundle.
const NodeBundle NodeKind = "bundle"

// Evidence is an intelligence confidence category.
type Evidence string

// The confidence categories in the intelligence contract order.
const (
	EvidenceVerifiedStatic  Evidence = "verified static"
	EvidenceDeclared        Evidence = "declared"
	EvidenceObservedRuntime Evidence = "observed runtime"
	EvidenceInferred        Evidence = "inferred"
	EvidenceUnknown         Evidence = "unknown"
)

// Validate rejects a category outside the confidence vocabulary.
func (e Evidence) Validate() error {
	switch e {
	case EvidenceVerifiedStatic, EvidenceDeclared, EvidenceObservedRuntime, EvidenceInferred, EvidenceUnknown:
		return nil
	default:
		return fmt.Errorf("%w: evidence %q is not a confidence category", ErrInvalid, string(e))
	}
}

var (
	// ErrNoDeclarations reports an empty request.
	ErrNoDeclarations = errors.New("kernel/descriptor: no declarations")
	// ErrMissingSpan reports a declaration without its source span.
	ErrMissingSpan = errors.New("kernel/descriptor: declaration has no source span")
	// ErrInvalid wraps every malformed declaration or descriptor.
	ErrInvalid = errors.New("kernel/descriptor: invalid descriptor")
)

// Contribution is one declared route, command, migration, subscriber or
// service on the wire.
type Contribution struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// Descriptor is one exported bundle node. ModuleVersion names the module that
// declared the bundle; an empty value means the caller did not know it, which is
// allowed. Roles are encoded as strings and collections are sorted canonically
// with empty arrays rather than null.
//
//nolint:govet // fieldalignment: the wire order is the contract
type Descriptor struct {
	ID            string                  `json:"id"`
	Kind          NodeKind                `json:"kind"`
	Name          string                  `json:"name"`
	SchemaVersion contracts.SchemaVersion `json:"schema_version"`
	SourceSpan    contracts.SourceSpan    `json:"source_span"`
	ModuleVersion string                  `json:"module_version"`
	Evidence      Evidence                `json:"evidence"`
	Revision      contracts.Revision      `json:"revision"`
	Requires      []string                `json:"requires"`
	Roles         []string                `json:"roles"`
	Contributions []Contribution          `json:"contributions"`
	Opaque        bool                    `json:"opaque"`
}

// Declaration is one bundle together with the source site that declared it, the
// evidence category for the claim and the declaring module's version.
// ModuleVersion may be empty when the caller did not know it.
//
//nolint:govet // fieldalignment: the field order mirrors the container declaration
type Declaration struct {
	Bundle        kernel.Bundle
	Span          contracts.SourceSpan
	Evidence      Evidence
	ModuleVersion string
}

// Request is one export run.
type Request struct {
	Revision     contracts.Revision
	Declarations []Declaration
}

// Export projects the declarations onto bundle descriptors, sorted by ID.
//
// The request must be non-empty, every declaration needs a valid bundle key and
// a non-zero valid source span, evidence defaults to declared when empty, and two
// declarations may not name the same bundle. The declared bundle graph must also
// be sound under kernel.Plan, so unknown requirements and cycles are rejected.
// On any error Export returns nil descriptors and runs no hook.
func Export(req Request) ([]Descriptor, error) {
	if len(req.Declarations) == 0 {
		return nil, ErrNoDeclarations
	}

	version := SchemaVersion()
	prefix := kindPrefix(NodeBundle)
	descriptors := make([]Descriptor, 0, len(req.Declarations))
	bundles := make([]kernel.Bundle, 0, len(req.Declarations))
	seen := make(map[string]struct{}, len(req.Declarations))

	for i, declaration := range req.Declarations {
		bundle := declaration.Bundle
		if declaration.Span.IsZero() {
			return nil, fmt.Errorf("%w (declaration %d)", ErrMissingSpan, i)
		}
		if err := declaration.Span.Validate(); err != nil {
			return nil, fmt.Errorf("%w: declaration %d: invalid source span: %w", ErrInvalid, i, err)
		}
		if err := bundle.Validate(); err != nil {
			return nil, fmt.Errorf("%w: declaration %d: %w", ErrInvalid, i, err)
		}
		evidence := declaration.Evidence
		if evidence == "" {
			evidence = EvidenceDeclared
		}
		if err := evidence.Validate(); err != nil {
			return nil, fmt.Errorf("%w: declaration %d: %w", ErrInvalid, i, err)
		}
		if _, duplicate := seen[bundle.ID]; duplicate {
			return nil, fmt.Errorf("%w: duplicate bundle id %q", ErrInvalid, bundle.ID)
		}
		seen[bundle.ID] = struct{}{}
		bundles = append(bundles, bundle)

		descriptor := Descriptor{
			ID:            prefix + ":" + bundle.ID,
			Kind:          NodeBundle,
			Name:          bundle.ID,
			SchemaVersion: version,
			SourceSpan:    declaration.Span,
			ModuleVersion: declaration.ModuleVersion,
			Evidence:      evidence,
			Revision:      req.Revision,
			Requires:      canonicalRequires(bundle.Requires),
			Roles:         canonicalRoles(bundle.Roles),
			Contributions: canonicalContributions(bundle.Contributions),
			Opaque:        bundle.Opaque,
		}
		if err := descriptor.Validate(); err != nil {
			return nil, fmt.Errorf("%w: declaration %d: %w", ErrInvalid, i, err)
		}
		descriptors = append(descriptors, descriptor)
	}

	if _, problems := kernel.Plan(bundles); problems != nil {
		return nil, fmt.Errorf("%w: invalid bundle graph for revision %q: %w", ErrInvalid, req.Revision, problems)
	}

	slices.SortFunc(descriptors, func(a, b Descriptor) int {
		return strings.Compare(a.ID, b.ID)
	})
	return descriptors, nil
}

// Validate checks that a descriptor carries its schema version, kind literal,
// kind-prefixed ID and matching name, non-zero valid source span, evidence
// category and a valid bundle ID and requirements.
func (d Descriptor) Validate() error {
	if err := d.SchemaVersion.Validate(); err != nil {
		return fmt.Errorf("%w: schema_version: %w", ErrInvalid, err)
	}
	if d.Kind != NodeBundle {
		return fmt.Errorf("%w: kind %q is not %q", ErrInvalid, d.Kind, NodeBundle)
	}
	if err := validateID(d.ID, d.Name); err != nil {
		return fmt.Errorf("%w: id: %w", ErrInvalid, err)
	}
	if d.SourceSpan.IsZero() {
		return fmt.Errorf("%w: %s has no source span", ErrInvalid, d.ID)
	}
	if err := d.SourceSpan.Validate(); err != nil {
		return fmt.Errorf("%w: source_span: %w", ErrInvalid, err)
	}
	if err := d.Evidence.Validate(); err != nil {
		return err
	}
	if err := (kernel.Bundle{ID: d.Name, Requires: d.Requires}).Validate(); err != nil {
		return fmt.Errorf("%w: bundle: %w", ErrInvalid, err)
	}
	return nil
}

// JSON renders descriptors as indented JSON with a fixed field order and the
// caller's order. No map is encoded, so the same descriptors produce the same
// bytes on every run.
func JSON(descriptors []Descriptor) ([]byte, error) {
	for _, descriptor := range descriptors {
		if err := descriptor.Validate(); err != nil {
			return nil, err
		}
	}
	var buffer bytes.Buffer
	if err := json.MarshalWrite(&buffer, descriptors, jsontext.WithIndent("  ")); err != nil {
		return nil, fmt.Errorf("kernel/descriptor: marshal: %w", err)
	}
	return buffer.Bytes(), nil
}

// kindPrefix derives the ID prefix from the kind literal: lowercased, with
// spaces replaced by hyphens, so "bundle" becomes "bundle".
func kindPrefix(kind NodeKind) string {
	return strings.ReplaceAll(strings.ToLower(string(kind)), " ", "-")
}

// validateID checks that the ID names the bundle kind, splits at the first colon
// and carries a non-empty subject equal to the bundle ID verbatim.
func validateID(id, name string) error {
	prefix, subject, ok := strings.Cut(id, ":")
	if !ok {
		return errors.New("want <kind>:<subject>")
	}
	if want := kindPrefix(NodeBundle); prefix != want {
		return fmt.Errorf("prefix %q is not %q", prefix, want)
	}
	if strings.TrimSpace(subject) == "" {
		return errors.New("want a non-empty subject after the kind prefix")
	}
	if name == "" || strings.TrimSpace(name) != name {
		return errors.New("want a bundle name without surrounding whitespace")
	}
	if subject != name {
		return fmt.Errorf("subject %q does not match name %q", subject, name)
	}
	return nil
}

func canonicalRequires(requires []string) []string {
	out := make([]string, 0, len(requires))
	out = append(out, requires...)
	slices.Sort(out)
	return out
}

func canonicalRoles(roles []kernel.Role) []string {
	out := make([]string, 0, len(roles))
	for _, role := range roles {
		out = append(out, string(role))
	}
	slices.Sort(out)
	return out
}

func canonicalContributions(contributions []kernel.Contribution) []Contribution {
	out := make([]Contribution, 0, len(contributions))
	for _, contribution := range contributions {
		out = append(out, Contribution{Kind: contribution.Kind, ID: contribution.ID})
	}
	slices.SortFunc(out, func(a, b Contribution) int {
		if c := strings.Compare(a.Kind, b.Kind); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

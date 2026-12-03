package probe

import (
	"errors"
	"sort"
	"strconv"
	"strings"
)

// --- Phases --------------------------------------------------------------

// Phase is one step of the application lifecycle, in order.
type Phase uint8

// The lifecycle phases.
const (
	Construct Phase = iota + 1
	ValidateGraph
	Instantiate
	Start
	Ready
	Drain
	Stop
)

// ParsePhase reads the lower-case name String renders.
func ParsePhase(s string) (Phase, error) {
	switch s {
	case "construct":
		return Construct, nil
	case "validate_graph":
		return ValidateGraph, nil
	case "instantiate":
		return Instantiate, nil
	case "start":
		return Start, nil
	case "ready":
		return Ready, nil
	case "drain":
		return Drain, nil
	case "stop":
		return Stop, nil
	default:
		return 0, errors.New("kernel: phase: unknown phase " + strconv.Quote(s))
	}
}

// String renders the lower-case name.
func (p Phase) String() string {
	switch p {
	case Construct:
		return "construct"
	case ValidateGraph:
		return "validate_graph"
	case Instantiate:
		return "instantiate"
	case Start:
		return "start"
	case Ready:
		return "ready"
	case Drain:
		return "drain"
	case Stop:
		return "stop"
	default:
		return "invalid"
	}
}

// --- Bundles -------------------------------------------------------------

// Bundle is one unit of application wiring.
type Bundle struct {
	ID       string
	Requires []string
}

// Validate checks a bundle in isolation.
func (b Bundle) Validate() error {
	if !validID(b.ID) {
		return errors.New("kernel: bundle.id: want dotted lower-case segments")
	}
	seen := make(map[string]struct{}, len(b.Requires))
	for _, required := range b.Requires {
		if !validID(required) {
			return errors.New("kernel: bundle.requires: want dotted lower-case segments, got " + strconv.Quote(required))
		}
		if required == b.ID {
			return errors.New("kernel: bundle.requires: " + b.ID + " requires itself")
		}
		if _, ok := seen[required]; ok {
			return errors.New("kernel: bundle.requires: duplicate " + required)
		}
		seen[required] = struct{}{}
	}
	return nil
}

func validID(id string) bool {
	if id == "" {
		return false
	}
	for segment := range strings.SplitSeq(id, ".") {
		if segment == "" || len(segment) > 128 {
			return false
		}
		for i := 0; i < len(segment); i++ {
			switch c := segment[i]; {
			case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
			case c == '-' || c == '_':
				if i == 0 || i == len(segment)-1 {
					return false
				}
			default:
				return false
			}
		}
	}
	return true
}

// --- Problems ------------------------------------------------------------

// ProblemKind names a class of planning problem.
type ProblemKind uint8

// The problem kinds.
const (
	InvalidBundle ProblemKind = iota + 1
	DuplicateBundle
	UnknownRequirement
	Cycle
)

// String renders the human name.
func (k ProblemKind) String() string {
	switch k {
	case InvalidBundle:
		return "invalid bundle"
	case DuplicateBundle:
		return "duplicate bundle"
	case UnknownRequirement:
		return "unknown requirement"
	case Cycle:
		return "cycle"
	default:
		return "unknown problem"
	}
}

// Problem is one planning failure.
//
// Kind, bundle and detail read as one sentence; the type is small and not hot.
//
//nolint:govet // fieldalignment
type Problem struct {
	Kind   ProblemKind
	Bundle string
	Detail string
}

// Error renders kind, bundle and detail.
func (p Problem) Error() string {
	return p.Kind.String() + ": " + p.Bundle + ": " + p.Detail
}

// Problems is the full result of a planning pass.
type Problems []Problem

// Error renders one problem per line.
func (p Problems) Error() string {
	if len(p) == 0 {
		return ""
	}
	lines := make([]string, 0, len(p)+1)
	lines = append(lines, strconv.Itoa(len(p))+" kernel problems:")
	for _, problem := range p {
		lines = append(lines, "  "+problem.Error())
	}
	return strings.Join(lines, "\n")
}

// --- Planning ------------------------------------------------------------

// Plan returns the start order: every bundle after the bundles it requires, with
// ready bundles taken in lexical order. It returns problems and no order when the
// graph is not sound.
func Plan(bundles []Bundle) ([]string, Problems) {
	var problems Problems
	known := make(map[string]Bundle, len(bundles))
	for _, bundle := range bundles {
		if err := bundle.Validate(); err != nil {
			problems = append(problems, Problem{Kind: InvalidBundle, Bundle: bundle.ID, Detail: err.Error()})
			continue
		}
		if _, ok := known[bundle.ID]; ok {
			problems = append(problems, Problem{Kind: DuplicateBundle, Bundle: bundle.ID, Detail: "declared more than once"})
			continue
		}
		known[bundle.ID] = bundle
	}
	for _, bundle := range bundles {
		for _, required := range bundle.Requires {
			if _, ok := known[required]; !ok {
				problems = append(problems, Problem{Kind: UnknownRequirement, Bundle: bundle.ID, Detail: "requires " + required + ", which no bundle declares"})
			}
		}
	}
	if len(problems) > 0 {
		return nil, sorted(problems)
	}

	remaining := make(map[string][]string, len(known))
	for id, bundle := range known {
		remaining[id] = append([]string(nil), bundle.Requires...)
	}
	order := make([]string, 0, len(known))
	for len(order) < len(known) {
		var ready []string
		for id, requires := range remaining {
			if len(requires) == 0 {
				ready = append(ready, id)
			}
		}
		if len(ready) == 0 {
			stuck := make([]string, 0, len(remaining))
			for id := range remaining {
				stuck = append(stuck, id)
			}
			sort.Strings(stuck)
			problems = append(problems, Problem{Kind: Cycle, Bundle: stuck[0], Detail: "cycle among " + strings.Join(stuck, ", ")})
			return nil, sorted(problems)
		}
		sort.Strings(ready)
		next := ready[0]
		order = append(order, next)
		delete(remaining, next)
		for id, requires := range remaining {
			kept := requires[:0]
			for _, required := range requires {
				if required != next {
					kept = append(kept, required)
				}
			}
			remaining[id] = kept
		}
	}
	return order, nil
}

func sorted(problems Problems) Problems {
	sort.SliceStable(problems, func(i, j int) bool {
		if problems[i].Kind != problems[j].Kind {
			return problems[i].Kind < problems[j].Kind
		}
		return problems[i].Bundle < problems[j].Bundle
	})
	return problems
}

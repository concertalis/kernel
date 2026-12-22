package kernel

import (
	"sort"
	"strconv"
	"strings"
)

// ProblemKind names a class of problem New or Plan reports.
type ProblemKind uint8

// The problem kinds.
const (
	InvalidBundle ProblemKind = iota + 1
	DuplicateBundle
	UnknownRequirement
	Cycle
	InactiveRequirement
	UnknownRole
	InvalidService
	InvalidSetting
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
	case InactiveRequirement:
		return "inactive requirement"
	case UnknownRole:
		return "unknown role"
	case InvalidService:
		return "invalid service"
	case InvalidSetting:
		return "invalid setting"
	default:
		return "unknown problem"
	}
}

// Problem is one building failure.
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

// Problems is the full result of a building pass.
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

// sortedProblems orders problems by kind, subject and detail so the result does
// not depend on the caller's input order.
func sortedProblems(problems Problems) Problems {
	sort.SliceStable(problems, func(i, j int) bool {
		a, b := problems[i], problems[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Bundle != b.Bundle {
			return a.Bundle < b.Bundle
		}
		return a.Detail < b.Detail
	})
	if len(problems) == 0 {
		return nil
	}
	return problems
}

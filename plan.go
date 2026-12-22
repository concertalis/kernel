package kernel

import (
	"sort"
	"strings"
)

// Plan returns the start order: every bundle after the bundles it requires, with
// ready bundles taken in lexical order. It returns problems and no order when the
// graph is not sound.
func Plan(bundles []Bundle) ([]string, Problems) {
	declared := make(map[string]struct{}, len(bundles))
	for _, bundle := range bundles {
		if bundle.Validate() == nil {
			declared[bundle.ID] = struct{}{}
		}
	}
	return planWithDeclared(bundles, declared)
}

// planWithDeclared plans the given bundles while treating declared as every
// bundle ID known to the application. A requirement missing from bundles but
// present in declared is an inactive requirement rather than an unknown one.
func planWithDeclared(bundles []Bundle, declared map[string]struct{}) ([]string, Problems) {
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
			if _, ok := known[required]; ok {
				continue
			}
			if _, ok := declared[required]; ok {
				problems = append(problems, Problem{
					Kind:   InactiveRequirement,
					Bundle: bundle.ID,
					Detail: "requires " + required + ", which is inactive under the selected roles",
				})
				continue
			}
			problems = append(problems, Problem{Kind: UnknownRequirement, Bundle: bundle.ID, Detail: "requires " + required + ", which no bundle declares"})
		}
	}
	if len(problems) > 0 {
		return nil, sortedProblems(problems)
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
			return nil, sortedProblems(problems)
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

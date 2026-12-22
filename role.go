package kernel

import "slices"

// Role selects which bundles of one binary are active. RoleHTTP, RoleWorker,
// RoleScheduler and RoleConsole are the built-in roles; an application may
// declare its own value.
type Role string

// The built-in runtime roles.
const (
	RoleHTTP      Role = "http"
	RoleWorker    Role = "worker"
	RoleScheduler Role = "scheduler"
	RoleConsole   Role = "console"
)

// selectActive returns the bundles active under the selected roles. An empty
// selection activates every role, and a bundle with no roles is active in every
// selection.
func selectActive(bundles []Bundle, selected []Role) []Bundle {
	if len(selected) == 0 {
		return bundles
	}
	active := make([]Bundle, 0, len(bundles))
	for _, bundle := range bundles {
		if len(bundle.Roles) == 0 || sharesRole(bundle.Roles, selected) {
			active = append(active, bundle)
		}
	}
	return active
}

func sharesRole(bundleRoles, selected []Role) bool {
	for _, role := range bundleRoles {
		if slices.Contains(selected, role) {
			return true
		}
	}
	return false
}

// roleProblems reports selected roles that no bundle declares.
func roleProblems(bundles []Bundle, selected []Role) Problems {
	if len(selected) == 0 {
		return nil
	}
	declared := make(map[Role]struct{})
	for _, bundle := range bundles {
		for _, role := range bundle.Roles {
			declared[role] = struct{}{}
		}
	}
	seen := make(map[Role]struct{}, len(selected))
	var problems Problems
	for _, role := range selected {
		if _, ok := seen[role]; ok {
			continue
		}
		seen[role] = struct{}{}
		if _, ok := declared[role]; !ok {
			problems = append(problems, Problem{
				Kind:   UnknownRole,
				Bundle: string(role),
				Detail: "no bundle declares this role",
			})
		}
	}
	return problems
}

// Package kernel holds the lifecycle vocabulary and bundle ordering of a
// Concertalis application.
//
// A bundle declares a stable ID and the bundles it requires. Planning orders
// them deterministically and refuses duplicate IDs, unknown requirements and
// cycles, because each of those is a build error rather than a runtime surprise.
// The lifecycle runs in fixed phases, from construction through readiness to a
// drain that stops hooks in reverse order; the runner that executes them lands
// with the lifecycle milestone.
package kernel

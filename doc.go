// Package kernel plans and runs the lifecycle of a Concertalis application.
//
// A bundle declares a stable ID, its requirements, optional roles, services,
// settings, contributions and hooks. Plan orders them deterministically and
// refuses duplicate IDs, unknown requirements and cycles, because each of those
// is a build error rather than a runtime surprise. New validates the whole graph
// and copies every received slice without running a hook. Start runs
// Instantiate, Start and Ready in dependency order, serves in goroutines, and
// Shutdown drains, cancels and stops in reverse order with configurable
// deadlines.
package kernel

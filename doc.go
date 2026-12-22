// Package kernel holds the lifecycle vocabulary, bundle planning and build
// validation of a Concertalis application.
//
// A bundle declares a stable ID, its requirements, optional roles, services,
// settings, contributions and hooks. Plan orders them deterministically and
// refuses duplicate IDs, unknown requirements and cycles, because each of those
// is a build error rather than a runtime surprise. New checks the whole graph
// and copies every received slice, running no hook. The lifecycle runs in fixed
// phases, from construction through readiness to a drain that stops hooks in
// reverse order.
package kernel

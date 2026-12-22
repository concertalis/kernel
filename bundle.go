package kernel

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/concertalis/config"
	"github.com/concertalis/container"
)

// HookFunc is one lifecycle hook. A nil hook counts as success.
type HookFunc func(context.Context) error

// Hooks are the lifecycle hooks a bundle may declare.
//
// Instantiate, Start and Ready run in dependency order; Drain, Stop and Close in
// reverse order. A hook should return soon after its context ends. The context of
// Instantiate, Start and Ready ends when Start returns, so work that continues
// afterwards belongs in Serve.
//
// Serve runs until its context is cancelled or its work is done. It returns nil
// or the context's error when it was asked to stop; the kernel reports anything
// else as a failure. A server that Drain shuts down should therefore not pass on
// http.ErrServerClosed.
type Hooks struct {
	Instantiate, Start, Ready, Serve, Drain, Stop, Close HookFunc
}

// Contribution is a route, command, migration, subscriber or service a bundle
// declares. Kernel records it for analysis only and never starts it.
type Contribution struct{ Kind, ID string }

// Bundle is one unit of application wiring.
//
//nolint:govet // fieldalignment: the field order is the ADR 0002 public contract
type Bundle struct {
	ID            string
	Requires      []string
	Roles         []Role // empty: active in every role
	Services      []container.Descriptor
	Settings      config.Schema
	Contributions []Contribution // declared for analysis only
	Hooks         Hooks
	Opaque        bool // registered dynamically
}

// Validate checks a bundle's ID and requirements in isolation.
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

// Options selects roles and sets lifecycle deadlines. A zero timeout uses the
// documented default: 30 seconds to start, 30 seconds to drain and 10 seconds
// for each Stop or Close hook. A negative timeout adds no deadline.
//
// StopTimeout is also how long the kernel waits for hooks that are still running
// when starting or draining runs out of time. If it is negative, a hook that
// never returns blocks the kernel.
type Options struct {
	Roles                                   []Role // empty: all roles
	StartTimeout, DrainTimeout, StopTimeout time.Duration
}

// Kernel is a built application graph. New validates it and Order reports its
// start order.
//
//nolint:govet // fieldalignment: lifecycle state reads better together
type Kernel struct {
	opts         Options
	order        []string
	bundles      map[string]Bundle
	mu           sync.Mutex
	phase        Phase
	state        lifecycleState
	startDone    chan struct{}
	shutdownDone chan struct{}
	shutdownErr  error
	serving      []*serveRun
}

// New checks every bundle, plans the active graph, validates the combined
// services and settings and returns every problem. It runs no hook, calls no
// constructor and reads no configuration.
func New(bundles []Bundle, opts Options) (*Kernel, error) {
	copied := cloneBundles(bundles)
	copiedOpts := opts
	copiedOpts.Roles = slices.Clone(opts.Roles)

	active := selectActive(copied, copiedOpts.Roles)
	declared := make(map[string]struct{}, len(copied))
	for _, bundle := range copied {
		if bundle.Validate() == nil {
			declared[bundle.ID] = struct{}{}
		}
	}

	var problems Problems
	order, planningProblems := planWithDeclared(active, declared)
	problems = append(problems, planningProblems...)
	problems = append(problems, roleProblems(copied, copiedOpts.Roles)...)
	problems = append(problems, serviceProblems(active)...)
	problems = append(problems, settingProblems(active)...)
	if len(problems) > 0 {
		return nil, sortedProblems(problems)
	}

	byID := make(map[string]Bundle, len(active))
	for _, bundle := range active {
		byID[bundle.ID] = bundle
	}
	return &Kernel{
		phase:   ValidateGraph,
		bundles: byID,
		order:   order,
		opts:    copiedOpts,
	}, nil
}

// Order returns a copy of the active start order.
func (k *Kernel) Order() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return slices.Clone(k.order)
}

// Phase returns the current lifecycle phase.
func (k *Kernel) Phase() Phase {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.phase
}

func cloneBundles(bundles []Bundle) []Bundle {
	out := make([]Bundle, len(bundles))
	for i, bundle := range bundles {
		out[i] = cloneBundle(bundle)
	}
	return out
}

func cloneBundle(bundle Bundle) Bundle {
	bundle.Requires = slices.Clone(bundle.Requires)
	bundle.Roles = slices.Clone(bundle.Roles)
	if bundle.Services != nil {
		services := make([]container.Descriptor, len(bundle.Services))
		for i, descriptor := range bundle.Services {
			descriptor.Requires = slices.Clone(descriptor.Requires)
			services[i] = descriptor
		}
		bundle.Services = services
	}
	bundle.Settings.Definitions = slices.Clone(bundle.Settings.Definitions)
	bundle.Contributions = slices.Clone(bundle.Contributions)
	return bundle
}

func serviceProblems(bundles []Bundle) Problems {
	var descriptors []container.Descriptor
	for _, bundle := range bundles {
		descriptors = append(descriptors, bundle.Services...)
	}
	violations := container.Validate(descriptors)
	var problems Problems
	for _, violation := range violations {
		subject := violation.Key.String()
		if subject == "" {
			subject = "-"
		}
		problems = append(problems, Problem{
			Kind:   InvalidService,
			Bundle: subject,
			Detail: violation.Kind.String() + ": " + violation.Detail,
		})
	}
	return problems
}

func settingProblems(bundles []Bundle) Problems {
	var definitions []config.Definition
	for _, bundle := range bundles {
		definitions = append(definitions, bundle.Settings.Definitions...)
	}
	if err := (config.Schema{Definitions: definitions}).Validate(); err != nil {
		return Problems{{Kind: InvalidSetting, Bundle: "-", Detail: err.Error()}}
	}
	return nil
}

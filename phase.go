package kernel

import (
	"errors"
	"strconv"
)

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

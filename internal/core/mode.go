package core

import "fmt"

// Mode is what the gate does with an agent's own action nothing else decided
// (ADR-0094).
type Mode string

// The permission modes.
const (
	// ModeAsk escalates the action to the judge, then to the operator.
	ModeAsk Mode = "ask"
	// ModeAuto allows it, within the floor the node keeps.
	ModeAuto Mode = "auto"
	// ModePlan refuses every action of the agent's own that is not a read.
	ModePlan Mode = "plan"
)

// CheckMode reports whether m is a permission mode; empty sets none.
func CheckMode(m Mode) error {
	switch m {
	case "", ModeAsk, ModeAuto, ModePlan:
		return nil
	}
	return fmt.Errorf("mode %q is not one of %s, %s, %s", m, ModeAsk, ModeAuto, ModePlan)
}

// strictness orders the modes, the most restrictive highest.
var strictness = map[Mode]int{ModeAuto: 1, ModeAsk: 2, ModePlan: 3}

// Narrowest is the most restrictive of the modes set among ms (ADR-0094 point
// 5): plan over ask over auto. With none set it is ask. A mode it does not
// know is read as plan: it never loosens.
func Narrowest(ms ...Mode) Mode {
	out := Mode("")
	for _, m := range ms {
		if m != "" && strictness[m] == 0 {
			return ModePlan
		}
		if strictness[m] > strictness[out] {
			out = m
		}
	}
	if out == "" {
		return ModeAsk
	}
	return out
}

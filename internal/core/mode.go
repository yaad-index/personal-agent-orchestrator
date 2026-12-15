package core

import "fmt"

// Mode is what the gate does with an agent's own action nothing else decided
// (ADR-0094).
type Mode string

// The permission modes.
const (
	// ModeAsk escalates the action to the judge, then to the operator.
	ModeAsk Mode = "ask"
	// ModeAuto allows it, but for the node's deny-list (ADR-0104 point 3).
	ModeAuto Mode = "auto"
	// ModeSkip allows it (ADR-0104 point 2).
	ModeSkip Mode = "skip"
	// ModePlan refuses every action of the agent's own that is not a read.
	ModePlan Mode = "plan"
)

// CheckMode reports whether m is a permission mode; empty sets none.
func CheckMode(m Mode) error {
	switch m {
	case "", ModeAsk, ModeAuto, ModeSkip, ModePlan:
		return nil
	}
	return fmt.Errorf("mode %q is not one of %s", m, ModeNames)
}

// ModeNames lists the permission modes, for a message.
const ModeNames = "ask, auto, skip, plan"

// Confined reports whether m is a mode only the operator confers and that
// holds only in a session started confined: auto and skip (ADR-0097 point 4,
// ADR-0104 point 2).
func (m Mode) Confined() bool { return m == ModeAuto || m == ModeSkip }

// strictness orders the modes, the most restrictive highest.
var strictness = map[Mode]int{ModeSkip: 1, ModeAuto: 2, ModeAsk: 3, ModePlan: 4}

// Narrowest is the most restrictive of the modes set among ms (ADR-0094 point
// 5): plan over ask over auto over skip. With none set it is ask. A mode it does not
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

package config

import (
	"fmt"
	"slices"
)

// Priorities are the priorities a task may carry, highest first, and the one
// a task takes when its creator names none (ADR-0113).
type Priorities struct {
	Values  []Priority `yaml:"values"`
	Default string     `yaml:"default"`
}

// Priority is one priority a task may carry.
type Priority struct {
	Name string `yaml:"name"`
	// Budget is BudgetGated or BudgetExempt: whether the budget gate holds a
	// task of this priority back when its account has no headroom.
	Budget string `yaml:"budget"`
}

// What the budget gate does with a task of a priority.
const (
	BudgetGated  = "gated"
	BudgetExempt = "exempt"
)

// DefaultPriorities are a node's when its config sets none: high, exempt from
// the budget; normal and low, gated; normal the default.
var DefaultPriorities = Priorities{Values: []Priority{{"high", BudgetExempt}, {"normal", BudgetGated}, {"low", BudgetGated}}, Default: "normal"}

// Order are the priorities' names, highest first.
func (p Priorities) Order() []string {
	out := make([]string, len(p.Values))
	for i, v := range p.Values {
		out[i] = v.Name
	}
	return out
}

// Exempt are the names of the priorities the budget gate does not hold back.
func (p Priorities) Exempt() []string {
	var out []string
	for _, v := range p.Values {
		if v.Budget == BudgetExempt {
			out = append(out, v.Name)
		}
	}
	return out
}

// Notes are what is worth the operator's attention in the priorities that
// is not an error: a default exempt from the budget, which every task an
// agent or a trigger makes without naming a priority takes.
func (p Priorities) Notes() []string {
	if slices.Contains(p.Exempt(), p.Default) {
		return []string{fmt.Sprintf("priorities: the default priority %q is exempt from the budget, so every task made without a priority, an agent's included, is dispatched whatever the budget", p.Default)}
	}
	return nil
}

// checkPriorities fills in the default priorities where none are set, and
// checks the rest: each a tag-like name, once, gated or exempt, and the
// default one of them.
func checkPriorities(path string, p *Priorities) error {
	if len(p.Values) == 0 {
		if p.Default != "" && p.Default != DefaultPriorities.Default {
			return fmt.Errorf("%s: priorities.default %q is set with no values; set the values too", path, p.Default)
		}
		*p = Priorities{Values: slices.Clone(DefaultPriorities.Values), Default: DefaultPriorities.Default}
		return nil
	}
	seen := map[string]bool{}
	for i, v := range p.Values {
		at := fmt.Sprintf("%s: priorities.values[%d]", path, i)
		switch {
		case !namePattern.MatchString(v.Name):
			return fmt.Errorf("%s: name %q must be lowercase letters, digits, '-' or '_'", at, v.Name)
		case seen[v.Name]:
			return fmt.Errorf("%s: name %q is listed twice", at, v.Name)
		case v.Budget != BudgetGated && v.Budget != BudgetExempt:
			return fmt.Errorf("%s: budget must be %s or %s", at, BudgetGated, BudgetExempt)
		}
		seen[v.Name] = true
	}
	if !seen[p.Default] {
		return fmt.Errorf("%s: priorities.default %q is not one of the values", path, p.Default)
	}
	return nil
}

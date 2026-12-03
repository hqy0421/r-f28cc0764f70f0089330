package model

import (
	"cmp"
	"fmt"
	"slices"
)

const DayLayout = "2006-01-02"

type Window struct {
	From    Day `json:"from,omitempty"`
	Through Day `json:"through,omitempty"`
}

func (w Window) Validate(label string) error {
	if w.From != "" && !w.From.Valid() {
		return Invalid("%s starts on an invalid date", label)
	}
	if w.Through != "" && !w.Through.Valid() {
		return Invalid("%s ends on an invalid date", label)
	}
	if w.From != "" && w.Through != "" && w.From > w.Through {
		return Invalid("%s has its first date after its last date", label)
	}
	return nil
}

func (w Window) Includes(day Day) bool {
	return (w.From == "" || w.From <= day) && (w.Through == "" || day <= w.Through)
}

type CaseContext struct {
	Scope string `json:"scope"`
	On    Day    `json:"on"`
	Known Day    `json:"known"`
	Filed Day    `json:"filed,omitempty"`
}

func (c CaseContext) Query(clause string) Query {
	return Query{Clause: clause, Scope: c.Scope, On: c.On, Known: c.Known, Filed: c.Filed}
}

func (c CaseContext) Validate() error {
	return c.Query("case-context").Validate()
}

func ScopeNames() []string {
	names := make([]string, 0, len(parent))
	for scope := range parent {
		names = append(names, scope)
	}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(cmp.Compare(len(Lineage(a)), len(Lineage(b))), cmp.Compare(a, b))
	})
	return names
}

type ScopeInfo struct {
	ID      string   `json:"id"`
	Parent  string   `json:"parent,omitempty"`
	Lineage []string `json:"lineage"`
}

func ScopeDirectory() []ScopeInfo {
	out := make([]ScopeInfo, 0, len(parent))
	for _, id := range ScopeNames() {
		out = append(out, ScopeInfo{ID: id, Parent: parent[id], Lineage: Lineage(id)})
	}
	return out
}

func ValidateKeys(values []string, limit int, label string) error {
	if len(values) == 0 || len(values) > limit {
		return Invalid("supply between 1 and %d %s", limit, label)
	}
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		if !Key(value) || seen[value] {
			return Invalid("invalid or repeated %s key %s", label, fmt.Sprintf("%q", value))
		}
		seen[value] = true
	}
	return nil
}

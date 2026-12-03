package model

import (
	"cmp"
	"slices"
)

type ClauseSelector struct {
	Include []string `json:"include,omitempty"`
	Exclude []string `json:"exclude,omitempty"`
}

func (s ClauseSelector) Validate() error {
	for _, group := range [][]string{s.Include, s.Exclude} {
		if len(group) > 0 {
			if err := ValidateKeys(group, 100, "clause selectors"); err != nil {
				return err
			}
		}
	}
	for _, key := range s.Include {
		if slices.Contains(s.Exclude, key) {
			return Invalid("clause %q cannot be included and excluded", key)
		}
	}
	return nil
}

func (s ClauseSelector) Accepts(clause string) bool {
	if len(s.Include) > 0 && !slices.Contains(s.Include, clause) {
		return false
	}
	return !slices.Contains(s.Exclude, clause)
}

type NamedCase struct {
	ID      string      `json:"id"`
	Label   string      `json:"label,omitempty"`
	Context CaseContext `json:"context"`
}

type CaseRegister struct {
	Cases []NamedCase `json:"cases"`
}

func (r CaseRegister) Validate(max int) error {
	keys := make([]string, 0, len(r.Cases))
	for _, item := range r.Cases {
		keys = append(keys, item.ID)
		if len(item.Label) > 200 {
			return Invalid("case %q has a label over 200 bytes", item.ID)
		}
		if err := item.Context.Validate(); err != nil {
			return Invalid("case %q: %v", item.ID, err)
		}
	}
	return ValidateKeys(keys, max, "cases")
}

func SortCases(cases []NamedCase) []NamedCase {
	out := slices.Clone(cases)
	slices.SortStableFunc(out, func(a, b NamedCase) int {
		return cmp.Or(cmp.Compare(a.Context.On, b.Context.On), cmp.Compare(a.Context.Scope, b.Context.Scope),
			cmp.Compare(a.ID, b.ID))
	})
	return out
}

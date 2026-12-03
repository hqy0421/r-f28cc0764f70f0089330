package reports

import (
	"cmp"
	"slices"

	"clausechronicle/internal/ledger"
	"clausechronicle/internal/model"
	"clausechronicle/internal/resolve"
)

type ReferenceRegisterRequest struct {
	Context model.CaseContext    `json:"context"`
	Clauses model.ClauseSelector `json:"clauses,omitempty"`
	Target  string               `json:"target,omitempty"`
	Limit   int                  `json:"limit,omitempty"`
	After   string               `json:"after,omitempty"`
}

type ReferenceRow struct {
	From          string            `json:"from"`
	FromVersion   string            `json:"from_version"`
	FromNotice    *resolve.Evidence `json:"from_notice"`
	Target        string            `json:"target"`
	Available     bool              `json:"available"`
	TargetVersion string            `json:"target_version,omitempty"`
	TargetNotice  *resolve.Evidence `json:"target_notice,omitempty"`
	Erratum       *resolve.Evidence `json:"erratum,omitempty"`
	Relation      string            `json:"relation"`
}

type ReferenceRegister struct {
	Sequence    uint64            `json:"sequence"`
	Context     model.CaseContext `json:"context"`
	Matched     int               `json:"matched"`
	Unavailable int               `json:"unavailable"`
	Rows        []ReferenceRow    `json:"rows"`
	NextAfter   string            `json:"next_after,omitempty"`
}

func BuildReferenceRegister(s ledger.Snapshot, request ReferenceRegisterRequest) (ReferenceRegister, error) {
	if err := request.Context.Validate(); err != nil {
		return ReferenceRegister{}, err
	}
	if err := request.Clauses.Validate(); err != nil {
		return ReferenceRegister{}, err
	}
	if request.Target != "" && !model.Key(request.Target) {
		return ReferenceRegister{}, model.Invalid("invalid target clause")
	}
	if request.After != "" && !model.Key(request.After) {
		return ReferenceRegister{}, model.Invalid("invalid source-clause cursor")
	}
	if request.Limit < 0 || request.Limit > 100 {
		return ReferenceRegister{}, model.Invalid("limit cannot exceed 100")
	}
	max := request.Limit
	if max == 0 {
		max = 25
	}
	out := ReferenceRegister{
		Sequence: s.Sequence, Context: request.Context, Rows: []ReferenceRow{},
	}
	selected := resolve.CandidateClauses(s, request.Context)
	if len(selected) > 2000 {
		return ReferenceRegister{}, model.Invalid("register covers at most 2000 potentially applicable clauses")
	}
	cache := make(map[string]resolve.Result)
	fetch := func(clause string) (resolve.Result, error) {
		if row, exists := cache[clause]; exists {
			return row, nil
		}
		row, err := resolve.Find(s, request.Context.Query(clause))
		if err == nil {
			cache[clause] = row
		}
		return row, err
	}
	included := 0
	last := ""
	for _, clause := range selected {
		if clause <= request.After || !request.Clauses.Accepts(clause) {
			continue
		}
		source, err := fetch(clause)
		if err != nil {
			return ReferenceRegister{}, err
		}
		if !source.Found || len(source.References) == 0 {
			continue
		}
		references := slices.Clone(source.References)
		if request.Target != "" {
			if !slices.Contains(references, request.Target) {
				continue
			}
			references = []string{request.Target}
		}
		if included == max {
			out.NextAfter = last
			break
		}
		included++
		last = clause
		slices.Sort(references)
		for _, target := range references {
			child, err := fetch(target)
			if err != nil {
				return ReferenceRegister{}, err
			}
			out.Rows = append(out.Rows, referenceRow(source, child))
			out.Matched++
			if !child.Found {
				out.Unavailable++
			}
		}
	}
	return out, nil
}

func referenceRow(from, to resolve.Result) ReferenceRow {
	relation := "same-scope"
	switch {
	case !to.Found:
		relation = "unavailable"
	case from.Clause == to.Clause:
		relation = "self-reference"
	case from.Scope != to.Scope:
		relation = "cross-scope"
	}
	return ReferenceRow{
		From: from.Clause, FromVersion: from.Version, FromNotice: from.Source,
		Target: to.Clause, Available: to.Found, TargetVersion: to.Version,
		TargetNotice: to.Source, Erratum: to.Correction, Relation: relation,
	}
}

type TargetFrequency struct {
	Clause      string `json:"clause"`
	References  int    `json:"references"`
	Unavailable int    `json:"unavailable"`
}

func ReferenceFrequencies(register ReferenceRegister) []TargetFrequency {
	counts := map[string]TargetFrequency{}
	for _, row := range register.Rows {
		stats := counts[row.Target]
		stats.Clause = row.Target
		stats.References++
		if !row.Available {
			stats.Unavailable++
		}
		counts[row.Target] = stats
	}
	out := make([]TargetFrequency, 0, len(counts))
	for _, row := range counts {
		out = append(out, row)
	}
	slices.SortFunc(out, func(a, b TargetFrequency) int {
		return cmp.Or(cmp.Compare(b.References, a.References), cmp.Compare(a.Clause, b.Clause))
	})
	return out
}

package reports

import (
	"cmp"
	"slices"

	"clausechronicle/internal/ledger"
	"clausechronicle/internal/model"
	"clausechronicle/internal/resolve"
)

type CasePlan struct {
	Chronological bool               `json:"chronological,omitempty"`
	Register      model.CaseRegister `json:"register"`
	Clauses       []string           `json:"clauses"`
	Explain       bool               `json:"explain,omitempty"`
}

type CaseReview struct {
	ID       string                `json:"id"`
	Label    string                `json:"label,omitempty"`
	Context  model.CaseContext     `json:"context"`
	Findings []resolve.Result      `json:"findings"`
	Notes    []resolve.Explanation `json:"notes,omitempty"`
}

type ClauseTotal struct {
	Clause      string `json:"clause"`
	Available   int    `json:"available"`
	Unavailable int    `json:"unavailable"`
	Corrected   int    `json:"corrected"`
	Retained    int    `json:"retained"`
}

type RegisterReview struct {
	Sequence uint64        `json:"sequence"`
	Cases    []CaseReview  `json:"cases"`
	Totals   []ClauseTotal `json:"totals"`
}

func ReviewCases(s ledger.Snapshot, input CasePlan) (RegisterReview, error) {
	if err := input.Register.Validate(100); err != nil {
		return RegisterReview{}, err
	}
	if err := model.ValidateKeys(input.Clauses, 40, "clauses"); err != nil {
		return RegisterReview{}, err
	}
	pairs := len(input.Register.Cases) * len(input.Clauses)
	if pairs > 1000 || input.Explain && pairs > 100 {
		return RegisterReview{}, model.Invalid("case register exceeds the comparison limit")
	}
	out := RegisterReview{
		Sequence: s.Sequence,
		Cases:    make([]CaseReview, 0, len(input.Register.Cases)),
		Totals:   make([]ClauseTotal, 0, len(input.Clauses)),
	}
	for _, clause := range input.Clauses {
		out.Totals = append(out.Totals, ClauseTotal{Clause: clause})
	}
	cases := input.Register.Cases
	if input.Chronological {
		cases = model.SortCases(cases)
	}
	for _, item := range cases {
		row := CaseReview{ID: item.ID, Label: item.Label, Context: item.Context, Findings: []resolve.Result{}}
		for i, clause := range input.Clauses {
			query := item.Context.Query(clause)
			answer, explanation, err := caseFinding(s, query, input.Explain)
			if err != nil {
				return RegisterReview{}, err
			}
			row.Findings = append(row.Findings, answer)
			if explanation != nil {
				row.Notes = append(row.Notes, *explanation)
			}
			addTotal(&out.Totals[i], answer)
		}
		out.Cases = append(out.Cases, row)
	}
	return out, nil
}

func caseFinding(s ledger.Snapshot, q model.Query, explain bool) (resolve.Result, *resolve.Explanation, error) {
	if explain {
		decision, err := resolve.Explain(s, q)
		return decision.Result, &decision, err
	}
	decision, err := resolve.Find(s, q)
	return decision, nil, err
}

func addTotal(total *ClauseTotal, answer resolve.Result) {
	if !answer.Found {
		total.Unavailable++
		return
	}
	total.Available++
	if answer.Correction != nil {
		total.Corrected++
	}
	if len(answer.RetainedAgainst) != 0 {
		total.Retained++
	}
}

type RegisterChange struct {
	Case       string     `json:"case"`
	Clause     string     `json:"clause"`
	Comparison Comparison `json:"comparison"`
}

type RegisterComparison struct {
	BeforeSequence uint64           `json:"before_sequence"`
	AfterSequence  uint64           `json:"after_sequence"`
	Evaluated      int              `json:"evaluated"`
	Changes        []RegisterChange `json:"changes"`
}

func CompareRegister(s ledger.Snapshot, before, after uint64, input CasePlan) (RegisterComparison, error) {
	if before > after {
		return RegisterComparison{}, model.Invalid("before cannot follow after")
	}
	base, err := s.Prefix(before)
	if err != nil {
		return RegisterComparison{}, err
	}
	current, err := s.Prefix(after)
	if err != nil {
		return RegisterComparison{}, err
	}
	input.Explain = false
	left, err := ReviewCases(base, input)
	if err != nil {
		return RegisterComparison{}, err
	}
	right, err := ReviewCases(current, input)
	if err != nil {
		return RegisterComparison{}, err
	}
	out := RegisterComparison{BeforeSequence: before, AfterSequence: after, Changes: []RegisterChange{}}
	for i, a := range left.Cases {
		for j, b := range right.Cases[i].Findings {
			out.Evaluated++
			change := comparison(after, a.Findings[j], b)
			if len(change.Changes) != 0 {
				out.Changes = append(out.Changes, RegisterChange{a.ID, b.Clause, change})
			}
		}
	}
	slices.SortStableFunc(out.Changes, func(a, b RegisterChange) int {
		return cmp.Or(cmp.Compare(a.Case, b.Case), cmp.Compare(a.Clause, b.Clause))
	})
	return out, nil
}

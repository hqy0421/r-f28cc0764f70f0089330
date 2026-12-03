package resolve

import (
	"cmp"
	"slices"
	"strings"

	"clausechronicle/internal/ledger"
	"clausechronicle/internal/model"
)

type SearchRequest struct {
	Context    model.CaseContext    `json:"context"`
	Clauses    model.ClauseSelector `json:"clauses,omitempty"`
	Terms      string               `json:"terms,omitempty"`
	WithSource bool                 `json:"with_source,omitempty"`
	Limit      int                  `json:"limit,omitempty"`
	After      string               `json:"after,omitempty"`
}

type SearchResponse struct {
	Sequence  uint64   `json:"sequence"`
	Examined  int      `json:"examined"`
	Results   []Result `json:"results"`
	NextAfter string   `json:"next_after,omitempty"`
}

func CandidateClauses(s ledger.Snapshot, context model.CaseContext) []string {
	scopes := model.Lineage(context.Scope)
	found := map[string]bool{}
	for _, entry := range s.Entries {
		if entry.Notice.Published > context.Known {
			continue
		}
		for _, version := range entry.Notice.Versions {
			if version.TakesEffect <= context.On && slices.Contains(scopes, version.Scope) {
				found[version.Clause] = true
			}
		}
	}
	clauses := make([]string, 0, len(found))
	for key := range found {
		clauses = append(clauses, key)
	}
	slices.Sort(clauses)
	return clauses
}

func Search(s ledger.Snapshot, input SearchRequest) (SearchResponse, error) {
	if err := input.Context.Validate(); err != nil {
		return SearchResponse{}, err
	}
	if err := input.Clauses.Validate(); err != nil {
		return SearchResponse{}, err
	}
	if input.Limit < 0 || input.Limit > 100 {
		return SearchResponse{}, model.Invalid("search limit cannot exceed 100")
	}
	if input.After != "" && !model.Key(input.After) {
		return SearchResponse{}, model.Invalid("invalid search cursor")
	}
	terms := strings.Fields(strings.ToLower(input.Terms))
	if len(terms) > 20 || len(input.Terms) > 512 {
		return SearchResponse{}, model.Invalid("search expects at most 20 words and 512 bytes")
	}
	limit := input.Limit
	if limit == 0 {
		limit = 25
	}
	out := SearchResponse{Sequence: s.Sequence, Results: make([]Result, 0, limit)}
	for _, key := range CandidateClauses(s, input.Context) {
		if key <= input.After || !input.Clauses.Accepts(key) {
			continue
		}
		out.Examined++
		result, err := Find(s, input.Context.Query(key))
		if err != nil {
			return SearchResponse{}, err
		}
		if !result.Found || !matches(result, terms, input.WithSource) {
			continue
		}
		if len(out.Results) == limit {
			out.NextAfter = out.Results[limit-1].Clause
			break
		}
		out.Results = append(out.Results, result)
	}
	return out, nil
}

func matches(row Result, words []string, includeSources bool) bool {
	parts := []string{row.Clause, row.Scope, row.Text}
	if includeSources && row.Source != nil {
		parts = append(parts, row.Source.Notice)
	}
	if includeSources && row.Correction != nil {
		parts = append(parts, row.Correction.Notice)
	}
	search := strings.ToLower(strings.Join(parts, " "))
	for _, word := range words {
		if !strings.Contains(search, word) {
			return false
		}
	}
	return true
}

type ScopedResult struct {
	Scope string `json:"scope"`
	View  Result `json:"view"`
}

func ScopeResults(s ledger.Snapshot, context model.CaseContext, clause string, scopes []string) ([]ScopedResult, error) {
	if err := model.ValidateKeys(scopes, 30, "scopes"); err != nil {
		return nil, err
	}
	result := make([]ScopedResult, 0, len(scopes))
	for _, scope := range scopes {
		q := context.Query(clause)
		q.Scope = scope
		row, err := Find(s, q)
		if err != nil {
			return nil, err
		}
		result = append(result, ScopedResult{scope, row})
	}
	slices.SortFunc(result, func(a, b ScopedResult) int { return cmp.Compare(a.Scope, b.Scope) })
	return result, nil
}

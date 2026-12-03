package reports

import (
	"reflect"
	"slices"

	"clausechronicle/internal/ledger"
	"clausechronicle/internal/model"
	"clausechronicle/internal/resolve"
)

type Comparison struct {
	Sequence uint64         `json:"sequence"`
	Before   resolve.Result `json:"before"`
	After    resolve.Result `json:"after"`
	Changes  []string       `json:"changes"`
}

func Compare(snapshot ledger.Snapshot, before, after model.Query) (Comparison, error) {
	if before.Clause != after.Clause {
		return Comparison{}, model.Invalid("compare requires the same clause in both queries")
	}
	left, err := resolve.Find(snapshot, before)
	if err != nil {
		return Comparison{}, err
	}
	right, err := resolve.Find(snapshot, after)
	if err != nil {
		return Comparison{}, err
	}
	return comparison(snapshot.Sequence, left, right), nil
}

func comparison(sequence uint64, a, b resolve.Result) Comparison {
	c := Comparison{Sequence: sequence, Before: a, After: b, Changes: []string{}}
	if a.Found != b.Found {
		c.Changes = append(c.Changes, "availability")
	}
	if a.Version != b.Version {
		c.Changes = append(c.Changes, "version")
	}
	if a.Text != b.Text {
		c.Changes = append(c.Changes, "text")
	}
	if !slices.Equal(a.References, b.References) {
		c.Changes = append(c.Changes, "references")
	}
	if !reflect.DeepEqual(a.Source, b.Source) || !reflect.DeepEqual(a.Correction, b.Correction) {
		c.Changes = append(c.Changes, "evidence")
	}
	if !slices.Equal(a.RetainedAgainst, b.RetainedAgainst) {
		c.Changes = append(c.Changes, "transition")
	}
	return c
}

type Impact struct {
	Notice   string       `json:"notice"`
	Sequence uint64       `json:"sequence"`
	Cases    []Comparison `json:"cases"`
}

// CorrectionImpact isolates the selected publication by evaluating its adjacent
// ledger prefixes using the same case facts and knowledge deadline. A case with
// an empty change list is reported as well, so reviewers can see which matters
// the gazette leaves untouched.
func CorrectionImpact(snapshot ledger.Snapshot, notice string, cases []model.Query) (Impact, error) {
	return publicationImpact(snapshot, notice, cases, true)
}

// RetractionImpact isolates a withdrawal notice the same way, showing which
// cases fall back to an earlier erratum or the original text and which do not
// change at all.
func RetractionImpact(snapshot ledger.Snapshot, notice string, cases []model.Query) (Impact, error) {
	return publicationImpact(snapshot, notice, cases, false)
}

func publicationImpact(snapshot ledger.Snapshot, notice string, cases []model.Query, correction bool) (Impact, error) {
	if len(cases) < 1 || len(cases) > 100 {
		return Impact{}, model.Invalid("supply between 1 and 100 cases")
	}
	for _, e := range snapshot.Entries {
		if e.Notice.ID != notice {
			continue
		}
		if (correction && len(e.Notice.Corrections) == 0) ||
			(!correction && len(e.Notice.Retractions) == 0) {
			continue
		}
		before, err := snapshot.Prefix(e.Sequence - 1)
		if err != nil {
			return Impact{}, err
		}
		after, err := snapshot.Prefix(e.Sequence)
		if err != nil {
			return Impact{}, err
		}
		result := Impact{Notice: notice, Sequence: e.Sequence, Cases: make([]Comparison, 0, len(cases))}
		for _, q := range cases {
			left, err := resolve.Find(before, q)
			if err != nil {
				return Impact{}, err
			}
			right, err := resolve.Find(after, q)
			if err != nil {
				return Impact{}, err
			}
			result.Cases = append(result.Cases, comparison(e.Sequence, left, right))
		}
		return result, nil
	}
	if correction {
		return Impact{}, model.Invalid("unknown correction notice %q", notice)
	}
	return Impact{}, model.Invalid("unknown retraction notice %q", notice)
}

type Edge struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Status string `json:"status"`
}

type Export struct {
	Sequence uint64           `json:"sequence"`
	Context  model.Query      `json:"context"`
	Roots    []string         `json:"roots"`
	Nodes    []resolve.Result `json:"nodes"`
	Edges    []Edge           `json:"edges"`
}

func Snapshot(snapshot ledger.Snapshot, q model.Query, roots []string) (Export, error) {
	if len(roots) < 1 || len(roots) > 100 {
		return Export{}, model.Invalid("supply between 1 and 100 root clauses")
	}
	seenRoots := make(map[string]bool)
	for _, root := range roots {
		if !model.Key(root) || seenRoots[root] {
			return Export{}, model.Invalid("invalid or repeated root %q", root)
		}
		seenRoots[root] = true
	}
	q.Clause = ""
	result := Export{
		Sequence: snapshot.Sequence, Context: q, Roots: slices.Clone(roots),
		Nodes: []resolve.Result{}, Edges: []Edge{},
	}
	nodeIndex := make(map[string]int)
	open := make(map[string]bool)
	var visit func(string) (resolve.Result, error)
	visit = func(clause string) (resolve.Result, error) {
		if i, ok := nodeIndex[clause]; ok {
			return result.Nodes[i], nil
		}
		query := q
		query.Clause = clause
		node, err := resolve.Find(snapshot, query)
		if err != nil {
			return resolve.Result{}, err
		}
		nodeIndex[clause] = len(result.Nodes)
		result.Nodes = append(result.Nodes, node)
		open[clause] = true
		for _, ref := range node.References {
			i := len(result.Edges)
			result.Edges = append(result.Edges, Edge{From: clause, To: ref, Status: "resolved"})
			if open[ref] {
				result.Edges[i].Status = "cycle"
				continue
			}
			child, err := visit(ref)
			if err != nil {
				return resolve.Result{}, err
			}
			if !child.Found {
				result.Edges[i].Status = "unavailable"
			}
		}
		delete(open, clause)
		return node, nil
	}
	for _, root := range roots {
		if _, err := visit(root); err != nil {
			return Export{}, err
		}
	}
	return result, nil
}

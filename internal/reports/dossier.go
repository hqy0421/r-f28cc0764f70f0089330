package reports

import (
	"cmp"
	"slices"

	"clausechronicle/internal/ledger"
	"clausechronicle/internal/model"
	"clausechronicle/internal/resolve"
)

type DossierRequest struct {
	Case    model.NamedCase `json:"case"`
	Roots   []string        `json:"roots"`
	Trace   bool            `json:"trace,omitempty"`
	Extract bool            `json:"extract,omitempty"`
}

type NoticeEvidence struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Published   model.Day `json:"published"`
	Sequence    uint64    `json:"sequence"`
	Versions    []string  `json:"versions"`
	Corrections []string  `json:"corrections"`
}

type EvidenceChain struct {
	Root   string   `json:"root"`
	Clause string   `json:"clause"`
	Steps  []string `json:"steps"`
	Status string   `json:"status"`
}

type Dossier struct {
	Sequence  uint64                `json:"sequence"`
	Case      model.NamedCase       `json:"case"`
	Findings  Export                `json:"findings"`
	Notices   []NoticeEvidence      `json:"notices"`
	Chains    []EvidenceChain       `json:"chains,omitempty"`
	Reasoning []resolve.Explanation `json:"reasoning,omitempty"`
}

type entryUse struct {
	versions    map[string]bool
	corrections map[string]bool
}

func BuildDossier(snapshot ledger.Snapshot, request DossierRequest) (Dossier, error) {
	if err := (model.CaseRegister{Cases: []model.NamedCase{request.Case}}).Validate(1); err != nil {
		return Dossier{}, err
	}
	if err := model.ValidateKeys(request.Roots, 50, "dossier root clauses"); err != nil {
		return Dossier{}, err
	}
	context := request.Case.Context.Query("")
	export, err := Snapshot(snapshot, context, request.Roots)
	if err != nil {
		return Dossier{}, err
	}
	out := Dossier{
		Sequence: snapshot.Sequence, Case: request.Case, Findings: export, Notices: []NoticeEvidence{},
	}
	if request.Trace {
		out.Chains = dossierChains(export)
	}
	if request.Extract {
		if len(export.Nodes) > 100 {
			return Dossier{}, model.Invalid("explanation can cover at most 100 reached clauses")
		}
		for _, node := range export.Nodes {
			row, err := resolve.Explain(snapshot, request.Case.Context.Query(node.Clause))
			if err != nil {
				return Dossier{}, err
			}
			out.Reasoning = append(out.Reasoning, row)
		}
	}
	out.Notices = usedNotices(snapshot, export.Nodes)
	return out, nil
}

func usedNotices(snapshot ledger.Snapshot, results []resolve.Result) []NoticeEvidence {
	needed := map[string]entryUse{}
	record := func(evidence *resolve.Evidence, version string, correction bool) {
		if evidence == nil {
			return
		}
		row, exists := needed[evidence.Notice]
		if !exists {
			row = entryUse{map[string]bool{}, map[string]bool{}}
			needed[evidence.Notice] = row
		}
		if correction {
			row.corrections[version] = true
		} else {
			row.versions[version] = true
		}
	}
	for _, result := range results {
		record(result.Source, result.Version, false)
		record(result.Correction, result.Version, true)
	}
	catalog := ledger.Catalog(snapshot)
	out := make([]NoticeEvidence, 0, len(needed))
	for id, use := range needed {
		entry, found := catalog.Notice(id)
		if !found {
			continue
		}
		row := NoticeEvidence{
			ID: id, Title: entry.Notice.Title, Published: entry.Notice.Published, Sequence: entry.Sequence,
			Versions: []string{}, Corrections: []string{},
		}
		for version := range use.versions {
			row.Versions = append(row.Versions, version)
		}
		for target := range use.corrections {
			row.Corrections = append(row.Corrections, target)
		}
		slices.Sort(row.Versions)
		slices.Sort(row.Corrections)
		out = append(out, row)
	}
	slices.SortFunc(out, func(a, b NoticeEvidence) int { return cmp.Compare(a.Sequence, b.Sequence) })
	return out
}

func dossierChains(exp Export) []EvidenceChain {
	links := make(map[string][]Edge)
	found := make(map[string]bool, len(exp.Nodes))
	for _, node := range exp.Nodes {
		found[node.Clause] = node.Found
	}
	for _, edge := range exp.Edges {
		links[edge.From] = append(links[edge.From], edge)
	}
	out := []EvidenceChain{}
	for _, root := range exp.Roots {
		type step struct {
			last string
			path []string
		}
		pending := []step{{last: root, path: []string{root}}}
		seen := map[string]bool{root: true}
		for i := 0; i < len(pending); i++ {
			cur := pending[i]
			status := "resolved"
			if !found[cur.last] {
				status = "unavailable"
			}
			out = append(out, EvidenceChain{Root: root, Clause: cur.last, Steps: cur.path, Status: status})
			for _, link := range links[cur.last] {
				if seen[link.To] {
					continue
				}
				seen[link.To] = true
				path := append(slices.Clone(cur.path), link.To)
				pending = append(pending, step{last: link.To, path: path})
			}
		}
	}
	return out
}

type DossierBreakdown struct {
	ResolvedRoots    []string `json:"resolved_roots"`
	UnavailableRoots []string `json:"unavailable_roots"`
	CyclicEdges      int      `json:"cyclic_edges"`
	UnavailableEdges int      `json:"unavailable_edges"`
	TotalNotices     int      `json:"total_notices"`
	CorrectedClauses int      `json:"corrected_clauses"`
}

func Breakdown(dossier Dossier) DossierBreakdown {
	found := make(map[string]bool)
	out := DossierBreakdown{ResolvedRoots: []string{}, UnavailableRoots: []string{}, TotalNotices: len(dossier.Notices)}
	for _, item := range dossier.Findings.Nodes {
		found[item.Clause] = item.Found
		if item.Correction != nil {
			out.CorrectedClauses++
		}
	}
	for _, root := range dossier.Findings.Roots {
		if found[root] {
			out.ResolvedRoots = append(out.ResolvedRoots, root)
		} else {
			out.UnavailableRoots = append(out.UnavailableRoots, root)
		}
	}
	for _, edge := range dossier.Findings.Edges {
		switch edge.Status {
		case "cycle":
			out.CyclicEdges++
		case "unavailable":
			out.UnavailableEdges++
		}
	}
	return out
}

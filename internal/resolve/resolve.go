package resolve

import (
	"slices"

	"clausechronicle/internal/ledger"
	"clausechronicle/internal/model"
)

type Evidence struct {
	Notice    string    `json:"notice"`
	Published model.Day `json:"published"`
	Sequence  uint64    `json:"sequence"`
}

type Result struct {
	Clause          string    `json:"clause"`
	Found           bool      `json:"found"`
	Version         string    `json:"version,omitempty"`
	Scope           string    `json:"scope,omitempty"`
	Text            string    `json:"text,omitempty"`
	References      []string  `json:"references,omitempty"`
	Source          *Evidence `json:"source,omitempty"`
	Correction      *Evidence `json:"correction,omitempty"`
	RetainedAgainst []string  `json:"retained_against,omitempty"`
}

type publishedVersion struct {
	version model.Version
	source  Evidence
}

func Find(snapshot ledger.Snapshot, q model.Query) (Result, error) {
	if err := q.Validate(); err != nil {
		return Result{}, err
	}
	lineage := model.Lineage(q.Scope)
	visible := make(map[string]publishedVersion)
	var eligible, transitions []publishedVersion
	for _, entry := range snapshot.Entries {
		n := entry.Notice
		if n.Published > q.Known {
			continue
		}
		for _, version := range n.Versions {
			if version.Clause != q.Clause || !slices.Contains(lineage, version.Scope) || version.TakesEffect > q.On {
				continue
			}
			record := publishedVersion{version, evidence(entry)}
			visible[version.ID] = record
			if rule := version.Transition; rule != nil && q.Filed != "" && q.Filed < rule.FiledBefore && q.On < rule.RetainUntil {
				transitions = append(transitions, record)
			} else {
				eligible = append(eligible, record)
			}
		}
	}
	suppressed := make(map[string]bool)
	for _, record := range eligible {
		for id := record.version.Replaces; id != "" && !suppressed[id]; id = visible[id].version.Replaces {
			suppressed[id] = true
		}
	}
	var winner *publishedVersion
	for i := range eligible {
		record := &eligible[i]
		v := record.version
		if suppressed[v.ID] || (v.EndsBefore != "" && v.EndsBefore <= q.On) {
			continue
		}
		if winner == nil || preferred(*record, *winner, lineage) {
			winner = record
		}
	}

	result := Result{Clause: q.Clause}
	if winner == nil {
		return result, nil
	}
	v := winner.version
	result.Found = true
	result.Version = v.ID
	result.Scope = v.Scope
	result.Text = v.Text
	result.References = slices.Clone(v.References)
	result.Source = &winner.source
	for _, retained := range transitions {
		if retained.version.Replaces == v.ID {
			result.RetainedAgainst = append(result.RetainedAgainst, retained.version.ID)
		}
	}
	slices.Sort(result.RetainedAgainst)
	applyCorrection(snapshot, q, &result)
	return result, nil
}

func preferred(a, b publishedVersion, lineage []string) bool {
	left, right := slices.Index(lineage, a.version.Scope), slices.Index(lineage, b.version.Scope)
	if left != right {
		return left < right
	}
	if a.version.TakesEffect != b.version.TakesEffect {
		return a.version.TakesEffect > b.version.TakesEffect
	}
	if a.source.Published != b.source.Published {
		return a.source.Published > b.source.Published
	}
	if a.source.Sequence != b.source.Sequence {
		return a.source.Sequence > b.source.Sequence
	}
	return a.version.ID < b.version.ID
}

func evidence(entry model.Entry) Evidence {
	return Evidence{Notice: entry.Notice.ID, Published: entry.Notice.Published, Sequence: entry.Sequence}
}

func applyCorrection(snapshot ledger.Snapshot, q model.Query, result *Result) {
	// Withdrawals are matched by the correction's full identity so that a
	// retraction can never silence a sibling erratum carried in the same
	// gazette, nor an independent correction of another version.
	withdrawn := make(map[ledger.RetractionKey]bool)
	for _, entry := range snapshot.Entries {
		if entry.Notice.Published > q.Known {
			continue
		}
		for _, retraction := range entry.Notice.Retractions {
			withdrawn[ledger.RetractionKey{
				Notice: retraction.Notice, Target: retraction.Target, Source: retraction.Source,
			}] = true
		}
	}
	for _, entry := range snapshot.Entries {
		if entry.Notice.Published > q.Known {
			continue
		}
		for _, correction := range entry.Notice.Corrections {
			if correction.Target != result.Version || correction.AppliesOn > q.On {
				continue
			}
			if withdrawn[ledger.RetractionKey{
				Notice: entry.Notice.ID, Target: correction.Target, Source: correction.Source,
			}] {
				continue
			}
			if current := result.Correction; current != nil && entry.Notice.Published < current.Published {
				continue
			}
			e := evidence(entry)
			result.Correction = &e
			result.Text = correction.Text
		}
	}
}

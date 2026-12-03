package resolve

import (
	"cmp"
	"slices"

	"clausechronicle/internal/ledger"
	"clausechronicle/internal/model"
)

type SourceDecision struct {
	Version      string    `json:"version"`
	Scope        string    `json:"scope"`
	TakesEffect  model.Day `json:"takes_effect"`
	EndsBefore   model.Day `json:"ends_before,omitempty"`
	Replaces     string    `json:"replaces,omitempty"`
	PublicSource Evidence  `json:"source"`
	Decision     string    `json:"decision"`
}

type CorrectionDecision struct {
	Notice    string    `json:"notice"`
	Version   string    `json:"version"`
	AppliesOn model.Day `json:"applies_on"`
	Published model.Day `json:"published"`
	Sequence  uint64    `json:"sequence"`
	Decision  string    `json:"decision"`
	// Retracted cites the withdrawal that hides this erratum as of the
	// query's public-knowledge deadline; absent means it is still in force.
	Retracted *Evidence `json:"retracted,omitempty"`
}

type Explanation struct {
	Sequence    uint64               `json:"sequence"`
	Query       model.Query          `json:"query"`
	Lineage     []string             `json:"lineage"`
	Result      Result               `json:"result"`
	Versions    []SourceDecision     `json:"versions"`
	Corrections []CorrectionDecision `json:"corrections"`
}

func Explain(s ledger.Snapshot, query model.Query) (Explanation, error) {
	chosen, err := Find(s, query)
	if err != nil {
		return Explanation{}, err
	}
	out := Explanation{
		Sequence: s.Sequence, Query: query, Lineage: model.Lineage(query.Scope), Result: chosen,
		Versions: []SourceDecision{}, Corrections: []CorrectionDecision{},
	}
	catalog := ledger.Catalog(s)
	versions := catalog.VersionsFor(query.Clause)
	versionsByID := make(map[string]ledger.VersionLocation, len(versions))
	for _, version := range versions {
		versionsByID[version.Version.ID] = version
	}
	suppressed := suppressedVersions(versions, versionsByID, out.Lineage, query)
	for _, item := range versions {
		// A case viewer may explain only documents that were public by its deadline.
		if item.Published > query.Known {
			continue
		}
		v := item.Version
		reason := explainVersion(item, chosen, out.Lineage, suppressed, query)
		out.Versions = append(out.Versions, SourceDecision{
			Version: v.ID, Scope: v.Scope, TakesEffect: v.TakesEffect, EndsBefore: v.EndsBefore,
			Replaces: v.Replaces, PublicSource: Evidence{item.Notice, item.Published, item.Sequence},
			Decision: reason,
		})
		if !slices.Contains(out.Lineage, v.Scope) {
			continue
		}
		for _, correction := range catalog.Corrections(v.ID) {
			if correction.Published > query.Known {
				continue
			}
			decision := explainCorrection(correction, chosen, query)
			if retraction, ok := catalog.Retracted(correction); ok && retraction.Published <= query.Known {
				evidence := Evidence{retraction.Notice, retraction.Published, retraction.Sequence}
				decision.Retracted = &evidence
				if decision.Decision == "not-selected" {
					decision.Decision = "retracted"
				}
			}
			out.Corrections = append(out.Corrections, decision)
		}
	}
	slices.SortFunc(out.Corrections, func(a, b CorrectionDecision) int {
		return cmp.Or(cmp.Compare(a.Sequence, b.Sequence), cmp.Compare(a.Version, b.Version))
	})
	return out, nil
}

func receivedTransition(v model.Version, query model.Query) bool {
	rule := v.Transition
	return rule != nil && query.Filed != "" && query.Filed < rule.FiledBefore && query.On < rule.RetainUntil
}

func suppressedVersions(versions []ledger.VersionLocation, byID map[string]ledger.VersionLocation,
	lineage []string, query model.Query) map[string]bool {
	out := make(map[string]bool)
	for _, item := range versions {
		v := item.Version
		if item.Published > query.Known || v.TakesEffect > query.On ||
			!slices.Contains(lineage, v.Scope) || receivedTransition(v, query) {
			continue
		}
		for id := v.Replaces; id != "" && !out[id]; id = byID[id].Version.Replaces {
			out[id] = true
		}
	}
	return out
}

func explainVersion(row ledger.VersionLocation, chosen Result, lineage []string,
	suppressed map[string]bool, q model.Query) string {
	version := row.Version
	switch {
	case chosen.Version == version.ID:
		return "selected"
	case !slices.Contains(lineage, version.Scope):
		return "outside-case-scope"
	case version.TakesEffect > q.On:
		return "before-effective-date"
	case receivedTransition(version, q):
		return "transition-keeps-predecessor"
	case suppressed[version.ID]:
		return "replaced"
	case version.EndsBefore != "" && version.EndsBefore <= q.On:
		return "sunset"
	default:
		return "lower-precedence"
	}
}

func explainCorrection(row ledger.CorrectionLocation, chosen Result, q model.Query) CorrectionDecision {
	correction := row.Correction
	reason := "not-selected"
	switch {
	case chosen.Version != correction.Target:
		reason = "version-not-selected"
	case correction.AppliesOn > q.On:
		reason = "before-correction-start"
	case chosen.Correction != nil && chosen.Correction.Sequence == row.Sequence:
		reason = "selected"
	}
	return CorrectionDecision{
		Notice: row.Notice, Version: correction.Target, AppliesOn: correction.AppliesOn,
		Published: row.Published, Sequence: row.Sequence, Decision: reason,
	}
}

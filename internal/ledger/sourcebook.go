package ledger

import (
	"cmp"
	"slices"

	"clausechronicle/internal/model"
)

type SourceBreakdown struct {
	Sequence     uint64               `json:"sequence"`
	Notice       model.Entry          `json:"entry"`
	Predecessors []VersionLocation    `json:"predecessors"`
	Successors   []VersionLocation    `json:"successors"`
	Errata       []CorrectionLocation `json:"errata"`
	Retractions  []RetractionLocation `json:"retractions"`
	CitedSources []VersionLocation    `json:"cited_sources"`
}

func (c GazetteCatalog) Sourcebook(id string, by model.Day) (SourceBreakdown, bool, error) {
	if !model.Key(id) {
		return SourceBreakdown{}, false, model.Invalid("invalid notice identity")
	}
	if by != "" && !by.Valid() {
		return SourceBreakdown{}, false, model.Invalid("invalid public knowledge date")
	}
	entry, ok := c.Notice(id)
	if !ok || by != "" && entry.Notice.Published > by {
		return SourceBreakdown{}, false, nil
	}
	out := SourceBreakdown{
		Sequence: c.sequence, Notice: entry,
		Predecessors: []VersionLocation{}, Successors: []VersionLocation{},
		Errata: []CorrectionLocation{}, Retractions: []RetractionLocation{}, CitedSources: []VersionLocation{},
	}
	authored := map[string]bool{}
	prior := map[string]VersionLocation{}
	cited := map[string]VersionLocation{}
	for _, version := range entry.Notice.Versions {
		authored[version.ID] = true
		if previous, ok := c.Version(version.Replaces); ok && publishedBy(previous.Published, by) {
			prior[previous.Version.ID] = previous
		}
		for _, erratum := range c.Corrections(version.ID) {
			if publishedBy(erratum.Published, by) {
				out.Errata = append(out.Errata, erratum)
			}
		}
	}
	for _, correction := range entry.Notice.Corrections {
		if source, ok := c.Version(correction.Target); ok && publishedBy(source.Published, by) {
			cited[source.Version.ID] = source
		}
		for _, retraction := range c.Retractions(keyFor(id, correction)) {
			if publishedBy(retraction.Published, by) {
				out.Retractions = append(out.Retractions, retraction)
			}
		}
	}
	for _, source := range c.versions {
		if authored[source.Version.Replaces] && publishedBy(source.Published, by) {
			out.Successors = append(out.Successors, source)
		}
	}
	for _, source := range prior {
		out.Predecessors = append(out.Predecessors, source)
	}
	for _, source := range cited {
		out.CitedSources = append(out.CitedSources, source)
	}
	for _, items := range [][]VersionLocation{out.Predecessors, out.Successors, out.CitedSources} {
		slices.SortFunc(items, func(a, b VersionLocation) int {
			return cmp.Or(cmp.Compare(a.Published, b.Published), cmp.Compare(a.Sequence, b.Sequence),
				cmp.Compare(a.Version.ID, b.Version.ID))
		})
	}
	slices.SortFunc(out.Errata, func(a, b CorrectionLocation) int {
		return cmp.Or(cmp.Compare(a.Published, b.Published), cmp.Compare(a.Sequence, b.Sequence),
			cmp.Compare(a.Correction.Target, b.Correction.Target))
	})
	slices.SortFunc(out.Retractions, func(a, b RetractionLocation) int {
		return cmp.Or(cmp.Compare(a.Published, b.Published), cmp.Compare(a.Sequence, b.Sequence),
			cmp.Compare(a.Retraction.Target, b.Retraction.Target))
	})
	return out, true, nil
}

func publishedBy(published, deadline model.Day) bool {
	return deadline == "" || published <= deadline
}

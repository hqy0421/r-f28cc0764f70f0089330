package ledger

import (
	"cmp"
	"slices"
	"strings"

	"clausechronicle/internal/model"
)

type NoticeFilter struct {
	Published model.Window
	Clause    string
	Scope     string
	Kind      string
	Search    string
	Before    uint64
	Limit     int
}

type NoticeRow struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Published   model.Day `json:"published"`
	Sequence    uint64    `json:"sequence"`
	Versions    int       `json:"versions"`
	Corrections int       `json:"corrections"`
	Retractions int       `json:"retractions"`
	Clauses     []string  `json:"clauses"`
	Scopes      []string  `json:"scopes"`
}

type Listing struct {
	Sequence   uint64      `json:"sequence"`
	Matched    int         `json:"matched"`
	Rows       []NoticeRow `json:"notices"`
	NextBefore uint64      `json:"next_before,omitempty"`
}

type VersionLocation struct {
	Version   model.Version `json:"version"`
	Notice    string        `json:"notice"`
	Published model.Day     `json:"published"`
	Sequence  uint64        `json:"sequence"`
}

type CorrectionLocation struct {
	Correction model.Correction `json:"correction"`
	Notice     string           `json:"notice"`
	Published  model.Day        `json:"published"`
	Sequence   uint64           `json:"sequence"`
}

type RetractionLocation struct {
	Retraction model.Retraction `json:"retraction"`
	Notice     string           `json:"notice"`
	Published  model.Day        `json:"published"`
	Sequence   uint64           `json:"sequence"`
}

// RetractionKey identifies one correction independently of its text: the
// gazette that carried it, the version it targets and the source it cites.
type RetractionKey struct {
	Notice string
	Target string
	Source string
}

func keyFor(notice string, correction model.Correction) RetractionKey {
	return RetractionKey{Notice: notice, Target: correction.Target, Source: correction.Source}
}

func keyOf(r model.Retraction) RetractionKey {
	return RetractionKey{Notice: r.Notice, Target: r.Target, Source: r.Source}
}

type GazetteCatalog struct {
	sequence    uint64
	entries     []model.Entry
	byID        map[string]model.Entry
	versions    map[string]VersionLocation
	corrections map[string][]CorrectionLocation
	retractions map[RetractionKey][]RetractionLocation
}

func Catalog(s Snapshot) GazetteCatalog {
	c := GazetteCatalog{
		sequence:    s.Sequence,
		entries:     s.Entries,
		byID:        make(map[string]model.Entry, len(s.Entries)),
		versions:    make(map[string]VersionLocation),
		corrections: make(map[string][]CorrectionLocation),
		retractions: make(map[RetractionKey][]RetractionLocation),
	}
	for _, entry := range s.Entries {
		n := entry.Notice
		c.byID[n.ID] = entry
		for _, version := range n.Versions {
			c.versions[version.ID] = VersionLocation{version, n.ID, n.Published, entry.Sequence}
		}
		for _, correction := range n.Corrections {
			records := c.corrections[correction.Target]
			c.corrections[correction.Target] = append(records,
				CorrectionLocation{correction, n.ID, n.Published, entry.Sequence})
		}
		for _, retraction := range n.Retractions {
			key := keyOf(retraction)
			c.retractions[key] = append(c.retractions[key],
				RetractionLocation{retraction, n.ID, n.Published, entry.Sequence})
		}
	}
	return c
}

func (c GazetteCatalog) Notice(id string) (model.Entry, bool) {
	entry, ok := c.byID[id]
	return entry, ok
}

func (c GazetteCatalog) Version(id string) (VersionLocation, bool) {
	version, ok := c.versions[id]
	return version, ok
}

func (c GazetteCatalog) Corrections(id string) []CorrectionLocation {
	return slices.Clone(c.corrections[id])
}

// Retractions returns every withdrawal recorded for one correction.
func (c GazetteCatalog) Retractions(key RetractionKey) []RetractionLocation {
	return slices.Clone(c.retractions[key])
}

// Retracted reports the withdrawal that hides the correction at the given
// location, or false when the correction is still in force.
func (c GazetteCatalog) Retracted(row CorrectionLocation) (RetractionLocation, bool) {
	for _, retraction := range c.retractions[keyFor(row.Notice, row.Correction)] {
		return retraction, true
	}
	return RetractionLocation{}, false
}

// HasRetraction reports whether any withdrawal names this correction.
func (c GazetteCatalog) HasRetraction(key RetractionKey) bool {
	_, ok := c.retractions[key]
	return ok
}

func (c GazetteCatalog) VersionsFor(clause string) []VersionLocation {
	rows := []VersionLocation{}
	for _, version := range c.versions {
		if version.Version.Clause == clause {
			rows = append(rows, version)
		}
	}
	slices.SortFunc(rows, func(left, right VersionLocation) int {
		return cmp.Or(cmp.Compare(left.Version.TakesEffect, right.Version.TakesEffect),
			cmp.Compare(left.Sequence, right.Sequence), cmp.Compare(left.Version.ID, right.Version.ID))
	})
	return rows
}

func (f NoticeFilter) validate(sequence uint64) error {
	if err := f.Published.Validate("publication window"); err != nil {
		return err
	}
	if f.Clause != "" && !model.Key(f.Clause) {
		return model.Invalid("invalid clause filter")
	}
	if f.Scope != "" && len(model.Lineage(f.Scope)) == 0 {
		return model.Invalid("unknown scope filter")
	}
	switch f.Kind {
	case "", "version", "correction", "retraction":
	default:
		return model.Invalid("notice kind must be version, correction or retraction")
	}
	if f.Limit < 0 || f.Limit > 100 {
		return model.Invalid("notice page size must be at most 100")
	}
	if f.Before > sequence {
		return model.Invalid("before refers to an unknown ledger entry")
	}
	return nil
}

func (c GazetteCatalog) Browse(filter NoticeFilter) (Listing, error) {
	if err := filter.validate(c.sequence); err != nil {
		return Listing{}, err
	}
	limit := filter.Limit
	if limit == 0 {
		limit = 25
	}
	result := Listing{Sequence: c.sequence, Rows: make([]NoticeRow, 0, limit)}
	terms := strings.Fields(strings.ToLower(filter.Search))
	for i := len(c.entries) - 1; i >= 0; i-- {
		entry := c.entries[i]
		if filter.Before != 0 && entry.Sequence >= filter.Before {
			continue
		}
		row, matches := c.describe(entry, filter, terms)
		if !matches {
			continue
		}
		result.Matched++
		if len(result.Rows) < limit {
			result.Rows = append(result.Rows, row)
		}
	}
	if result.Matched > len(result.Rows) {
		result.NextBefore = result.Rows[len(result.Rows)-1].Sequence
	}
	return result, nil
}

func (c GazetteCatalog) describe(entry model.Entry, filter NoticeFilter, terms []string) (NoticeRow, bool) {
	n := entry.Notice
	if !filter.Published.Includes(n.Published) {
		return NoticeRow{}, false
	}
	if filter.Kind == "version" && len(n.Versions) == 0 ||
		filter.Kind == "correction" && len(n.Corrections) == 0 ||
		filter.Kind == "retraction" && len(n.Retractions) == 0 {
		return NoticeRow{}, false
	}
	clauses, scopes := make(map[string]bool), make(map[string]bool)
	matchingEntities := false
	record := func(v model.Version) {
		clauses[v.Clause] = true
		scopes[v.Scope] = true
		if (filter.Clause == "" || filter.Clause == v.Clause) && (filter.Scope == "" || filter.Scope == v.Scope) {
			matchingEntities = true
		}
	}
	if filter.Kind != "correction" && filter.Kind != "retraction" {
		for _, version := range n.Versions {
			record(version)
		}
	}
	if filter.Kind != "version" && filter.Kind != "retraction" {
		for _, correction := range n.Corrections {
			if version, ok := c.versions[correction.Target]; ok {
				record(version.Version)
			}
		}
	}
	if filter.Kind != "version" && filter.Kind != "correction" {
		for _, retraction := range n.Retractions {
			if version, ok := c.versions[retraction.Target]; ok {
				record(version.Version)
			}
		}
	}
	if (filter.Clause != "" || filter.Scope != "") && !matchingEntities {
		return NoticeRow{}, false
	}
	row := NoticeRow{
		ID: n.ID, Title: n.Title, Published: n.Published, Sequence: entry.Sequence,
		Versions: len(n.Versions), Corrections: len(n.Corrections), Retractions: len(n.Retractions),
		Clauses: sortedKeys(clauses), Scopes: sortedKeys(scopes),
	}
	text := strings.ToLower(n.ID + " " + n.Title + " " + strings.Join(row.Clauses, " "))
	for _, term := range terms {
		if !strings.Contains(text, term) {
			return NoticeRow{}, false
		}
	}
	return row, true
}

func sortedKeys(values map[string]bool) []string {
	out := make([]string, 0, len(values))
	for key := range values {
		out = append(out, key)
	}
	slices.Sort(out)
	return out
}

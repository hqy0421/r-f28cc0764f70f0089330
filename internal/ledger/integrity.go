package ledger

import (
	"fmt"
	"slices"

	"clausechronicle/internal/model"
)

type Finding struct {
	Category string `json:"category"`
	Sequence uint64 `json:"sequence"`
	Notice   string `json:"notice"`
	Subject  string `json:"subject"`
	Message  string `json:"message"`
}

type Integrity struct {
	Sequence        uint64    `json:"sequence"`
	NoticeCount     int       `json:"notices"`
	VersionCount    int       `json:"versions"`
	Amendments      int       `json:"amendments"`
	RetractionCount int       `json:"retractions"`
	UnknownLinks    []Finding `json:"unknown_links"`
	Problems        []Finding `json:"problems"`
}

type scanState struct {
	report      Integrity
	notices     map[string]bool
	versions    map[string]VersionLocation
	clauses     map[string]bool
	corrections map[RetractionKey]CorrectionLocation
	retractions map[RetractionKey]bool
}

func Inspect(s Snapshot) Integrity {
	state := scanState{
		report: Integrity{Sequence: s.Sequence, NoticeCount: len(s.Entries),
			UnknownLinks: []Finding{}, Problems: []Finding{}},
		notices:     make(map[string]bool),
		versions:    make(map[string]VersionLocation),
		clauses:     make(map[string]bool),
		corrections: make(map[RetractionKey]CorrectionLocation),
		retractions: make(map[RetractionKey]bool),
	}
	for _, entry := range s.Entries {
		for _, version := range entry.Notice.Versions {
			state.clauses[version.Clause] = true
		}
	}
	for index, entry := range s.Entries {
		state.notice(index, entry)
	}
	return state.report
}

func (s *scanState) problem(entry model.Entry, category, subject, message string) {
	s.report.Problems = append(s.report.Problems, Finding{
		Category: category, Sequence: entry.Sequence, Notice: entry.Notice.ID, Subject: subject, Message: message,
	})
}

func (s *scanState) notice(index int, entry model.Entry) {
	n := entry.Notice
	if entry.Sequence != uint64(index)+1 {
		s.problem(entry, "sequence", n.ID, fmt.Sprintf("expected ledger entry %d", index+1))
	}
	if !model.Key(n.ID) || !n.Published.Valid() {
		s.problem(entry, "publication", n.ID, "invalid identity or public date")
	}
	if s.notices[n.ID] {
		s.problem(entry, "publication", n.ID, "duplicate notice identity")
	}
	s.notices[n.ID] = true
	for _, version := range n.Versions {
		s.version(entry, version)
	}
	seen := make(map[string]bool)
	for _, correction := range n.Corrections {
		s.report.Amendments++
		s.corrections[keyFor(n.ID, correction)] = CorrectionLocation{
			Correction: correction, Notice: n.ID, Published: n.Published, Sequence: entry.Sequence,
		}
		if seen[correction.Target] {
			s.problem(entry, "correction", correction.Target, "notice corrects the same version twice")
		}
		seen[correction.Target] = true
		source, known := s.versions[correction.Target]
		if !known || source.Notice != correction.Source || source.Published > n.Published {
			s.problem(entry, "correction", correction.Target, "cannot resolve the cited source version")
			continue
		}
		if !correction.AppliesOn.Valid() || correction.AppliesOn < source.Version.TakesEffect ||
			(source.Version.EndsBefore != "" && correction.AppliesOn >= source.Version.EndsBefore) {
			s.problem(entry, "correction", correction.Target, "effective correction date falls outside the cited version")
		}
	}
	seenRetractions := make(map[RetractionKey]bool)
	for _, retraction := range n.Retractions {
		s.report.RetractionCount++
		if err := retraction.Validate(); err != nil {
			s.problem(entry, "retraction", n.ID, err.Error())
			continue
		}
		key := keyOf(retraction)
		if seenRetractions[key] {
			s.problem(entry, "retraction", retraction.Notice, "notice withdraws the same correction twice")
		}
		seenRetractions[key] = true
		correction, known := s.corrections[key]
		if !known {
			s.problem(entry, "retraction", retraction.Notice,
				fmt.Sprintf("no correction of %q from %q in notice %q", retraction.Target, retraction.Source, retraction.Notice))
			continue
		}
		if correction.Published > n.Published {
			s.problem(entry, "retraction", retraction.Notice, "withdrawal is dated before the correction it withdraws")
		}
		if s.retractions[key] {
			s.problem(entry, "retraction", retraction.Notice, "correction was already withdrawn")
		}
		s.retractions[key] = true
	}
}

func (s *scanState) version(entry model.Entry, v model.Version) {
	n := entry.Notice
	s.report.VersionCount++
	if err := v.Validate(); err != nil {
		s.problem(entry, "version", v.ID, err.Error())
	}
	if _, duplicate := s.versions[v.ID]; duplicate {
		s.problem(entry, "version", v.ID, "duplicate version identity")
	}
	if v.Replaces != "" {
		prior, known := s.versions[v.Replaces]
		if !known || prior.Version.Clause != v.Clause ||
			!slices.Contains(model.Lineage(v.Scope), prior.Version.Scope) ||
			prior.Published > n.Published || prior.Version.TakesEffect > v.TakesEffect {
			s.problem(entry, "predecessor", v.ID, "predecessor cannot be derived in this publication context")
		}
	}
	s.versions[v.ID] = VersionLocation{v, n.ID, n.Published, entry.Sequence}
	for _, key := range v.References {
		if s.clauses[key] {
			continue
		}
		s.report.UnknownLinks = append(s.report.UnknownLinks, Finding{
			Category: "reference", Sequence: entry.Sequence, Notice: n.ID,
			Subject: v.ID, Message: fmt.Sprintf("reference %q has no publication in this prefix", key),
		})
	}
}

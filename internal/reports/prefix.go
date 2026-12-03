package reports

import (
	"clausechronicle/internal/ledger"
	"clausechronicle/internal/model"
	"clausechronicle/internal/resolve"
)

func ComparePrefixes(before, after ledger.Snapshot, q model.Query) (Comparison, error) {
	left, err := resolve.Find(before, q)
	if err != nil {
		return Comparison{}, err
	}
	right, err := resolve.Find(after, q)
	if err != nil {
		return Comparison{}, err
	}
	return comparison(after.Sequence, left, right), nil
}

type HistorySample struct {
	Sequence uint64     `json:"sequence"`
	Notice   string     `json:"notice"`
	Day      model.Day  `json:"day"`
	Diff     Comparison `json:"difference"`
}

type CaseHistory struct {
	Sequence uint64          `json:"sequence"`
	Query    model.Query     `json:"query"`
	Start    resolve.Result  `json:"start"`
	End      resolve.Result  `json:"end"`
	Changes  []HistorySample `json:"changes"`
}

// CaseIngestHistory explains changed answers as the local ledger grew while
// holding the case facts and public-knowledge deadline constant.
func CaseIngestHistory(s ledger.Snapshot, q model.Query, from, through uint64) (CaseHistory, error) {
	if from > through || through-from > 2000 {
		return CaseHistory{}, model.Invalid("ledger range must be ordered and contain at most 2000 notices")
	}
	first, err := s.Prefix(from)
	if err != nil {
		return CaseHistory{}, err
	}
	last, err := s.Prefix(through)
	if err != nil {
		return CaseHistory{}, err
	}
	start, err := resolve.Find(first, q)
	if err != nil {
		return CaseHistory{}, err
	}
	out := CaseHistory{
		Sequence: s.Sequence,
		Query:    q,
		Start:    start,
		End:      start,
		Changes:  []HistorySample{},
	}
	for _, entry := range last.Entries[from:] {
		if entry.Notice.Published > q.Known || !touches(entry.Notice, q, out.End.Version) {
			continue
		}
		current, err := last.Prefix(entry.Sequence)
		if err != nil {
			return CaseHistory{}, err
		}
		answer, err := resolve.Find(current, q)
		if err != nil {
			return CaseHistory{}, err
		}
		delta := comparison(entry.Sequence, out.End, answer)
		if len(delta.Changes) > 0 {
			out.Changes = append(out.Changes, HistorySample{
				Sequence: entry.Sequence, Notice: entry.Notice.ID, Day: entry.Notice.Published, Diff: delta,
			})
		}
		out.End = answer
	}
	return out, nil
}

func touches(notice model.Notice, q model.Query, current string) bool {
	for _, v := range notice.Versions {
		if v.Clause == q.Clause && v.TakesEffect <= q.On {
			return true
		}
	}
	for _, correction := range notice.Corrections {
		if correction.Target == current && correction.AppliesOn <= q.On {
			return true
		}
	}
	for _, retraction := range notice.Retractions {
		if retraction.Target == current {
			return true
		}
	}
	return false
}

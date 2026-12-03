package publish

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	"clausechronicle/internal/ledger"
	"clausechronicle/internal/model"
	"clausechronicle/internal/reports"
	"clausechronicle/internal/resolve"
)

type PreviewRequest struct {
	Notice model.Notice  `json:"notice"`
	Cases  []model.Query `json:"cases,omitempty"`
}

type ProposedCase struct {
	Query   model.Query    `json:"query"`
	Before  resolve.Result `json:"before"`
	After   resolve.Result `json:"after"`
	Changes []string       `json:"changes"`
}

type Preview struct {
	ID               string         `json:"id"`
	LedgerSequence   uint64         `json:"ledger_sequence"`
	ProposedSequence uint64         `json:"proposed_sequence"`
	Replay           bool           `json:"replay"`
	CaseChanges      []ProposedCase `json:"case_changes"`
}

func (s Service) Preview(input PreviewRequest) (Preview, error) {
	if len(input.Cases) > 80 {
		return Preview{}, model.Invalid("preview at most 80 cases")
	}
	snapshot := s.Ledger.Snapshot()
	notice := input.Notice
	catalog := ledger.Catalog(snapshot)
	proposed := snapshot
	before := snapshot
	sequence := snapshot.Sequence + 1
	previous, exists := catalog.Notice(notice.ID)
	if exists {
		oldJSON, _ := json.Marshal(previous.Notice)
		newJSON, _ := json.Marshal(notice)
		if !bytes.Equal(oldJSON, newJSON) {
			return Preview{}, fmt.Errorf("%w: notice %q already has different content", ErrConflict, notice.ID)
		}
		sequence = previous.Sequence
		var err error
		before, err = snapshot.Prefix(sequence - 1)
		if err != nil {
			return Preview{}, err
		}
		proposed, err = snapshot.Prefix(sequence)
		if err != nil {
			return Preview{}, err
		}
	} else {
		if err := validate(snapshot, notice); err != nil {
			return Preview{}, err
		}
		entries := append(slices.Clone(snapshot.Entries), model.Entry{Sequence: sequence, Notice: notice})
		proposed = ledger.Snapshot{Sequence: sequence, Entries: entries}
	}
	out := Preview{
		ID: notice.ID, LedgerSequence: snapshot.Sequence, ProposedSequence: sequence, Replay: exists,
		CaseChanges: make([]ProposedCase, 0, len(input.Cases)),
	}
	for _, query := range input.Cases {
		row, err := reports.ComparePrefixes(before, proposed, query)
		if err != nil {
			return Preview{}, err
		}
		out.CaseChanges = append(out.CaseChanges, ProposedCase{query, row.Before, row.After, row.Changes})
	}
	return out, nil
}

package publish

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"clausechronicle/internal/ledger"
	"clausechronicle/internal/model"
)

var ErrConflict = errors.New("publication conflict")

type Receipt struct {
	ID       string `json:"id"`
	Sequence uint64 `json:"sequence"`
	Replay   bool   `json:"replay"`
}

type Service struct {
	Ledger *ledger.Store
}

type versionSource struct {
	version   model.Version
	document  string
	published model.Day
}

func (s Service) Submit(notice model.Notice) (Receipt, error) {
	for {
		snapshot := s.Ledger.Snapshot()
		for _, entry := range snapshot.Entries {
			if entry.Notice.ID != notice.ID {
				continue
			}
			stored, _ := json.Marshal(entry.Notice)
			incoming, _ := json.Marshal(notice)
			if string(stored) != string(incoming) {
				return Receipt{}, fmt.Errorf("%w: notice %q already has different content", ErrConflict, notice.ID)
			}
			return Receipt{ID: notice.ID, Sequence: entry.Sequence, Replay: true}, nil
		}
		if err := validate(snapshot, notice); err != nil {
			return Receipt{}, err
		}
		entry, err := s.Ledger.Append(snapshot.Sequence, notice)
		if errors.Is(err, ledger.ErrStale) {
			continue
		}
		if err != nil {
			return Receipt{}, err
		}
		return Receipt{ID: notice.ID, Sequence: entry.Sequence}, nil
	}
}

func validate(snapshot ledger.Snapshot, notice model.Notice) error {
	if !model.Key(notice.ID) || !notice.Published.Valid() || strings.TrimSpace(notice.Title) == "" ||
		(len(notice.Versions) == 0 && len(notice.Corrections) == 0) {
		return model.Invalid("notice requires id, title, published and at least one action")
	}
	versions := make(map[string]versionSource)
	for _, entry := range snapshot.Entries {
		for _, version := range entry.Notice.Versions {
			versions[version.ID] = versionSource{version, entry.Notice.ID, entry.Notice.Published}
		}
	}
	// Within a notice, a predecessor must appear before its successor.
	for _, version := range notice.Versions {
		if err := version.Validate(); err != nil {
			return err
		}
		if _, ok := versions[version.ID]; ok {
			return fmt.Errorf("%w: version %q already exists", ErrConflict, version.ID)
		}
		if version.Replaces != "" {
			previous, ok := versions[version.Replaces]
			if !ok || previous.version.Clause != version.Clause ||
				!slices.Contains(model.Lineage(version.Scope), previous.version.Scope) ||
				previous.version.TakesEffect > version.TakesEffect || previous.published > notice.Published {
				return model.Invalid("invalid predecessor %q for %q", version.Replaces, version.ID)
			}
		}
		versions[version.ID] = versionSource{version, notice.ID, notice.Published}
	}
	seen := make(map[string]bool)
	for _, correction := range notice.Corrections {
		target, ok := versions[correction.Target]
		if !ok || target.document != correction.Source || target.published > notice.Published ||
			!correction.AppliesOn.Valid() || correction.AppliesOn < target.version.TakesEffect ||
			(target.version.EndsBefore != "" && correction.AppliesOn >= target.version.EndsBefore) ||
			strings.TrimSpace(correction.Text) == "" || seen[correction.Target] {
			return model.Invalid("invalid correction of %q from %q", correction.Target, correction.Source)
		}
		seen[correction.Target] = true
	}
	return nil
}

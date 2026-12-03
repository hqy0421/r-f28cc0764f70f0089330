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
		(len(notice.Versions) == 0 && len(notice.Corrections) == 0 && len(notice.Retractions) == 0) {
		return model.Invalid("notice requires id, title, published and at least one action")
	}
	versions := make(map[string]versionSource)
	corrections := make(map[ledger.RetractionKey]ledger.CorrectionLocation)
	withdrawn := make(map[ledger.RetractionKey]bool)
	for _, entry := range snapshot.Entries {
		for _, version := range entry.Notice.Versions {
			versions[version.ID] = versionSource{version, entry.Notice.ID, entry.Notice.Published}
		}
		for _, correction := range entry.Notice.Corrections {
			corrections[ledger.RetractionKey{
				Notice: entry.Notice.ID, Target: correction.Target, Source: correction.Source,
			}] = ledger.CorrectionLocation{
				Correction: correction, Notice: entry.Notice.ID,
				Published: entry.Notice.Published, Sequence: entry.Sequence,
			}
		}
		for _, retraction := range entry.Notice.Retractions {
			withdrawn[ledger.RetractionKey{
				Notice: retraction.Notice, Target: retraction.Target, Source: retraction.Source,
			}] = true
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
	seenRetractions := make(map[ledger.RetractionKey]bool)
	for _, retraction := range notice.Retractions {
		if err := retraction.Validate(); err != nil {
			return err
		}
		key := ledger.RetractionKey{Notice: retraction.Notice, Target: retraction.Target, Source: retraction.Source}
		if seenRetractions[key] {
			return model.Invalid("notice withdraws the same correction twice")
		}
		seenRetractions[key] = true
		correction, ok := corrections[key]
		if !ok {
			// Name the conflict precisely: wrong gazette, wrong source or a
			// version that the cited gazette never corrected.
			if cited, exists := versions[retraction.Target]; !exists {
				return model.Invalid("retraction target %q was never published", retraction.Target)
			} else if cited.document != retraction.Source {
				return model.Invalid("retraction cites source %q but version %q comes from %q",
					retraction.Source, retraction.Target, cited.document)
			}
			return model.Invalid("notice %q contains no correction of %q from %q",
				retraction.Notice, retraction.Target, retraction.Source)
		}
		if withdrawn[key] {
			return fmt.Errorf("%w: correction in %q of %q was already withdrawn",
				ErrConflict, retraction.Notice, retraction.Target)
		}
		if correction.Published > notice.Published {
			return model.Invalid("retraction in %q is dated %s before the correction it withdraws (%s)",
				notice.ID, notice.Published, correction.Published)
		}
	}
	return nil
}

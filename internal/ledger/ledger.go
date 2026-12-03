package ledger

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"clausechronicle/internal/model"
)

var ErrStale = errors.New("ledger advanced")

type Snapshot struct {
	Sequence uint64
	Entries  []model.Entry
}

func clone(n model.Notice) model.Notice {
	n.Versions = slices.Clone(n.Versions)
	n.Corrections = slices.Clone(n.Corrections)
	n.Retractions = slices.Clone(n.Retractions)
	for i := range n.Versions {
		v := &n.Versions[i]
		v.References = slices.Clone(v.References)
		if v.Transition != nil {
			rule := *v.Transition
			v.Transition = &rule
		}
	}
	return n
}

func (s Snapshot) Prefix(sequence uint64) (Snapshot, error) {
	if sequence > s.Sequence {
		return Snapshot{}, model.Invalid("unknown ledger sequence %d", sequence)
	}
	return Snapshot{Sequence: sequence, Entries: s.Entries[:sequence:sequence]}, nil
}

type Store struct {
	mu      sync.RWMutex
	path    string
	entries []model.Entry
}

// Open loads an existing private ledger, or starts an empty ledger at path.
// A single server process owns the path.
func Open(path string) (*Store, error) {
	store := &Store{path: path}
	if path == "" {
		return store, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&store.entries); err != nil {
		return nil, fmt.Errorf("read ledger: %w", err)
	}
	if store.entries == nil {
		return nil, errors.New("ledger must contain an entry array")
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected data after ledger")
	}
	for i, entry := range store.entries {
		if entry.Sequence != uint64(i)+1 || !model.Key(entry.Notice.ID) || !entry.Notice.Published.Valid() {
			return nil, fmt.Errorf("invalid ledger entry %d", i+1)
		}
	}
	return store, nil
}

func (st *Store) Snapshot() Snapshot {
	st.mu.RLock()
	defer st.mu.RUnlock()
	entries := slices.Clone(st.entries)
	for i := range entries {
		entries[i].Notice = clone(entries[i].Notice)
	}
	return Snapshot{Sequence: uint64(len(entries)), Entries: entries}
}

func (st *Store) Append(expected uint64, notice model.Notice) (model.Entry, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if uint64(len(st.entries)) != expected {
		return model.Entry{}, ErrStale
	}
	entry := model.Entry{Sequence: expected + 1, Notice: clone(notice)}
	entries := append(slices.Clone(st.entries), entry)
	if st.path != "" {
		if err := write(st.path, entries); err != nil {
			return model.Entry{}, err
		}
	}
	st.entries = entries
	entry.Notice = clone(entry.Notice)
	return entry, nil
}

func write(path string, entries []model.Entry) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".clauses-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	encodeErr := json.NewEncoder(file).Encode(entries)
	var syncErr error
	if encodeErr == nil {
		syncErr = file.Sync()
	}
	if err := errors.Join(encodeErr, syncErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

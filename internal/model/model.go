package model

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

type Day string

func (d Day) Valid() bool {
	parsed, err := time.Parse("2006-01-02", string(d))
	return err == nil && parsed.Year() > 0
}

type Transition struct {
	FiledBefore Day `json:"filed_before"`
	RetainUntil Day `json:"retain_until"`
}

type Version struct {
	ID          string      `json:"id"`
	Clause      string      `json:"clause"`
	Scope       string      `json:"scope"`
	TakesEffect Day         `json:"takes_effect"`
	EndsBefore  Day         `json:"ends_before,omitempty"`
	Replaces    string      `json:"replaces,omitempty"`
	Transition  *Transition `json:"transition,omitempty"`
	Text        string      `json:"text"`
	References  []string    `json:"references,omitempty"`
}

type Correction struct {
	Target    string `json:"target"`
	Source    string `json:"source"`
	AppliesOn Day    `json:"applies_on"`
	Text      string `json:"text"`
}

// Retraction withdraws one previously published correction. The correction is
// identified by its publishing notice, its target version and the cited source
// gazette, so a retraction can never silence a different, independent erratum.
type Retraction struct {
	Notice string `json:"notice"`
	Target string `json:"target"`
	Source string `json:"source"`
}

func (r Retraction) Validate() error {
	if !Key(r.Notice) || !Key(r.Target) || !Key(r.Source) {
		return Invalid("retraction requires notice, target and source keys")
	}
	return nil
}

type Notice struct {
	ID          string       `json:"id"`
	Title       string       `json:"title"`
	Published   Day          `json:"published"`
	Versions    []Version    `json:"versions,omitempty"`
	Corrections []Correction `json:"corrections,omitempty"`
	Retractions []Retraction `json:"retractions,omitempty"`
}

type Entry struct {
	Sequence uint64 `json:"sequence"`
	Notice   Notice `json:"notice"`
}

type Query struct {
	Clause string `json:"clause"`
	Scope  string `json:"scope"`
	On     Day    `json:"on"`
	Known  Day    `json:"known"`
	Filed  Day    `json:"filed,omitempty"`
}

var ErrInvalid = errors.New("invalid input")

func Invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

var parent = map[string]string{
	"union":     "",
	"harbor":    "union",
	"inner-bay": "harbor",
	"upland":    "union",
}

func Lineage(scope string) []string {
	var lineage []string
	for node := scope; node != ""; node = parent[node] {
		if _, ok := parent[node]; !ok {
			return nil
		}
		lineage = append(lineage, node)
	}
	return lineage
}

func Key(s string) bool {
	if len(s) < 1 || len(s) > 80 || strings.HasPrefix(s, "-") || strings.HasSuffix(s, "-") {
		return false
	}
	for _, ch := range s {
		if (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') && ch != '-' {
			return false
		}
	}
	return true
}

func (q Query) Validate() error {
	if !Key(q.Clause) || len(Lineage(q.Scope)) == 0 || !q.On.Valid() || !q.Known.Valid() {
		return Invalid("clause, scope, on and known must be valid")
	}
	if q.Filed != "" && (!q.Filed.Valid() || q.Filed > q.On) {
		return Invalid("filed must be a valid day on or before on")
	}
	return nil
}

func (v Version) Validate() error {
	if !Key(v.ID) || !Key(v.Clause) || len(Lineage(v.Scope)) == 0 || !v.TakesEffect.Valid() || strings.TrimSpace(v.Text) == "" {
		return Invalid("invalid clause version %q", v.ID)
	}
	if v.EndsBefore != "" && (!v.EndsBefore.Valid() || v.EndsBefore <= v.TakesEffect) {
		return Invalid("invalid sunset for %q", v.ID)
	}
	if rule := v.Transition; rule != nil {
		if v.Replaces == "" || !rule.FiledBefore.Valid() || !rule.RetainUntil.Valid() ||
			rule.FiledBefore > v.TakesEffect || rule.RetainUntil <= v.TakesEffect ||
			(v.EndsBefore != "" && rule.RetainUntil > v.EndsBefore) {
			return Invalid("invalid transition for %q", v.ID)
		}
	}
	seen := make(map[string]bool)
	for _, ref := range v.References {
		if !Key(ref) || seen[ref] {
			return Invalid("invalid or repeated reference %q in %q", ref, v.ID)
		}
		seen[ref] = true
	}
	return nil
}

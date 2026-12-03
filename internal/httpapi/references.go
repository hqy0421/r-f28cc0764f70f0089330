package httpapi

import (
	"bytes"
	"encoding/csv"
	"net/http"
	"strconv"

	"clausechronicle/internal/reports"
)

type refsRequest struct {
	sequenceRequest
	reports.ReferenceRegisterRequest
}

func (a api) referenceRegister(w http.ResponseWriter, r *http.Request) {
	var input refsRequest
	if !read(w, r, &input) {
		return
	}
	snapshot, err := selectSequence(a.ledger.Snapshot(), input.Sequence)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	result, err := reports.BuildReferenceRegister(snapshot, input.ReferenceRegisterRequest)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	if r.PathValue("format") == "csv" {
		content := formatReferences(result)
		sendExport(w, "text/csv", "reference-register.csv", result.Sequence, content)
		return
	}
	meta := reports.ReferenceFrequencies(result)
	write(w, http.StatusOK, struct {
		reports.ReferenceRegister
		Frequencies []reports.TargetFrequency `json:"target_frequencies"`
	}{result, meta})
}

func formatReferences(view reports.ReferenceRegister) []byte {
	var contents bytes.Buffer
	output := csv.NewWriter(&contents)
	_ = output.Write([]string{
		"entry", "root", "root_version", "root_gazette", "target", "target_version", "target_gazette",
		"target_erratum", "available", "relation",
	})
	for _, row := range view.Rows {
		root, target, erratum := "", "", ""
		if row.FromNotice != nil {
			root = row.FromNotice.Notice
		}
		if row.TargetNotice != nil {
			target = row.TargetNotice.Notice
		}
		if row.Erratum != nil {
			erratum = row.Erratum.Notice
		}
		_ = output.Write([]string{
			strconv.FormatUint(view.Sequence, 10), row.From, row.FromVersion, root, row.Target,
			row.TargetVersion, target, erratum, strconv.FormatBool(row.Available), row.Relation,
		})
	}
	output.Flush()
	return contents.Bytes()
}

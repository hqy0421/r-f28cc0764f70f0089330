package httpapi

import (
	"net/http"

	"clausechronicle/internal/model"
	"clausechronicle/internal/publish"
	"clausechronicle/internal/reports"
)

func (a api) editorialRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/notices/preview", a.previewNotice)
	mux.HandleFunc("POST /v1/case-history", a.caseHistory)
}

func (a api) previewNotice(w http.ResponseWriter, r *http.Request) {
	var input publish.PreviewRequest
	if !read(w, r, &input) {
		return
	}
	out, err := a.publisher.Preview(input)
	reply(w, http.StatusOK, out, err)
}

func (a api) caseHistory(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Query   model.Query `json:"query"`
		From    uint64      `json:"from,omitempty"`
		Through *uint64     `json:"through,omitempty"`
	}
	if !read(w, r, &input) {
		return
	}
	snapshot := a.ledger.Snapshot()
	through := snapshot.Sequence
	if input.Through != nil {
		through = *input.Through
	}
	out, err := reports.CaseIngestHistory(snapshot, input.Query, input.From, through)
	reply(w, http.StatusOK, out, err)
}

package httpapi_test

import (
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"clausechronicle/internal/ledger"
	"clausechronicle/internal/model"
	"clausechronicle/internal/publish"
	"clausechronicle/internal/reports"
	"clausechronicle/internal/resolve"
)

func TestResearchEndpointsUseOneHistoricalPrefix(t *testing.T) {
	h := server(t, filepath.Join(t.TempDir(), "ledger.json"))
	notices := fixture(t)
	for _, notice := range notices {
		send(t, h, http.MethodPost, "/v1/notices", notice, http.StatusCreated, nil)
	}
	var listing ledger.Listing
	send(t, h, http.MethodGet, "/v1/notices?clause=waterway-notice&kind=correction&sequence=2",
		nil, http.StatusOK, &listing)
	if listing.Matched != 0 || listing.Sequence != 2 {
		t.Fatalf("historical listing: %+v", listing)
	}
	send(t, h, http.MethodGet, "/v1/notices?clause=waterway-notice&kind=correction",
		nil, http.StatusOK, &listing)
	if listing.Matched != 1 || listing.Rows[0].ID != notices[2].ID {
		t.Fatalf("correction listing: %+v", listing)
	}
	send(t, h, http.MethodGet, "/v1/notices/"+notices[2].ID+"?sequence=2",
		nil, http.StatusNotFound, nil)
	context := model.CaseContext{Scope: "inner-bay", On: "2025-04-12", Known: "2025-05-12"}
	var result resolve.SearchResponse
	send(t, h, http.MethodPost, "/v1/search", map[string]any{
		"context": context, "terms": "five days", "limit": 10,
	}, http.StatusOK, &result)
	if len(result.Results) != 1 || result.Results[0].Clause != "waterway-notice" {
		t.Fatalf("current corrected result: %+v", result)
	}
	var explanation resolve.Explanation
	send(t, h, http.MethodPost, "/v1/explain", map[string]any{
		"query": context.Query("waterway-notice"), "sequence": 2,
	}, http.StatusOK, &explanation)
	if explanation.Result.Correction != nil || len(explanation.Corrections) != 0 ||
		!strings.Contains(explanation.Result.Text, "three") {
		t.Fatalf("prefix was not honored: %+v", explanation)
	}
	var review reports.RegisterReview
	send(t, h, http.MethodPost, "/v1/register-review", map[string]any{
		"register": model.CaseRegister{Cases: []model.NamedCase{{ID: "sample-case", Context: context}}},
		"clauses":  []string{"waterway-notice", "missing-clause"}, "explain": true,
	}, http.StatusOK, &review)
	if len(review.Cases) != 1 || len(review.Cases[0].Notes) != 2 ||
		review.Totals[0].Corrected != 1 || review.Totals[1].Unavailable != 1 {
		t.Fatalf("wrong review: %+v", review)
	}
}

func TestPreviewAndIngestHistoryAgreeWithActualPublication(t *testing.T) {
	h := server(t, "")
	notices := fixture(t)
	for _, notice := range notices[:2] {
		send(t, h, http.MethodPost, "/v1/notices", notice, http.StatusCreated, nil)
	}
	query := model.Query{Clause: "waterway-notice", Scope: "inner-bay", On: "2025-04-12", Known: "2025-05-12"}
	request := publish.PreviewRequest{Notice: notices[2], Cases: []model.Query{query}}
	var preview publish.Preview
	send(t, h, http.MethodPost, "/v1/notices/preview", request, http.StatusOK, &preview)
	if preview.LedgerSequence != 2 || preview.ProposedSequence != 3 ||
		len(preview.CaseChanges) != 1 || !slices.Contains(preview.CaseChanges[0].Changes, "text") {
		t.Fatalf("wrong editorial preview: %+v", preview)
	}
	current(t, h, "scope=inner-bay&on=2025-04-12&known=2025-05-12", "water-2", "three", "", 2)
	send(t, h, http.MethodPost, "/v1/notices", notices[2], http.StatusCreated, nil)
	var history reports.CaseHistory
	send(t, h, http.MethodPost, "/v1/case-history", map[string]any{"query": query, "from": 2},
		http.StatusOK, &history)
	if len(history.Changes) != 1 || history.Changes[0].Sequence != 3 ||
		history.End.Text != preview.CaseChanges[0].After.Text {
		t.Fatalf("wrong history: %+v", history)
	}
	send(t, h, http.MethodPost, "/v1/notices/preview", request, http.StatusOK, &preview)
	if !preview.Replay || preview.CaseChanges[0].Before.Text != history.Start.Text {
		t.Fatalf("wrong replay preview: %+v", preview)
	}
}

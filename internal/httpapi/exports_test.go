package httpapi_test

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"clausechronicle/internal/ledger"
	"clausechronicle/internal/model"
	"clausechronicle/internal/reports"
)

func TestDossierAndReferenceExportsUseHistoricalEvidence(t *testing.T) {
	h := server(t, "")
	for _, notice := range fixture(t) {
		send(t, h, http.MethodPost, "/v1/notices", notice, http.StatusCreated, nil)
	}
	ctx := model.CaseContext{Scope: "inner-bay", On: "2025-04-12", Known: "2025-05-12"}
	request := map[string]any{
		"case":  model.NamedCase{ID: "review-01", Label: "Case [draft]", Context: ctx},
		"roots": []string{"waterway-notice", "missing-clause"}, "trace": true, "extract": true,
	}
	var report reports.Dossier
	send(t, h, http.MethodPost, "/v1/dossiers", request, http.StatusOK, &report)
	if len(report.Chains) < 2 || len(report.Reasoning) != len(report.Findings.Nodes) {
		t.Fatalf("wrong dossier contents: %+v", report)
	}
	if counts := reports.Breakdown(report); counts.TotalNotices < 2 || len(counts.UnavailableRoots) != 1 {
		t.Fatalf("wrong dossier counts: %+v", counts)
	}
	result := export(t, h, "/v1/dossiers/markdown", request)
	if !strings.Contains(result.Body.String(), "corrected by harbor-erratum-009") ||
		!strings.Contains(result.Body.String(), "Case \\[draft\\]") ||
		result.Header().Get("X-Ledger-Sequence") != "3" {
		t.Fatalf("incorrect Markdown export: %s", result.Body)
	}
	register := map[string]any{"context": ctx, "target": "inspection-proof"}
	ref := export(t, h, "/v1/reference-register/csv", register)
	columns, err := csv.NewReader(ref.Body).Read()
	if err != nil || columns[1] != "root" {
		t.Fatalf("reference CSV invalid: %v %v", columns, err)
	}

	var sourcebook ledger.SourceBreakdown
	send(t, h, http.MethodGet, "/v1/notices/harbor-gazette-008/sourcebook?known=2025-05-11",
		nil, http.StatusOK, &sourcebook)
	if len(sourcebook.Predecessors) == 0 || len(sourcebook.Errata) != 0 {
		t.Fatalf("public deadline ignored: %+v", sourcebook)
	}
	send(t, h, http.MethodGet, "/v1/notices/harbor-gazette-008/sourcebook?known=2025-05-12",
		nil, http.StatusOK, &sourcebook)
	if len(sourcebook.Errata) != 1 {
		t.Fatalf("public erratum missing: %+v", sourcebook)
	}
}

func export(t *testing.T, h http.Handler, route string, data any) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	out := httptest.NewRecorder()
	h.ServeHTTP(out, httptest.NewRequest(http.MethodPost, route, bytes.NewReader(body)))
	if out.Code != http.StatusOK || out.Header().Get("Content-Disposition") == "" {
		t.Fatalf("export %s: HTTP %d / %s", route, out.Code, out.Body)
	}
	return out
}

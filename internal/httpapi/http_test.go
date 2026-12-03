package httpapi_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"clausechronicle/internal/httpapi"
	"clausechronicle/internal/ledger"
	"clausechronicle/internal/model"
	"clausechronicle/internal/reports"
	"clausechronicle/internal/resolve"
)

func send(t *testing.T, h http.Handler, method, route string, body any, status int, out any) {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, route, bytes.NewReader(data)))
	if rec.Code != status {
		t.Fatalf("%s %s: status %d, expected %d: %s", method, route, rec.Code, status, rec.Body)
	}
	if out != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
}

func server(t *testing.T, path string) http.Handler {
	t.Helper()
	store, err := ledger.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return httpapi.New(store)
}

func fixture(t *testing.T) []model.Notice {
	t.Helper()
	data, err := os.ReadFile("../../fixtures/gazettes.json")
	if err != nil {
		t.Fatal(err)
	}
	var notices []model.Notice
	if err := json.Unmarshal(data, &notices); err != nil {
		t.Fatal(err)
	}
	return notices
}

func current(t *testing.T, h http.Handler, query string, version, days, source string, sequence uint64) resolve.Result {
	t.Helper()
	var r struct {
		Sequence uint64
		Result   resolve.Result
	}
	send(t, h, "GET", "/v1/applicable?clause=waterway-notice&"+query, nil, 200, &r)
	var correction string
	if r.Result.Correction != nil {
		correction = r.Result.Correction.Notice
	}
	if r.Sequence != sequence || r.Result.Found != (version != "") || r.Result.Version != version ||
		!strings.Contains(r.Result.Text, days) || correction != source {
		t.Fatalf("unexpected decision for %s: %+v", query, r)
	}
	if r.Result.Found && r.Result.Source == nil {
		t.Fatal("missing original source")
	}
	return r.Result
}

func TestGazetteToHistoricalExports(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.json")
	h := server(t, path)
	notices := fixture(t)
	for _, n := range notices {
		send(t, h, "POST", "/v1/notices", n, 201, nil)
	}
	send(t, h, "POST", "/v1/notices", notices[2], 200, nil)

	// Start a new handler over the persisted ledger; all following reads use it.
	h = server(t, path)
	base := "scope=inner-bay&on=2025-04-12"
	early := "&known=2025-05-11"
	later := "&known=2025-05-12"
	current(t, h, base+early, "water-2", "three", "", 3)
	decision := current(t, h, base+later, "water-2", "five", "harbor-erratum-009", 3)
	if decision.Source.Notice != "harbor-gazette-008" {
		t.Fatalf("original source = %+v", decision.Source)
	}
	current(t, h, base+later+"&sequence=2", "water-2", "three", "", 2)
	retained := current(t, h, base+later+"&filed=2025-03-31", "water-1", "seven", "", 3)
	if !slices.Equal(retained.RetainedAgainst, []string{"water-2"}) {
		t.Fatalf("retention = %v", retained.RetainedAgainst)
	}
	current(t, h, base+later+"&filed=2025-04-01", "water-2", "five", "harbor-erratum-009", 3)
	current(t, h, "scope=inner-bay&on=2025-06-01&known=2025-05-12&filed=2025-03-31", "water-2", "five", "harbor-erratum-009", 3)
	current(t, h, "scope=upland&on=2025-04-12"+later, "water-1", "seven", "", 3)
	current(t, h, base+"&known=2025-01-05", "", "", "", 3)

	before := model.Query{Clause: "waterway-notice", Scope: "inner-bay", On: "2025-04-12", Known: "2025-05-11"}
	after := before
	after.Known = "2025-05-12"
	var diff reports.Comparison
	send(t, h, "POST", "/v1/compare", map[string]any{"before": before, "after": after}, 200, &diff)
	if !slices.Equal(diff.Changes, []string{"text", "evidence"}) || diff.Sequence != 3 {
		t.Fatalf("comparison = %+v", diff)
	}

	var impact reports.Impact
	send(t, h, "POST", "/v1/corrections/harbor-erratum-009/impact", map[string]any{"cases": []model.Query{before, after}}, 200, &impact)
	if impact.Sequence != 3 || len(impact.Cases) != 2 || len(impact.Cases[0].Changes) != 0 ||
		!slices.Equal(impact.Cases[1].Changes, []string{"text", "evidence"}) {
		t.Fatalf("impact = %+v", impact)
	}

	after.Clause = ""
	var export reports.Export
	request := map[string]any{"context": after, "roots": []string{"waterway-notice", "posted-hours"}, "sequence": 2}
	send(t, h, "POST", "/v1/snapshots", request, 200, &export)
	if len(export.Nodes) != 4 || export.Sequence != 2 || !strings.Contains(export.Nodes[0].Text, "three") ||
		!slices.Equal(export.Edges, []reports.Edge{
			{From: "waterway-notice", To: "posted-hours", Status: "resolved"},
			{From: "posted-hours", To: "landing-map", Status: "resolved"},
			{From: "landing-map", To: "posted-hours", Status: "cycle"},
			{From: "landing-map", To: "temporary-marker", Status: "unavailable"},
		}) {
		t.Fatalf("export = %+v", export)
	}
}

func TestRejectedPublicationCannotLeakAnyAction(t *testing.T) {
	h := server(t, "")
	notices := fixture(t)
	send(t, h, "POST", "/v1/notices", notices[0], 201, nil)
	draft := notices[1]
	draft.Corrections = notices[2].Corrections
	draft.Corrections[0].Source = notices[0].ID
	send(t, h, "POST", "/v1/notices", draft, 400, nil)
	current(t, h, "scope=inner-bay&on=2025-04-12&known=2025-06-01", "water-1", "seven", "", 1)
	send(t, h, "POST", "/v1/notices", notices[1], 201, nil)
	draft = notices[1]
	draft.Title = "Different content"
	send(t, h, "POST", "/v1/notices", draft, 409, nil)
	send(t, h, "GET", "/v1/applicable?clause=a&clause=b", nil, 400, nil)
	send(t, h, "POST", "/v1/compare", map[string]any{"unknown": true}, 400, nil)
	send(t, h, "GET", "/v1/applicable?sequence=9", nil, 400, nil)
}

func TestConcurrentPublicationSharesOneReceipt(t *testing.T) {
	h := server(t, "")
	n := fixture(t)[0]
	body, err := json.Marshal(n)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	const attempts = 12
	responses := make(chan string, attempts)
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/notices", bytes.NewReader(body)))
			var receipt struct {
				Sequence uint64
				Replay   bool
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &receipt); err != nil ||
				receipt.Sequence != 1 || (rec.Code != 200 && rec.Code != 201) || receipt.Replay != (rec.Code == 200) {
				responses <- fmt.Sprintf("status %d: %s", rec.Code, rec.Body)
				return
			}
			if rec.Code == 201 {
				responses <- "inserted"
				return
			}
			responses <- "replayed"
		}()
	}
	wg.Wait()
	close(responses)
	inserts := 0
	for r := range responses {
		switch r {
		case "inserted":
			inserts++
		case "replayed":
		default:
			t.Error(r)
		}
	}
	if inserts != 1 {
		t.Fatalf("new publications = %d", inserts)
	}
}

func TestFailedLedgerCommitCanBeRetried(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "later")
	h := server(t, filepath.Join(parent, "ledger.json"))
	n := fixture(t)[0]
	send(t, h, "POST", "/v1/notices", n, 500, nil)
	current(t, h, "scope=union&on=2025-04-12&known=2025-04-12", "", "", "", 0)
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	send(t, h, "POST", "/v1/notices", n, 201, nil)
	current(t, h, "scope=union&on=2025-04-12&known=2025-04-12", "water-1", "seven", "", 1)
}

package httpapi_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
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

// retractionLedger publishes three sibling versions, two errata for rule-a and
// a gazette carrying sibling errata for rule-b and rule-c, then withdraws the
// later rule-a erratum and finally the earlier one.
func retractionNotices() []model.Notice {
	return []model.Notice{
		{
			ID: "gaz-a", Title: "Original rules", Published: "2025-01-10",
			Versions: []model.Version{
				{ID: "v-1", Clause: "rule-a", Scope: "union", TakesEffect: "2025-02-01", Text: "original rule a text"},
				{ID: "v-2", Clause: "rule-b", Scope: "union", TakesEffect: "2025-02-01", Text: "original rule b text"},
				{ID: "v-3", Clause: "rule-c", Scope: "union", TakesEffect: "2025-02-01", Text: "original rule c text"},
			},
		},
		{
			ID: "errata-c1", Title: "First correction of rule a", Published: "2025-03-01",
			Corrections: []model.Correction{
				{Target: "v-1", Source: "gaz-a", AppliesOn: "2025-02-01", Text: "first corrected rule a"},
			},
		},
		{
			ID: "gaz-g", Title: "Sibling corrections", Published: "2025-03-15",
			Corrections: []model.Correction{
				{Target: "v-2", Source: "gaz-a", AppliesOn: "2025-02-01", Text: "rule b fixed in gaz g"},
				{Target: "v-3", Source: "gaz-a", AppliesOn: "2025-02-01", Text: "rule c fixed in gaz g"},
			},
		},
		{
			ID: "errata-c2", Title: "Second correction of rule a", Published: "2025-04-01",
			Corrections: []model.Correction{
				{Target: "v-1", Source: "gaz-a", AppliesOn: "2025-02-01", Text: "second corrected rule a"},
			},
		},
		{
			ID: "retract-c2", Title: "Withdraw the second rule a correction", Published: "2025-05-01",
			Retractions: []model.Retraction{
				{Notice: "errata-c2", Target: "v-1", Source: "gaz-a"},
			},
		},
		{
			ID: "retract-c1", Title: "Withdraw the first rule a correction", Published: "2025-06-01",
			Retractions: []model.Retraction{
				{Notice: "errata-c1", Target: "v-1", Source: "gaz-a"},
			},
		},
	}
}

func ruleQuery(clause, known string) model.Query {
	return model.Query{Clause: clause, Scope: "union", On: "2025-04-15", Known: model.Day(known)}
}

func applicable(t *testing.T, h http.Handler, q model.Query, sequence uint64) resolve.Result {
	t.Helper()
	route := fmt.Sprintf("/v1/applicable?clause=%s&scope=%s&on=%s&known=%s", q.Clause, q.Scope, q.On, q.Known)
	if sequence != 0 {
		route += fmt.Sprintf("&sequence=%d", sequence)
	}
	var out struct {
		Sequence uint64         `json:"sequence"`
		Result   resolve.Result `json:"result"`
	}
	send(t, h, http.MethodGet, route, nil, http.StatusOK, &out)
	return out.Result
}

func postStatus(t *testing.T, h http.Handler, route string, body any, status int) string {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, route, bytes.NewReader(data)))
	if rec.Code != status {
		t.Fatalf("%s: status %d, expected %d: %s", route, rec.Code, status, rec.Body)
	}
	return rec.Body.String()
}

func submitAll(t *testing.T, h http.Handler, notices []model.Notice) {
	t.Helper()
	for _, n := range notices {
		send(t, h, http.MethodPost, "/v1/notices", n, http.StatusCreated, nil)
	}
}

func TestRetractionFallsBackToEarlierErratumAndOriginal(t *testing.T) {
	h := server(t, filepath.Join(t.TempDir(), "ledger.json"))
	notices := retractionNotices()
	submitAll(t, h, notices)

	// Before any withdrawal the latest erratum wins.
	answer := applicable(t, h, ruleQuery("rule-a", "2025-04-30"), 0)
	if answer.Text != "second corrected rule a" || answer.Correction == nil ||
		answer.Correction.Notice != "errata-c2" {
		t.Fatalf("latest erratum not selected: %+v", answer)
	}

	// The withdrawal is public from its publication date: the earlier, still
	// valid erratum takes over again.
	answer = applicable(t, h, ruleQuery("rule-a", "2025-05-01"), 0)
	if answer.Text != "first corrected rule a" || answer.Correction == nil ||
		answer.Correction.Notice != "errata-c1" {
		t.Fatalf("fallback to earlier erratum failed: %+v", answer)
	}

	// A withdrawal not yet public must not change the visible record.
	answer = applicable(t, h, ruleQuery("rule-a", "2025-04-30"), 0)
	if answer.Correction.Notice != "errata-c2" {
		t.Fatalf("future withdrawal leaked into an earlier deadline: %+v", answer)
	}

	// Historical review pinned before the withdrawal still reconstructs the
	// withdrawn erratum from the ledger prefix.
	answer = applicable(t, h, ruleQuery("rule-a", "2025-05-01"), 4)
	if answer.Text != "second corrected rule a" || answer.Correction.Notice != "errata-c2" {
		t.Fatalf("withdrawn content not reconstructable at sequence 4: %+v", answer)
	}
	answer = applicable(t, h, ruleQuery("rule-a", "2025-05-01"), 3)
	if answer.Text != "first corrected rule a" || answer.Correction.Notice != "errata-c1" {
		t.Fatalf("prefix through the first erratum wrong: %+v", answer)
	}

	// Withdrawing the remaining erratum restores the original version text.
	answer = applicable(t, h, ruleQuery("rule-a", "2025-06-01"), 0)
	if answer.Text != "original rule a text" || answer.Correction != nil ||
		answer.Source == nil || answer.Source.Notice != "gaz-a" {
		t.Fatalf("original text not restored: %+v", answer)
	}

	// Register review no longer counts the clause as corrected once both
	// errata are withdrawn, while the untouched sibling clause stays corrected.
	var review reports.RegisterReview
	send(t, h, http.MethodPost, "/v1/register-review", map[string]any{
		"register": model.CaseRegister{Cases: []model.NamedCase{
			{ID: "case-1", Context: model.CaseContext{Scope: "union", On: "2025-04-15", Known: "2025-06-01"}},
		}},
		"clauses": []string{"rule-a", "rule-b"},
	}, http.StatusOK, &review)
	if review.Totals[0].Corrected != 0 || review.Totals[1].Corrected != 1 {
		t.Fatalf("corrected totals ignore retraction: %+v", review.Totals)
	}
}

func TestWithdrawingEarlierErratumLeavesIndependentLaterOneInForce(t *testing.T) {
	h := server(t, "")
	notices := retractionNotices()
	submitAll(t, h, notices[:4]) // through errata-c2

	withdrawEarly := model.Notice{
		ID: "retract-c1-early", Title: "Withdraw first correction while second stands", Published: "2025-05-15",
		Retractions: []model.Retraction{{Notice: "errata-c1", Target: "v-1", Source: "gaz-a"}},
	}
	send(t, h, http.MethodPost, "/v1/notices", withdrawEarly, http.StatusCreated, nil)

	// The independent later erratum still wins, so the case answer is unchanged.
	answer := applicable(t, h, ruleQuery("rule-a", "2025-05-15"), 0)
	if answer.Text != "second corrected rule a" || answer.Correction.Notice != "errata-c2" {
		t.Fatalf("independent later erratum overridden: %+v", answer)
	}

	var impact reports.Impact
	send(t, h, http.MethodPost, "/v1/retractions/retract-c1-early/impact", map[string]any{
		"cases": []model.Query{ruleQuery("rule-a", "2025-05-15"), ruleQuery("rule-b", "2025-05-15")},
	}, http.StatusOK, &impact)
	if impact.Sequence != 5 || len(impact.Cases) != 2 {
		t.Fatalf("retraction impact shape wrong: %+v", impact)
	}
	if len(impact.Cases[0].Changes) != 0 {
		t.Fatalf("rule a should be unchanged, got %v", impact.Cases[0].Changes)
	}
	if len(impact.Cases[1].Changes) != 0 {
		t.Fatalf("unrelated rule b should be unchanged, got %v", impact.Cases[1].Changes)
	}

	// Once the later erratum is withdrawn too, nothing valid remains and the
	// original version text returns because the earlier erratum was already gone.
	withdrawLater := model.Notice{
		ID: "retract-c2-late", Title: "Withdraw second correction", Published: "2025-06-01",
		Retractions: []model.Retraction{{Notice: "errata-c2", Target: "v-1", Source: "gaz-a"}},
	}
	send(t, h, http.MethodPost, "/v1/notices", withdrawLater, http.StatusCreated, nil)
	answer = applicable(t, h, ruleQuery("rule-a", "2025-06-01"), 0)
	if answer.Text != "original rule a text" || answer.Correction != nil {
		t.Fatalf("original text not restored after both withdrawals: %+v", answer)
	}
}

func TestRetractionImpactNamesChangedAndUnchangedCases(t *testing.T) {
	h := server(t, "")
	submitAll(t, h, retractionNotices())

	var impact reports.Impact
	send(t, h, http.MethodPost, "/v1/retractions/retract-c2/impact", map[string]any{
		"cases": []model.Query{
			ruleQuery("rule-a", "2025-05-01"),
			ruleQuery("rule-b", "2025-05-01"),
			ruleQuery("rule-c", "2025-05-01"),
		},
	}, http.StatusOK, &impact)
	if impact.Notice != "retract-c2" || impact.Sequence != 5 || len(impact.Cases) != 3 {
		t.Fatalf("impact report wrong: %+v", impact)
	}
	if !slices.Equal(impact.Cases[0].Changes, []string{"text", "evidence"}) {
		t.Fatalf("rule a should change text and evidence: %+v", impact.Cases[0])
	}
	if len(impact.Cases[1].Changes) != 0 || len(impact.Cases[2].Changes) != 0 {
		t.Fatalf("sibling cases must be reported as unchanged: %+v", impact.Cases)
	}
	if impact.Cases[0].After.Correction.Notice != "errata-c1" {
		t.Fatalf("after view should cite the surviving erratum: %+v", impact.Cases[0])
	}

	// The correction impact endpoint must not accept a retraction notice, and
	// vice versa.
	postStatus(t, h, "/v1/corrections/retract-c2/impact",
		map[string]any{"cases": []model.Query{ruleQuery("rule-a", "2025-05-01")}}, http.StatusBadRequest)
	postStatus(t, h, "/v1/retractions/errata-c2/impact",
		map[string]any{"cases": []model.Query{ruleQuery("rule-a", "2025-05-01")}}, http.StatusBadRequest)
}

func TestRetractionConflictsAreRejected(t *testing.T) {
	h := server(t, "")
	submitAll(t, h, retractionNotices()[:5]) // through retract-c2

	cases := []struct {
		name       string
		retraction model.Retraction
		want       string
	}{
		{
			name:       "unknown correction notice",
			retraction: model.Retraction{Notice: "errata-ghost", Target: "v-1", Source: "gaz-a"},
			want:       "contains no correction",
		},
		{
			name:       "wrong source gazette",
			retraction: model.Retraction{Notice: "errata-c1", Target: "v-1", Source: "gaz-bogus"},
			want:       "comes from",
		},
		{
			name:       "target version never published",
			retraction: model.Retraction{Notice: "errata-c1", Target: "v-nope", Source: "gaz-a"},
			want:       "never published",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := postStatus(t, h, "/v1/notices", model.Notice{
				ID: "bad-retraction-" + tc.name[:1], Title: "Broken withdrawal", Published: "2025-05-20",
				Retractions: []model.Retraction{tc.retraction},
			}, http.StatusBadRequest)
			if !strings.Contains(body, tc.want) {
				t.Fatalf("error %q does not explain conflict %q", body, tc.want)
			}
		})
	}

	// Withdrawing an already withdrawn correction is a conflict, not a replay.
	body := postStatus(t, h, "/v1/notices", model.Notice{
		ID: "retract-c2-again", Title: "Duplicate withdrawal", Published: "2025-05-20",
		Retractions: []model.Retraction{{Notice: "errata-c2", Target: "v-1", Source: "gaz-a"}},
	}, http.StatusConflict)
	if !strings.Contains(body, "already withdrawn") {
		t.Fatalf("duplicate retraction error: %s", body)
	}

	// A withdrawal dated before its erratum cannot be accepted.
	postStatus(t, h, "/v1/notices", model.Notice{
		ID: "backdated-retraction", Title: "Backdated withdrawal", Published: "2025-02-20",
		Retractions: []model.Retraction{{Notice: "errata-c1", Target: "v-1", Source: "gaz-a"}},
	}, http.StatusBadRequest)

	// Malformed identity is a validation error rather than a ledger conflict.
	postStatus(t, h, "/v1/notices", model.Notice{
		ID: "empty-retraction", Title: "Malformed withdrawal", Published: "2025-05-20",
		Retractions: []model.Retraction{{Notice: "", Target: "v-1", Source: "gaz-a"}},
	}, http.StatusBadRequest)

	// Replaying the exact original withdrawal notice stays idempotent.
	var receipt publish.Receipt
	send(t, h, http.MethodPost, "/v1/notices", retractionNotices()[4], http.StatusOK, &receipt)
	if !receipt.Replay || receipt.Sequence != 5 {
		t.Fatalf("retraction replay wrong: %+v", receipt)
	}

	// Rejected actions must not have changed the visible record.
	answer := applicable(t, h, ruleQuery("rule-a", "2025-05-20"), 0)
	if answer.Correction.Notice != "errata-c1" {
		t.Fatalf("rejected retraction leaked into the record: %+v", answer)
	}
}

func TestSiblingErratumInSameGazetteSurvivesRetraction(t *testing.T) {
	h := server(t, "")
	submitAll(t, h, retractionNotices())

	// gaz-g corrected both rule-b and rule-c. Withdraw only the rule-c half.
	send(t, h, http.MethodPost, "/v1/notices", model.Notice{
		ID: "retract-rule-c", Title: "Withdraw only the rule c sibling", Published: "2025-05-10",
		Retractions: []model.Retraction{{Notice: "gaz-g", Target: "v-3", Source: "gaz-a"}},
	}, http.StatusCreated, nil)

	ruleB := applicable(t, h, ruleQuery("rule-b", "2025-05-10"), 0)
	if ruleB.Text != "rule b fixed in gaz g" || ruleB.Correction == nil ||
		ruleB.Correction.Notice != "gaz-g" {
		t.Fatalf("sibling erratum wrongly silenced: %+v", ruleB)
	}
	ruleC := applicable(t, h, ruleQuery("rule-c", "2025-05-10"), 0)
	if ruleC.Text != "original rule c text" || ruleC.Correction != nil {
		t.Fatalf("targeted sibling not withdrawn: %+v", ruleC)
	}
}

func TestExplainSourcebookAndListingTraceRetractions(t *testing.T) {
	h := server(t, "")
	submitAll(t, h, retractionNotices())

	var explanation resolve.Explanation
	send(t, h, http.MethodPost, "/v1/explain", map[string]any{
		"query": ruleQuery("rule-a", "2025-05-01"),
	}, http.StatusOK, &explanation)
	if explanation.Result.Correction == nil || explanation.Result.Correction.Notice != "errata-c1" {
		t.Fatalf("explain result should follow the surviving erratum: %+v", explanation.Result)
	}
	var c1, c2 *resolve.CorrectionDecision
	for i := range explanation.Corrections {
		switch explanation.Corrections[i].Notice {
		case "errata-c1":
			c1 = &explanation.Corrections[i]
		case "errata-c2":
			c2 = &explanation.Corrections[i]
		}
	}
	if c1 == nil || c1.Decision != "selected" {
		t.Fatalf("first erratum decision wrong: %+v", explanation.Corrections)
	}
	if c2 == nil || c2.Decision != "retracted" || c2.Retracted == nil ||
		c2.Retracted.Notice != "retract-c2" {
		t.Fatalf("withdrawn erratum not explained: %+v", explanation.Corrections)
	}

	// The sourcebook keeps the withdrawal evidence and honors the public deadline.
	var sourcebook ledger.SourceBreakdown
	send(t, h, http.MethodGet, "/v1/notices/errata-c2/sourcebook?known=2025-04-30",
		nil, http.StatusOK, &sourcebook)
	if len(sourcebook.Retractions) != 0 {
		t.Fatalf("withdrawal visible before its publication: %+v", sourcebook.Retractions)
	}
	send(t, h, http.MethodGet, "/v1/notices/errata-c2/sourcebook?known=2025-05-01",
		nil, http.StatusOK, &sourcebook)
	if len(sourcebook.Retractions) != 1 || sourcebook.Retractions[0].Notice != "retract-c2" {
		t.Fatalf("withdrawal evidence missing from sourcebook: %+v", sourcebook.Retractions)
	}

	var listing ledger.Listing
	send(t, h, http.MethodGet, "/v1/notices?kind=retraction", nil, http.StatusOK, &listing)
	if listing.Matched != 2 {
		t.Fatalf("retraction listing = %+v", listing)
	}
	for _, row := range listing.Rows {
		if row.Retractions != 1 || row.Corrections != 0 {
			t.Fatalf("retraction row counts wrong: %+v", row)
		}
	}
	send(t, h, http.MethodGet, "/v1/notices?kind=correction", nil, http.StatusOK, &listing)
	if listing.Matched != 3 { // errata-c1, gaz-g, errata-c2
		t.Fatalf("correction listing must exclude withdrawal notices: %+v", listing)
	}
}

func TestRetractionPreviewAndCaseHistory(t *testing.T) {
	h := server(t, "")
	notices := retractionNotices()
	submitAll(t, h, notices[:4]) // through errata-c2
	query := ruleQuery("rule-a", "2025-05-01")

	var preview publish.Preview
	send(t, h, http.MethodPost, "/v1/notices/preview", publish.PreviewRequest{
		Notice: notices[4], Cases: []model.Query{query},
	}, http.StatusOK, &preview)
	if preview.ProposedSequence != 5 || preview.Replay ||
		len(preview.CaseChanges) != 1 || !slices.Contains(preview.CaseChanges[0].Changes, "text") ||
		preview.CaseChanges[0].After.Text != "first corrected rule a" {
		t.Fatalf("retraction preview wrong: %+v", preview)
	}
	// A preview of an invalid withdrawal reports the same conflict as submission.
	postStatus(t, h, "/v1/notices/preview", publish.PreviewRequest{
		Notice: model.Notice{
			ID: "bad-preview", Title: "Broken", Published: "2025-05-20",
			Retractions: []model.Retraction{{Notice: "ghost", Target: "v-1", Source: "gaz-a"}},
		},
	}, http.StatusBadRequest)

	send(t, h, http.MethodPost, "/v1/notices", notices[4], http.StatusCreated, nil)
	if answer := applicable(t, h, query, 0); answer.Text != preview.CaseChanges[0].After.Text {
		t.Fatalf("actual publication diverged from preview: %+v", answer)
	}

	submitAll(t, h, notices[5:])
	var history reports.CaseHistory
	send(t, h, http.MethodPost, "/v1/case-history", map[string]any{
		"query": ruleQuery("rule-a", "2025-06-01"), "from": 0,
	}, http.StatusOK, &history)
	wantNotices := []string{"gaz-a", "errata-c1", "errata-c2", "retract-c2", "retract-c1"}
	if len(history.Changes) != len(wantNotices) {
		t.Fatalf("history samples = %+v", history.Changes)
	}
	for i, want := range wantNotices {
		if history.Changes[i].Notice != want {
			t.Fatalf("history step %d = %q, want %q: %+v", i, history.Changes[i].Notice, want, history.Changes)
		}
	}
	if history.End.Text != "original rule a text" || history.End.Correction != nil {
		t.Fatalf("history end should restore the original: %+v", history.End)
	}
}

func TestIntegrityAuditCountsRetractions(t *testing.T) {
	h := server(t, filepath.Join(t.TempDir(), "ledger.json"))
	submitAll(t, h, retractionNotices())

	var audit ledger.Integrity
	send(t, h, http.MethodGet, "/v1/ledger/integrity", nil, http.StatusOK, &audit)
	if audit.RetractionCount != 2 || audit.Amendments != 4 || len(audit.Problems) != 0 {
		t.Fatalf("integrity audit wrong: %+v", audit)
	}

	// A prefix ending before any withdrawal reports no retractions.
	send(t, h, http.MethodGet, "/v1/ledger/integrity?sequence=4", nil, http.StatusOK, &audit)
	if audit.RetractionCount != 0 || audit.Sequence != 4 || len(audit.Problems) != 0 {
		t.Fatalf("historical audit wrong: %+v", audit)
	}
}

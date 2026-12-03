package httpapi

import (
	"net/http"
	"net/url"
	"strconv"

	"clausechronicle/internal/ledger"
	"clausechronicle/internal/model"
	"clausechronicle/internal/reports"
	"clausechronicle/internal/resolve"
)

func (a api) researchRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/scopes", a.scopes)
	mux.HandleFunc("GET /v1/notices", a.noticeCatalog)
	mux.HandleFunc("GET /v1/notices/{notice}", a.noticeDetail)
	mux.HandleFunc("GET /v1/notices/{notice}/sourcebook", a.sourcebook)
	mux.HandleFunc("POST /v1/search", a.caseSearch)
	mux.HandleFunc("POST /v1/explain", a.explain)
	mux.HandleFunc("POST /v1/scope-comparison", a.scopeComparison)
	mux.HandleFunc("POST /v1/register-review", a.registerReview)
	mux.HandleFunc("POST /v1/register-comparison", a.registerComparison)
}

type sequenceRequest struct {
	Sequence *uint64 `json:"sequence,omitempty"`
}

func selectSequence(snapshot ledger.Snapshot, sequence *uint64) (ledger.Snapshot, error) {
	if sequence == nil {
		return snapshot, nil
	}
	return snapshot.Prefix(*sequence)
}

func getSequence(values url.Values) (*uint64, error) {
	if values.Get("sequence") == "" {
		return nil, nil
	}
	return parseNumber(values.Get("sequence"), "sequence")
}

func parseNumber(input, field string) (*uint64, error) {
	if input == "" {
		return nil, nil
	}
	number, err := strconv.ParseUint(input, 10, 64)
	if err != nil {
		return nil, model.Invalid("%s must be an unsigned integer", field)
	}
	return &number, nil
}

func parameters(values url.Values, fields ...string) error {
	allowed := make(map[string]bool, len(fields))
	for _, name := range fields {
		allowed[name] = true
	}
	for name, entries := range values {
		if !allowed[name] || len(entries) != 1 || entries[0] == "" {
			return model.Invalid("unknown, empty or repeated query field %q", name)
		}
	}
	return nil
}

func (a api) scopes(w http.ResponseWriter, r *http.Request) {
	if err := parameters(r.URL.Query()); err != nil {
		reply(w, 0, nil, err)
		return
	}
	write(w, http.StatusOK, struct {
		Scopes []model.ScopeInfo `json:"scopes"`
	}{model.ScopeDirectory()})
}

func (a api) noticeCatalog(w http.ResponseWriter, r *http.Request) {
	values := r.URL.Query()
	if err := parameters(values, "sequence", "from", "through", "clause", "scope", "kind", "search", "before", "limit"); err != nil {
		reply(w, 0, nil, err)
		return
	}
	asOf, err := getSequence(values)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	selected, err := selectSequence(a.ledger.Snapshot(), asOf)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	input := ledger.NoticeFilter{
		Published: model.Window{From: model.Day(values.Get("from")), Through: model.Day(values.Get("through"))},
		Clause:    values.Get("clause"),
		Scope:     values.Get("scope"),
		Kind:      values.Get("kind"),
		Search:    values.Get("search"),
	}
	cursor, err := parseNumber(values.Get("before"), "before")
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	if cursor != nil {
		input.Before = *cursor
	}
	if raw := values.Get("limit"); raw != "" {
		input.Limit, err = strconv.Atoi(raw)
		if err != nil || input.Limit < 1 {
			reply(w, 0, nil, model.Invalid("limit must be a positive integer"))
			return
		}
	}
	rows, err := ledger.Catalog(selected).Browse(input)
	reply(w, http.StatusOK, rows, err)
}

func (a api) noticeDetail(w http.ResponseWriter, r *http.Request) {
	values := r.URL.Query()
	if err := parameters(values, "sequence"); err != nil {
		reply(w, 0, nil, err)
		return
	}
	id := r.PathValue("notice")
	if !model.Key(id) {
		reply(w, 0, nil, model.Invalid("invalid notice identity"))
		return
	}
	asOf, err := getSequence(values)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	selected, err := selectSequence(a.ledger.Snapshot(), asOf)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	entry, ok := ledger.Catalog(selected).Notice(id)
	if !ok {
		write(w, http.StatusNotFound, map[string]string{"error": "notice was not found"})
		return
	}
	write(w, http.StatusOK, entry)
}

func (a api) caseSearch(w http.ResponseWriter, r *http.Request) {
	var request struct {
		sequenceRequest
		resolve.SearchRequest
	}
	if !read(w, r, &request) {
		return
	}
	snapshot, err := selectSequence(a.ledger.Snapshot(), request.Sequence)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	out, err := resolve.Search(snapshot, request.SearchRequest)
	reply(w, http.StatusOK, out, err)
}

func (a api) explain(w http.ResponseWriter, r *http.Request) {
	var request struct {
		sequenceRequest
		Query model.Query `json:"query"`
	}
	if !read(w, r, &request) {
		return
	}
	snapshot, err := selectSequence(a.ledger.Snapshot(), request.Sequence)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	out, err := resolve.Explain(snapshot, request.Query)
	reply(w, http.StatusOK, out, err)
}

func (a api) scopeComparison(w http.ResponseWriter, r *http.Request) {
	var request struct {
		sequenceRequest
		Context model.CaseContext `json:"context"`
		Clause  string            `json:"clause"`
		Scopes  []string          `json:"scopes"`
	}
	if !read(w, r, &request) {
		return
	}
	snapshot, err := selectSequence(a.ledger.Snapshot(), request.Sequence)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	rows, err := resolve.ScopeResults(snapshot, request.Context, request.Clause, request.Scopes)
	reply(w, http.StatusOK, struct {
		Sequence uint64                 `json:"sequence"`
		Scopes   []resolve.ScopedResult `json:"scopes"`
	}{snapshot.Sequence, rows}, err)
}

func (a api) registerReview(w http.ResponseWriter, r *http.Request) {
	var request struct {
		sequenceRequest
		reports.CasePlan
	}
	if !read(w, r, &request) {
		return
	}
	snapshot, err := selectSequence(a.ledger.Snapshot(), request.Sequence)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	out, err := reports.ReviewCases(snapshot, request.CasePlan)
	reply(w, http.StatusOK, out, err)
}

func (a api) registerComparison(w http.ResponseWriter, r *http.Request) {
	var request struct {
		reports.CasePlan
		Before *uint64 `json:"before"`
		After  *uint64 `json:"after"`
	}
	if !read(w, r, &request) {
		return
	}
	if request.Before == nil || request.After == nil {
		reply(w, 0, nil, model.Invalid("before and after sequence are required"))
		return
	}
	out, err := reports.CompareRegister(a.ledger.Snapshot(), *request.Before, *request.After, request.CasePlan)
	reply(w, http.StatusOK, out, err)
}

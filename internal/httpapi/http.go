package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"clausechronicle/internal/ledger"
	"clausechronicle/internal/model"
	"clausechronicle/internal/publish"
	"clausechronicle/internal/reports"
	"clausechronicle/internal/resolve"
)

type api struct {
	ledger    *ledger.Store
	publisher publish.Service
}

func New(store *ledger.Store) http.Handler {
	a := api{store, publish.Service{Ledger: store}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", a.health)
	mux.HandleFunc("POST /v1/notices", a.submit)
	mux.HandleFunc("GET /v1/applicable", a.applicable)
	mux.HandleFunc("POST /v1/compare", a.compare)
	mux.HandleFunc("POST /v1/corrections/{notice}/impact", a.impact)
	mux.HandleFunc("POST /v1/retractions/{notice}/impact", a.retractionImpact)
	mux.HandleFunc("POST /v1/snapshots", a.snapshot)
	a.researchRoutes(mux)
	a.editorialRoutes(mux)
	a.exportRoutes(mux)
	mux.HandleFunc("POST /v1/reference-register", a.referenceRegister)
	mux.HandleFunc("POST /v1/reference-register/csv", func(w http.ResponseWriter, r *http.Request) {
		r.SetPathValue("format", "csv")
		a.referenceRegister(w, r)
	})
	mux.HandleFunc("GET /v1/ledger/integrity", a.ledgerIntegrity)
	return mux
}

func (a api) health(w http.ResponseWriter, _ *http.Request) {
	write(w, http.StatusOK, struct {
		Sequence uint64 `json:"sequence"`
	}{a.ledger.Snapshot().Sequence})
}

func (a api) submit(w http.ResponseWriter, r *http.Request) {
	var notice model.Notice
	if !read(w, r, &notice) {
		return
	}
	receipt, err := a.publisher.Submit(notice)
	status := http.StatusCreated
	if receipt.Replay {
		status = http.StatusOK
	}
	reply(w, status, receipt, err)
}

func (a api) applicable(w http.ResponseWriter, r *http.Request) {
	values := r.URL.Query()
	allowed := map[string]bool{"clause": true, "scope": true, "on": true, "known": true, "filed": true, "sequence": true}
	for key, raw := range values {
		if !allowed[key] || len(raw) != 1 || raw[0] == "" {
			reply(w, 0, nil, model.Invalid("unknown, empty or repeated query field %q", key))
			return
		}
	}
	snapshot := a.ledger.Snapshot()
	if raw := values.Get("sequence"); raw != "" {
		sequence, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			reply(w, 0, nil, model.Invalid("sequence must be an unsigned integer"))
			return
		}
		snapshot, err = snapshot.Prefix(sequence)
		if err != nil {
			reply(w, 0, nil, err)
			return
		}
	}
	result, err := resolve.Find(snapshot, model.Query{
		Clause: values.Get("clause"), Scope: values.Get("scope"),
		On: model.Day(values.Get("on")), Known: model.Day(values.Get("known")), Filed: model.Day(values.Get("filed")),
	})
	reply(w, http.StatusOK, struct {
		Sequence uint64         `json:"sequence"`
		Result   resolve.Result `json:"result"`
	}{snapshot.Sequence, result}, err)
}

func (a api) compare(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Before model.Query `json:"before"`
		After  model.Query `json:"after"`
	}
	if !read(w, r, &request) {
		return
	}
	result, err := reports.Compare(a.ledger.Snapshot(), request.Before, request.After)
	reply(w, http.StatusOK, result, err)
}

func (a api) impact(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Cases []model.Query `json:"cases"`
	}
	if !read(w, r, &request) {
		return
	}
	result, err := reports.CorrectionImpact(a.ledger.Snapshot(), r.PathValue("notice"), request.Cases)
	reply(w, http.StatusOK, result, err)
}

func (a api) retractionImpact(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Cases []model.Query `json:"cases"`
	}
	if !read(w, r, &request) {
		return
	}
	result, err := reports.RetractionImpact(a.ledger.Snapshot(), r.PathValue("notice"), request.Cases)
	reply(w, http.StatusOK, result, err)
}

func (a api) snapshot(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Context  model.Query `json:"context"`
		Roots    []string    `json:"roots"`
		Sequence *uint64     `json:"sequence,omitempty"`
	}
	if !read(w, r, &request) {
		return
	}
	if request.Context.Clause != "" {
		reply(w, 0, nil, model.Invalid("snapshot takes clauses from roots"))
		return
	}
	snapshot := a.ledger.Snapshot()
	if request.Sequence != nil {
		var err error
		snapshot, err = snapshot.Prefix(*request.Sequence)
		if err != nil {
			reply(w, 0, nil, err)
			return
		}
	}
	result, err := reports.Snapshot(snapshot, request.Context, request.Roots)
	reply(w, http.StatusOK, result, err)
}

func read(w http.ResponseWriter, r *http.Request, dst any) bool {
	body := http.MaxBytesReader(w, r.Body, 1<<20)
	defer body.Close()
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	err := decoder.Decode(dst)
	if err == nil {
		err = decoder.Decode(new(any))
		if errors.Is(err, io.EOF) {
			return true
		}
	}
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		write(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "request exceeds 1 MiB"})
		return false
	}
	reply(w, 0, nil, model.Invalid("invalid JSON request"))
	return false
}

func reply(w http.ResponseWriter, status int, data any, err error) {
	switch {
	case err == nil:
		write(w, status, data)
	case errors.Is(err, model.ErrInvalid):
		write(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	case errors.Is(err, publish.ErrConflict):
		write(w, http.StatusConflict, map[string]string{"error": err.Error()})
	default:
		write(w, http.StatusInternalServerError, map[string]string{"error": "ledger operation failed"})
	}
}

func write(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

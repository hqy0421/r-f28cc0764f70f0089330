package httpapi

import (
	"net/http"

	"clausechronicle/internal/ledger"
	"clausechronicle/internal/model"
)

func (a api) sourcebook(w http.ResponseWriter, r *http.Request) {
	values := r.URL.Query()
	if err := parameters(values, "sequence", "known"); err != nil {
		reply(w, 0, nil, err)
		return
	}
	asOf, err := getSequence(values)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	snapshot, err := selectSequence(a.ledger.Snapshot(), asOf)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	row, available, err := ledger.Catalog(snapshot).Sourcebook(r.PathValue("notice"), model.Day(values.Get("known")))
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	if !available {
		write(w, http.StatusNotFound, map[string]string{"error": "source is unavailable at the selected deadline"})
		return
	}
	write(w, http.StatusOK, row)
}

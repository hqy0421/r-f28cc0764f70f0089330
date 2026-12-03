package httpapi

import (
	"net/http"

	"clausechronicle/internal/ledger"
)

func (a api) ledgerIntegrity(w http.ResponseWriter, r *http.Request) {
	values := r.URL.Query()
	if err := parameters(values, "sequence"); err != nil {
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
	write(w, http.StatusOK, ledger.Inspect(snapshot))
}

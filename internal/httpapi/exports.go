package httpapi

import (
	"bytes"
	"mime"
	"net/http"
	"strconv"

	"clausechronicle/internal/reports"
)

func (a api) exportRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/dossiers", a.caseDossier)
	mux.HandleFunc("POST /v1/dossiers/markdown", a.caseDossierMarkdown)
	mux.HandleFunc("POST /v1/register-review/csv", a.registerCSV)
}

type dossierPayload struct {
	sequenceRequest
	reports.DossierRequest
}

func (a api) dossierData(w http.ResponseWriter, r *http.Request) (reports.Dossier, bool) {
	var request dossierPayload
	if !read(w, r, &request) {
		return reports.Dossier{}, false
	}
	snapshot, err := selectSequence(a.ledger.Snapshot(), request.Sequence)
	if err != nil {
		reply(w, 0, nil, err)
		return reports.Dossier{}, false
	}
	out, err := reports.BuildDossier(snapshot, request.DossierRequest)
	if err != nil {
		reply(w, 0, nil, err)
		return reports.Dossier{}, false
	}
	return out, true
}

func (a api) caseDossier(w http.ResponseWriter, r *http.Request) {
	if out, ok := a.dossierData(w, r); ok {
		write(w, http.StatusOK, out)
	}
}

func (a api) caseDossierMarkdown(w http.ResponseWriter, r *http.Request) {
	dossier, ok := a.dossierData(w, r)
	if !ok {
		return
	}
	var markup bytes.Buffer
	if err := reports.WriteDossierMarkdown(&markup, dossier); err != nil {
		reply(w, 0, nil, err)
		return
	}
	sendExport(w, "text/markdown", dossier.Case.ID+".md", dossier.Sequence, markup.Bytes())
}

func (a api) registerCSV(w http.ResponseWriter, r *http.Request) {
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
	request.Explain = false
	register, err := reports.ReviewCases(snapshot, request.CasePlan)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	var buffer bytes.Buffer
	if err := reports.WriteRegisterCSV(&buffer, register); err != nil {
		reply(w, 0, nil, err)
		return
	}
	sendExport(w, "text/csv", "case-register.csv", register.Sequence, buffer.Bytes())
}

func sendExport(w http.ResponseWriter, mediaType, name string, sequence uint64, data []byte) {
	header := w.Header()
	header.Set("Content-Type", mediaType+"; charset=utf-8")
	header.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	header.Set("X-Ledger-Sequence", strconv.FormatUint(sequence, 10))
	header.Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

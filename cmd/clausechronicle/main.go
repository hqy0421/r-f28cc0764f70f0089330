package main

import (
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"os"
	"time"

	"clausechronicle/internal/httpapi"
	"clausechronicle/internal/ledger"
	"clausechronicle/internal/model"
	"clausechronicle/internal/publish"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "audit-ledger", "review-register", "build-dossier", "explain-case":
			if err := runReview(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
				log.Fatal(err)
			}
			return
		}
	}
	addr := flag.String("addr", "127.0.0.1:8080", "HTTP listen address")
	path := flag.String("ledger", "", "ledger file (empty keeps state in memory)")
	fixture := flag.String("fixture", "", "optional JSON array of notices to submit before listening")
	flag.Parse()
	store, err := ledger.Open(*path)
	if err != nil {
		log.Fatal(err)
	}
	if *fixture != "" {
		raw, err := os.ReadFile(*fixture)
		if err != nil {
			log.Fatal(err)
		}
		var notices []model.Notice
		if err := json.Unmarshal(raw, &notices); err != nil {
			log.Fatal(err)
		}
		service := publish.Service{Ledger: store}
		for _, n := range notices {
			if _, err := service.Submit(n); err != nil {
				log.Fatalf("seed notice %s: %v", n.ID, err)
			}
		}
	}
	server := &http.Server{
		Addr: *addr, Handler: httpapi.New(store), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: time.Minute,
	}
	log.Printf("ClauseChronicle listening on %s", *addr)
	log.Fatal(server.ListenAndServe())
}

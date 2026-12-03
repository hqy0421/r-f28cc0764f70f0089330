package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"clausechronicle/internal/ledger"
	"clausechronicle/internal/model"
	"clausechronicle/internal/reports"
	"clausechronicle/internal/resolve"
)

type reviewOptions struct {
	path     string
	sequence string
	input    string
	output   string
	format   string
}

func reviewArgs(action string, args []string, errOut io.Writer) (reviewOptions, error) {
	flags := flag.NewFlagSet(action, flag.ContinueOnError)
	flags.SetOutput(errOut)
	options := reviewOptions{}
	flags.StringVar(&options.path, "ledger", "", "read-only ledger file")
	flags.StringVar(&options.sequence, "sequence", "", "review only through this ledger entry")
	flags.StringVar(&options.input, "input", "-", "input JSON file; - reads standard input")
	flags.StringVar(&options.output, "out", "-", "result path; - writes standard output")
	flags.StringVar(&options.format, "format", "json", "output format")
	if err := flags.Parse(args); err != nil {
		return reviewOptions{}, err
	}
	if flags.NArg() > 0 {
		return reviewOptions{}, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if options.path == "" {
		return reviewOptions{}, errors.New("provide the ledger file with -ledger")
	}
	return options, nil
}

func runReview(args []string, in io.Reader, out, errOut io.Writer) error {
	action := args[0]
	options, err := reviewArgs(action, args[1:], errOut)
	if err != nil {
		return err
	}
	baseInfo, err := os.Stat(options.path)
	if err != nil {
		return err
	}
	if !baseInfo.Mode().IsRegular() {
		return errors.New("ledger must be a regular file")
	}
	if options.output != "-" {
		prior, err := os.Stat(options.output)
		switch {
		case err == nil && os.SameFile(baseInfo, prior):
			return errors.New("output must use a different file from the ledger")
		case err != nil && !errors.Is(err, os.ErrNotExist):
			return err
		}
	}
	store, err := ledger.Open(options.path)
	if err != nil {
		return err
	}
	snapshot := store.Snapshot()
	if options.sequence != "" {
		if snapshot, err = readPrefix(snapshot, options.sequence); err != nil {
			return err
		}
	}
	if action != "audit-ledger" && options.input != "-" {
		reader, err := os.Open(options.input)
		if err != nil {
			return err
		}
		defer reader.Close()
		in = reader
	}
	write := func(dst io.Writer) error {
		switch action {
		case "audit-ledger":
			return auditCommand(snapshot, options.format, dst)
		case "review-register":
			return registerCommand(snapshot, options.format, in, dst)
		case "build-dossier":
			return dossierCommand(snapshot, options.format, in, dst)
		case "explain-case":
			return explainCommand(snapshot, options.format, in, dst)
		default:
			return fmt.Errorf("unknown report %q", action)
		}
	}
	if options.output == "-" {
		return write(out)
	}
	return saveReview(options.output, write)
}

func readPrefix(snapshot ledger.Snapshot, raw string) (ledger.Snapshot, error) {
	var sequence uint64
	if err := json.Unmarshal([]byte(raw), &sequence); err != nil || raw == "null" {
		return ledger.Snapshot{}, errors.New("sequence must be an unsigned integer")
	}
	return snapshot.Prefix(sequence)
}

func saveReview(path string, write func(io.Writer) error) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".review-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := errors.Join(write(file), file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func decodeReview(in io.Reader, target any) error {
	decoder := json.NewDecoder(io.LimitReader(in, 1024*1024+1))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("read report request: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("report request must contain one JSON object")
	}
	return nil
}

func jsonReview(dst io.Writer, data any) error {
	writer := json.NewEncoder(dst)
	writer.SetIndent("", "  ")
	return writer.Encode(data)
}

func auditCommand(snapshot ledger.Snapshot, format string, dst io.Writer) error {
	if format != "json" {
		return errors.New("audit-ledger supports only JSON")
	}
	return jsonReview(dst, ledger.Inspect(snapshot))
}

func explainCommand(snapshot ledger.Snapshot, format string, in io.Reader, dst io.Writer) error {
	if format != "json" {
		return errors.New("explain-case supports only JSON")
	}
	var query model.Query
	if err := decodeReview(in, &query); err != nil {
		return err
	}
	view, err := resolve.Explain(snapshot, query)
	if err != nil {
		return err
	}
	return jsonReview(dst, view)
}

func registerCommand(snapshot ledger.Snapshot, format string, in io.Reader, dst io.Writer) error {
	var request reports.CasePlan
	if err := decodeReview(in, &request); err != nil {
		return err
	}
	register, err := reports.ReviewCases(snapshot, request)
	if err != nil {
		return err
	}
	switch format {
	case "json":
		return jsonReview(dst, register)
	case "csv":
		return reports.WriteRegisterCSV(dst, register)
	default:
		return errors.New("review-register supports JSON and CSV")
	}
}

func dossierCommand(snapshot ledger.Snapshot, format string, in io.Reader, dst io.Writer) error {
	var request reports.DossierRequest
	if err := decodeReview(in, &request); err != nil {
		return err
	}
	dossier, err := reports.BuildDossier(snapshot, request)
	if err != nil {
		return err
	}
	switch format {
	case "json":
		return jsonReview(dst, dossier)
	case "md":
		return reports.WriteDossierMarkdown(dst, dossier)
	default:
		return errors.New("build-dossier supports JSON and Markdown")
	}
}

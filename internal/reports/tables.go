package reports

import (
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"

	"clausechronicle/internal/resolve"
)

func textCell(input string) string {
	lead := strings.TrimLeft(input, "\ufeff \t\r\n")
	if lead != "" && strings.ContainsRune("=+-@", rune(lead[0])) {
		return "'" + input
	}
	return input
}

func sourceColumns(result resolve.Result) (string, string, string) {
	var original, correction, sequence string
	if result.Source != nil {
		original = result.Source.Notice
		sequence = strconv.FormatUint(result.Source.Sequence, 10)
	}
	if result.Correction != nil {
		correction = result.Correction.Notice
	}
	return original, correction, sequence
}

func WriteRegisterCSV(dst io.Writer, roster RegisterReview) error {
	writer := csv.NewWriter(dst)
	if err := writer.Write([]string{
		"case", "label", "scope", "case_date", "known_date", "filed", "clause", "applicable",
		"version", "original_notice", "correction_notice", "original_sequence", "ledger_sequence", "text",
	}); err != nil {
		return err
	}
	sequence := strconv.FormatUint(roster.Sequence, 10)
	for _, file := range roster.Cases {
		c := file.Context
		for _, row := range file.Findings {
			original, correction, originalSeq := sourceColumns(row)
			record := []string{
				file.ID, textCell(file.Label), c.Scope, string(c.On), string(c.Known), string(c.Filed),
				row.Clause, strconv.FormatBool(row.Found), row.Version, original, correction, originalSeq,
				sequence, textCell(row.Text),
			}
			if err := writer.Write(record); err != nil {
				return err
			}
		}
	}
	writer.Flush()
	return writer.Error()
}

func WriteDossierMarkdown(dst io.Writer, dossier Dossier) error {
	counts := Breakdown(dossier)
	var out strings.Builder
	fmt.Fprintf(&out, "# Case %s\n\n", dossier.Case.ID)
	if dossier.Case.Label != "" {
		fmt.Fprintf(&out, "%s\n\n", literal(dossier.Case.Label))
	}
	context := dossier.Case.Context
	fmt.Fprintf(&out, "- Jurisdiction: %s\n- Facts on: %s\n- Public record known by: %s\n- Ledger sequence: %d\n",
		context.Scope, context.On, context.Known, dossier.Sequence)
	if context.Filed != "" {
		fmt.Fprintf(&out, "- Filed on: %s\n", context.Filed)
	}
	fmt.Fprintf(&out, "\n## Results\n\n%d available roots, %d unavailable roots, %d corrected clauses.\n",
		len(counts.ResolvedRoots), len(counts.UnavailableRoots), counts.CorrectedClauses)
	for _, node := range dossier.Findings.Nodes {
		fmt.Fprintf(&out, "\n### %s\n\n", node.Clause)
		if !node.Found {
			out.WriteString("No applicable text.\n")
			continue
		}
		source, correction, _ := sourceColumns(node)
		fmt.Fprintf(&out, "Version %s from %s", node.Version, source)
		if correction != "" {
			fmt.Fprintf(&out, ", corrected by %s", correction)
		}
		fmt.Fprintf(&out, ".\n\n%s\n", literal(node.Text))
		if len(node.RetainedAgainst) > 0 {
			fmt.Fprintf(&out, "\nTransition retained this version against %s.\n", strings.Join(node.RetainedAgainst, ", "))
		}
	}
	if len(dossier.Findings.Edges) > 0 {
		out.WriteString("\n## References\n\n")
		for _, edge := range dossier.Findings.Edges {
			fmt.Fprintf(&out, "- %s → %s (%s)\n", edge.From, edge.To, edge.Status)
		}
	}
	if len(dossier.Notices) > 0 {
		out.WriteString("\n## Gazette sources\n\n")
		for _, document := range dossier.Notices {
			fmt.Fprintf(&out, "- %s (%s, entry %d) %s\n",
				document.ID, document.Published, document.Sequence, literal(document.Title))
		}
	}
	_, err := io.WriteString(dst, out.String())
	return err
}

func literal(value string) string {
	var result strings.Builder
	for _, r := range value {
		switch r {
		case '&':
			result.WriteString("&amp;")
		case '<':
			result.WriteString("&lt;")
		case '>':
			result.WriteString("&gt;")
		case '\\', '`', '*', '_', '{', '}', '[', ']', '(', ')', '#', '+', '-', '!', '|':
			result.WriteRune('\\')
			result.WriteRune(r)
		case '\r', '\n':
			result.WriteRune(' ')
		default:
			result.WriteRune(r)
		}
	}
	return result.String()
}

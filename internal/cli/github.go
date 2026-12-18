package cli

// GitHub Actions output for focus verify: workflow commands that annotate the
// PR diff, and a Markdown summary table appended to $GITHUB_STEP_SUMMARY.

import (
	"fmt"
	"io"
	"os"
	"strings"
)

// maxAnnotationPaths is how many changed paths a drifted annotation names.
// Annotations are meant to point at the file, not reproduce the whole diff.
const maxAnnotationPaths = 3

// writeGitHub renders drifted and errored fixtures as GitHub Actions workflow
// commands. GitHub shows the first 10 error annotations inline; the rest are
// still in the log, and the step summary lists everything.
func writeGitHub(w io.Writer, report *VerifyReport) error {
	for _, item := range report.Results {
		var level, message string
		switch item.Status {
		case statusDrifted:
			level = "error"
			message = "drifted from the chain"
			if paths := summarizeDiffPaths(item.DiffPaths); paths != "" {
				message += ": " + paths
			}
		case statusErrored:
			level = "error"
			message = item.Error
			if message == "" {
				message = "could not be checked"
			}
		default:
			continue
		}
		// The file property is how GitHub attaches the annotation to the
		// fixture in the diff.
		if _, err := fmt.Fprintf(w, "::%s file=%s::%s\n",
			level, escapeGitHubProperty(item.Path), escapeGitHubData(message)); err != nil {
			return err
		}
	}
	return nil
}

// summarizeDiffPaths names the first few changed paths, truncated so a
// large diff cannot exceed the annotation size limit.
func summarizeDiffPaths(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	limit := min(len(paths), maxAnnotationPaths)
	shown := strings.Join(paths[:limit], ", ")
	if len(paths) > limit {
		shown += fmt.Sprintf(" (+%d more)", len(paths)-limit)
	}
	return shown
}

// escapeGitHubData escapes a workflow command's message data: percent,
// carriage return and newline are the characters GitHub parses.
func escapeGitHubData(text string) string {
	text = strings.ReplaceAll(text, "%", "%25")
	text = strings.ReplaceAll(text, "\r", "%0D")
	text = strings.ReplaceAll(text, "\n", "%0A")
	return text
}

// escapeGitHubProperty escapes a workflow command property value. Properties
// additionally treat ':' and ',' as separators.
func escapeGitHubProperty(text string) string {
	text = escapeGitHubData(text)
	text = strings.ReplaceAll(text, ":", "%3A")
	text = strings.ReplaceAll(text, ",", "%2C")
	return text
}

// appendStepSummary writes the Markdown summary to the file named by
// GITHUB_STEP_SUMMARY, if that variable is set. Without the variable it does
// nothing, so local runs stay quiet.
func appendStepSummary(report *VerifyReport) error {
	path := os.Getenv("GITHUB_STEP_SUMMARY")
	if path == "" {
		return nil
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, writeErr := io.WriteString(file, renderStepSummary(report))
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

// renderStepSummary builds the Markdown table plus the drifted and skipped
// fixture lists.
func renderStepSummary(report *VerifyReport) string {
	var b strings.Builder
	b.WriteString("### Focus verify\n\n")
	b.WriteString("| Result | Count |\n| --- | --- |\n")
	fmt.Fprintf(&b, "| Matched | %d |\n", report.Matched)
	fmt.Fprintf(&b, "| Drifted | %d |\n", report.Drifted)
	fmt.Fprintf(&b, "| Skipped | %d |\n", report.Skipped)
	fmt.Fprintf(&b, "| Errored | %d |\n", report.Errored)
	fmt.Fprintf(&b, "| Filtered | %d |\n", report.Filtered)
	fmt.Fprintf(&b, "| Total | %d |\n", report.Total)

	var drifted, skipped []VerifyItemResult
	for _, item := range report.Results {
		switch item.Status {
		case statusDrifted:
			drifted = append(drifted, item)
		case statusSkipped:
			skipped = append(skipped, item)
		}
	}
	if len(drifted) > 0 {
		b.WriteString("\n#### Drifted fixtures\n\n")
		for _, item := range drifted {
			fmt.Fprintf(&b, "- `%s`", item.Path)
			if paths := summarizeDiffPaths(item.DiffPaths); paths != "" {
				fmt.Fprintf(&b, " — %s", paths)
			}
			b.WriteByte('\n')
		}
	}
	if len(skipped) > 0 {
		b.WriteString("\n#### Skipped fixtures\n\n")
		for _, item := range skipped {
			reason := item.Error
			if reason == "" {
				reason = "not checkable"
			}
			fmt.Fprintf(&b, "- `%s` — %s\n", item.Path, reason)
		}
	}
	return b.String()
}

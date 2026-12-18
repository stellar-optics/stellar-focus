package doccheck

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
)

// MarkerInfo holds information about a doccheck marker.
type MarkerInfo struct {
	Marker  string // "test" or "skip"
	Code    string // The Go code block
	Line    int    // Line number (1-indexed) in the source file
	File    string // Source file path
}

// CheckFile parses a markdown file and finds all docmarked code blocks.
func CheckFile(path string) ([]MarkerInfo, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	content := string(raw)
	var results []MarkerInfo

	// Find all ```go blocks that have <!-- doccheck: test --> or <!-- doccheck: skip --> markers
	// Strategy: find marker lines, then find associated code blocks
	lines := strings.Split(content, "\n")

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)

		// Check if this line is a doccheck marker
		if strings.HasPrefix(trimmed, "<!-- doccheck:") && strings.HasSuffix(trimmed, "-->") {
			// Extract marker type
			markerMarker := trimmed[len("<!-- doccheck:"):len(trimmed)-3]
			markerType := strings.TrimSpace(markerMarker)

			// Find the associated ```go block
			code := ""
			foundBlock := false

			for j := i + 1; j < len(lines); j++ {
				blockLine := strings.TrimSpace(lines[j])

				if strings.HasPrefix(blockLine, "```go") {
					foundBlock = true
					continue
				}

				if foundBlock {
					if strings.HasSuffix(blockLine, "```") {
						// End of code block
						break
					}
					code += lines[j] + "\n"
				}
			}

			code = strings.TrimSpace(code)

			// Find the line number (1-indexed)
			lineNum := i + 1

			results = append(results, MarkerInfo{
				Marker: markerType,
				Code:   code,
				Line:   lineNum,
				File:   path,
			})
		}
	}

	return results, nil
}

// CheckAll walks all markdown files and finds docmarked blocks.
func CheckAll(root string) (map[string][]MarkerInfo, error) {
	results := make(map[string][]MarkerInfo)

	filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		if strings.HasSuffix(path, ".md") || strings.HasSuffix(path, ".MD") {
			fileResults, err := CheckFile(path)
			if err != nil {
				return err
			}
			results[path] = fileResults
		}
		return nil
	})

	return results, nil
}

// VetCode checks if the given Go code compiles successfully.
func VetCode(code string) (bool, error) {
	// Parse the code to check for syntax errors
	fset := token.NewFileSet()
	_, err := parser.ParseFile(fset, "", code, parser.ParseComments)
	if err != nil {
		return false, nil // Has errors
	}
	return true, nil // No syntax errors
}

// Report summarizes the check results.
type Report struct {
	TotalFiles      int
	TotalMarkers    int
	Passed          int
	Failed          int
	FilesWithIssues map[string]int // count of failed markers per file
}

// GenerateReport creates a human-readable report of the check results.
func GenerateReport(results map[string][]MarkerInfo) Report {
	report := Report{
		FilesWithIssues: make(map[string]int),
	}

	for file, markers := range results {
		report.TotalFiles++
		report.TotalMarkers += len(markers)

		fileFailed := 0
		for _, marker := range markers {
			// Try to vet the code
			compiles, _ := VetCode(marker.Code)
			if !compiles {
				report.Failed++
				fileFailed++
			} else {
				report.Passed++
			}
		}
		if fileFailed > 0 {
			report.FilesWithIssues[file] = fileFailed
		}
	}

	return report
}

// String returns a string representation of the report.
func (r Report) String() string {
	result := fmt.Sprintf("Doccheck Report\n")
	result += fmt.Sprintf("===============\n\n")
	result += fmt.Sprintf("Total files: %d\n", r.TotalFiles)
	result += fmt.Sprintf("Total markers: %d\n", r.TotalMarkers)
	result += fmt.Sprintf("Passed: %d\n", r.Passed)
	result += fmt.Sprintf("Failed: %d\n", r.Failed)

	if len(r.FilesWithIssues) > 0 {
		result += "\nFiles with failed markers:\n"
		for file, count := range r.FilesWithIssues {
			result += fmt.Sprintf("  - %s: %d markers\n", file, count)
		}
	}

	return result
}

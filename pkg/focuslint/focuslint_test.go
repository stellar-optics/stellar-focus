package focuslint_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/stellar-optics/stellar-focus/pkg/focuslint"
)

func TestAnalyzer(t *testing.T) {
	testdata := analysistest.TestData()
	analysistest.Run(t, testdata, focuslint.Analyzer, "a")
}

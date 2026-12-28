// Command focusvet runs the focuslint analyzer as a go vet tool.
//
//	go build -o focusvet ./cmd/focusvet
//	go vet -vettool=$(pwd)/focusvet ./...
package main

import (
	"golang.org/x/tools/go/analysis/singlechecker"

	"github.com/stellar-optics/stellar-focus/pkg/focuslint"
)

func main() {
	singlechecker.Main(focuslint.Analyzer)
}

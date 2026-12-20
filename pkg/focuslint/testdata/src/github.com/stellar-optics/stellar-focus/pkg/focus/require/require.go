// Package require is a minimal stand-in for the real package
// pkg/focus/require, used only so focuslint's analysistest fixtures can
// import a package at the same path the real analyzer looks for.
package require

import focus "github.com/stellar-optics/stellar-focus/pkg/focus"

func Succeeded(t focus.TB, result focus.Value) {}

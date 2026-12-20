package a

import (
	focus "github.com/stellar-optics/stellar-focus/pkg/focus"
	require "github.com/stellar-optics/stellar-focus/pkg/focus/require"
)

func deferredRequire(t focus.TB, v focus.Value) {
	defer require.Succeeded(t, v) // want `require.Succeeded is deferred or run in a goroutine`
}

func goRequire(t focus.TB, v focus.Value) {
	go require.Succeeded(t, v) // want `require.Succeeded is deferred or run in a goroutine`
}

func directRequire(t focus.TB, v focus.Value) {
	require.Succeeded(t, v)
}

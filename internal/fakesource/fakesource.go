// Package fakesource provides an in-memory capture.Source for tests.
//
// Capture, verify and simulate are the only parts of stellar-focus that
// touch the network, so they are the only parts that need a fake.
// Everything else is already offline by construction.
package fakesource

import (
	"context"
	"fmt"
	"sync"

	protocol "github.com/stellar/go-stellar-sdk/protocols/rpc"

	"github.com/stellar-optics/stellar-focus/pkg/capture"
)

// Source is a scriptable capture.Source.
//
// It is safe for concurrent use, because the batch capture calls it from
// several goroutines at once.
type Source struct {
	// Transactions maps a hash to the records returned for it.
	Transactions map[string][]capture.Record
	// Entries maps a base64 ledger key to the records returned for it.
	Entries map[string][]capture.Record
	// Simulations maps a base64 envelope to the simulation response
	// returned for it.
	Simulations map[string]*protocol.SimulateTransactionResponse
	// Err, when set, is returned by every call, simulating an endpoint that
	// is unreachable.
	Err error
	// SimulationErr, when set, is returned by every simulation, simulating
	// an endpoint that cannot answer a preflight.
	SimulationErr error
	// Passphrase and PassphraseErr configure optional network metadata.
	Passphrase    string
	PassphraseErr error
	// Calls counts fetches, so tests can assert nothing was fetched when
	// nothing should have been.
	Calls int
	// LastSimulateRequest is the request SimulateTransaction most recently
	// received, so a test can assert on fields like AuthMode or
	// ResourceConfig that the response itself does not echo back.
	LastSimulateRequest protocol.SimulateTransactionRequest

	network  string
	endpoint string

	mu sync.Mutex
}

// New returns a fake pointed at a nominal network.
func New(network, endpoint string) *Source {
	return &Source{
		Transactions: map[string][]capture.Record{},
		Entries:      map[string][]capture.Record{},
		Simulations:  map[string]*protocol.SimulateTransactionResponse{},
		network:      network,
		endpoint:     endpoint,
	}
}

// Name implements capture.Source.
func (s *Source) Name() string { return "fake" }

// Network implements capture.Source.
func (s *Source) Network() string { return s.network }

// Endpoint implements capture.Source.
func (s *Source) Endpoint() string { return s.endpoint }

// NetworkPassphrase implements capture.NetworkPassphraseSource.
func (s *Source) NetworkPassphrase(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.PassphraseErr != nil {
		return "", s.PassphraseErr
	}
	return s.Passphrase, nil
}

// Transaction implements capture.Source.
func (s *Source) Transaction(ctx context.Context, hash string) ([]capture.Record, error) {
	s.mu.Lock()
	s.Calls++
	s.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.Err != nil {
		return nil, s.Err
	}

	s.mu.Lock()
	records, ok := s.Transactions[hash]
	s.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("transaction %s: %w", hash, capture.ErrNotFound)
	}
	return records, nil
}

// LedgerEntry implements capture.Source.
func (s *Source) LedgerEntry(ctx context.Context, key string) ([]capture.Record, error) {
	s.mu.Lock()
	s.Calls++
	s.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.Err != nil {
		return nil, s.Err
	}

	s.mu.Lock()
	records, ok := s.Entries[key]
	s.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("ledger key %s: %w", key, capture.ErrNotFound)
	}
	return records, nil
}

// LedgerEntries implements capture.LedgerEntriesSource. It counts one call
// per batch, so tests can assert batching rather than per-key requests.
func (s *Source) LedgerEntries(ctx context.Context, keys []string) (map[string][]capture.Record, error) {
	s.mu.Lock()
	s.Calls++
	s.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.Err != nil {
		return nil, s.Err
	}

	out := make(map[string][]capture.Record, len(keys))
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, key := range keys {
		if records, ok := s.Entries[key]; ok {
			out[key] = records
		} else {
			out[key] = nil
		}
	}
	return out, nil
}

// SimulateTransaction implements simulate.Source, so a suite can preflight a
// transaction offline.
//
// The response is the one canned for the envelope in the request; an
// envelope with no canned response is an error rather than an empty
// simulation, so a test that forgot to set one up fails loudly.
func (s *Source) SimulateTransaction(
	ctx context.Context,
	req protocol.SimulateTransactionRequest,
) (*protocol.SimulateTransactionResponse, error) {
	s.Calls++
	s.LastSimulateRequest = req
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.SimulationErr != nil {
		return nil, s.SimulationErr
	}
	resp, ok := s.Simulations[req.Transaction]
	if !ok {
		return nil, fmt.Errorf("no simulation is canned for that envelope")
	}
	return resp, nil
}

// Events implements capture.EventSource.
func (s *Source) Events(ctx context.Context, filter protocol.EventFilter, startLedger, endLedger uint32) ([]capture.EventRecord, error) {
	s.mu.Lock()
	s.Calls++
	s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.Err != nil {
		return nil, s.Err
	}
	// return empty by default; tests can populate by overriding via embedding not needed.
	return nil, nil
}

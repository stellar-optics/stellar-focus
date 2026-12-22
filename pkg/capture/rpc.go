package capture

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/stellar/go-stellar-sdk/clients/rpcclient"
	protocol "github.com/stellar/go-stellar-sdk/protocols/rpc"
)

// RPCSource captures from a Soroban RPC endpoint.
//
// This is the only type in stellar-focus that opens a network connection.
type RPCSource struct {
	transport  http.RoundTripper
	timeout    time.Duration
	network    string
	endpoint   string
	mu         sync.RWMutex
	passphrase string
}

// NewRPCSource returns a Source backed by Soroban RPC.
func NewRPCSource(network, endpoint string, timeout time.Duration) *RPCSource {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &RPCSource{
		transport: http.DefaultTransport,
		timeout:   timeout,
		network:   network,
		endpoint:  endpoint,
	}
}

// NewRPCSourceWithRetry returns an RPCSource whose HTTP transport automatically
// retries on transient errors (429, 502, 503, 504) using the given RetryConfig.
//
// Use this variant when capturing against public endpoints that rate-limit
// requests. NewRPCSource uses a plain (no-retry) HTTP client.
func NewRPCSourceWithRetry(network, endpoint string, timeout time.Duration, cfg RetryConfig) *RPCSource {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &RPCSource{
		transport: NewRetryTransport(nil, cfg),
		timeout:   timeout,
		network:   network,
		endpoint:  endpoint,
	}
}

// rpcDo runs one RPC call that stops when ctx ends or the timeout passes.
//
// rpcclient sends its HTTP requests without a context, and after a failed call
// waits for them to finish, so a cancelled capture would sit out the whole
// retry backoff. A client per call lets the transport attach ctx; connections
// are still pooled by the shared transport.
func rpcDo[T any](ctx context.Context, s *RPCSource, call func(*rpcclient.Client, context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	client := rpcclient.NewClient(s.endpoint, &http.Client{Transport: contextTransport{ctx, s.transport}})
	//nolint:errcheck // closing only releases this call's client; its result is already in hand.
	defer client.Close()
	return call(client, ctx)
}

// contextTransport sends every request under ctx.
type contextTransport struct {
	ctx  context.Context
	base http.RoundTripper
}

func (t contextTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return t.base.RoundTrip(req.WithContext(t.ctx))
}

// Name implements Source.
func (s *RPCSource) Name() string { return "soroban-rpc" }

// Network implements Source.
func (s *RPCSource) Network() string { return s.network }

// Endpoint implements Source.
func (s *RPCSource) Endpoint() string { return s.endpoint }

// NetworkPassphrase detects and caches the passphrase reported by this RPC
// endpoint. The first successful result is reused for subsequent captures.
func (s *RPCSource) NetworkPassphrase(ctx context.Context) (string, error) {
	s.mu.RLock()
	passphrase := s.passphrase
	s.mu.RUnlock()
	if passphrase != "" {
		return passphrase, nil
	}
	response, err := rpcDo(ctx, s, (*rpcclient.Client).GetNetwork)
	if err != nil {
		return "", fmt.Errorf("rpc getNetwork: %w", err)
	}
	if response.Passphrase == "" {
		return "", fmt.Errorf("rpc getNetwork returned an empty network passphrase")
	}
	s.mu.Lock()
	if s.passphrase == "" {
		s.passphrase = response.Passphrase
	}
	passphrase = s.passphrase
	s.mu.Unlock()
	return passphrase, nil
}

// Close releases the underlying HTTP resources. Each call closes its own
// client, so there is nothing left to do.
func (s *RPCSource) Close() error { return nil }

// Transaction implements Source, returning the envelope, result and meta as
// separate records so each can become its own fixture.
func (s *RPCSource) Transaction(ctx context.Context, hash string) ([]Record, error) {
	resp, err := rpcDo(ctx, s, func(c *rpcclient.Client, ctx context.Context) (protocol.GetTransactionResponse, error) {
		return c.GetTransaction(ctx, protocol.GetTransactionRequest{Hash: hash})
	})
	if err != nil {
		return nil, fmt.Errorf("rpc getTransaction: %w", err)
	}

	if resp.Status == protocol.TransactionStatusNotFound {
		return nil, fmt.Errorf(
			"transaction %s: %w (RPC keeps only recent history, so an older transaction needs an archive)",
			hash, ErrNotFound)
	}

	ledger := resp.Ledger
	var protocol uint32
	if ledger > 0 {
		if p, err := s.Protocol(ctx, ledger); err == nil {
			protocol = p
		}
	}
	var out []Record

	if resp.EnvelopeXDR != "" {
		out = append(out, Record{
			Name:        "envelope",
			Type:        "TransactionEnvelope",
			XDR:         resp.EnvelopeXDR,
			Ledger:      ledger,
			Protocol:    protocol,
			TxHash:      hash,
			Description: fmt.Sprintf("envelope of transaction %s", hash),
		})
	}
	if resp.ResultXDR != "" {
		out = append(out, Record{
			Name:        "result",
			Type:        "TransactionResult",
			XDR:         resp.ResultXDR,
			Ledger:      ledger,
			Protocol:    protocol,
			TxHash:      hash,
			Description: fmt.Sprintf("result of transaction %s (%s)", hash, resp.Status),
		})
	}
	if resp.ResultMetaXDR != "" {
		out = append(out, Record{
			Name:        "meta",
			Type:        "TransactionMeta",
			XDR:         resp.ResultMetaXDR,
			Ledger:      ledger,
			Protocol:    protocol,
			TxHash:      hash,
			Description: fmt.Sprintf("meta of transaction %s", hash),
		})
	}

	if len(out) == 0 {
		return nil, fmt.Errorf("transaction %s returned no XDR payloads", hash)
	}
	return out, nil
}

// ledgerEntriesBatchSize is the Soroban RPC maximum number of keys per
// getLedgerEntries request.
const ledgerEntriesBatchSize = 200

// Protocol implements ProtocolSource using the ledger's header.
func (s *RPCSource) Protocol(ctx context.Context, ledger uint32) (uint32, error) {
	rec, err := s.LedgerHeaderAt(ctx, ledger)
	if err != nil {
		return 0, err
	}
	fields, err := ParseLedgerHeader(rec.XDR)
	if err != nil {
		return 0, err
	}
	return fields.Version, nil
}

// LedgerEntries implements LedgerEntriesSource, fetching keys in chunks of
// 200 and preserving not-found semantics by mapping missing keys to nil.
func (s *RPCSource) LedgerEntries(ctx context.Context, keys []string) (map[string][]Record, error) {
	out := make(map[string][]Record, len(keys))
	for _, key := range keys {
		out[key] = nil
	}
	for start := 0; start < len(keys); start += ledgerEntriesBatchSize {
		end := start + ledgerEntriesBatchSize
		if end > len(keys) {
			end = len(keys)
		}
		chunk := keys[start:end]
		resp, err := rpcDo(ctx, s, func(c *rpcclient.Client, ctx context.Context) (protocol.GetLedgerEntriesResponse, error) {
			return c.GetLedgerEntries(ctx, protocol.GetLedgerEntriesRequest{Keys: chunk})
		})
		if err != nil {
			return nil, fmt.Errorf("rpc getLedgerEntries: %w", err)
		}
		for _, e := range resp.Entries {
			key := e.KeyXDR
			if key == "" && len(chunk) == 1 {
				key = chunk[0]
			}
			idx := len(out[key])
			name := "entry"
			if idx > 0 {
				name = fmt.Sprintf("entry-%d", idx)
			}
			out[key] = append(out[key], Record{
				Name:        name,
				Type:        "LedgerEntryData",
				XDR:         e.DataXDR,
				Ledger:      e.LastModifiedLedger,
				Description: "ledger entry " + key,
			})
		}
	}
	return out, nil
}

// LedgerEntry implements Source, fetching one entry by its base64 LedgerKey.
func (s *RPCSource) LedgerEntry(ctx context.Context, key string) ([]Record, error) {
	resp, err := rpcDo(ctx, s, func(c *rpcclient.Client, ctx context.Context) (protocol.GetLedgerEntriesResponse, error) {
		return c.GetLedgerEntries(ctx, protocol.GetLedgerEntriesRequest{Keys: []string{key}})
	})
	if err != nil {
		return nil, fmt.Errorf("rpc getLedgerEntries: %w", err)
	}
	if len(resp.Entries) == 0 {
		return nil, fmt.Errorf("ledger key %s: %w", key, ErrNotFound)
	}

	out := make([]Record, 0, len(resp.Entries))
	for i, e := range resp.Entries {
		name := "entry"
		if len(resp.Entries) > 1 {
			name = fmt.Sprintf("entry-%d", i)
		}
		entryKey := key
		if e.KeyXDR != "" {
			entryKey = e.KeyXDR
		}
		record, err := ledgerEntryRecord(name, entryKey, e.DataXDR, e.ExtensionXDR, e.LastModifiedLedger, e.LiveUntilLedgerSeq)
		if err != nil {
			return nil, err
		}
		out = append(out, record)
	}
	return out, nil
}

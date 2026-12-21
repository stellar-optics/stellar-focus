package focus_test

import (
	"testing"
	"time"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
)

func buildSEP10Challenge(t *testing.T, serverKP, clientKP *keypair.Full, seq xdr.SequenceNumber, homeDomain, webAuthDomain string, now time.Time, signServer, signClient bool) xdr.TransactionEnvelope {
	t.Helper()

	serverMuxed := xdr.MustMuxedAddress(serverKP.Address())
	clientMuxed := xdr.MustMuxedAddress(clientKP.Address())
	nonce := xdr.DataValue(make([]byte, 64))
	webAuthVal := xdr.DataValue([]byte(webAuthDomain))

	ops := []xdr.Operation{
		{
			SourceAccount: &clientMuxed,
			Body: xdr.OperationBody{
				Type: xdr.OperationTypeManageData,
				ManageDataOp: &xdr.ManageDataOp{
					DataName:  xdr.String64(homeDomain + " auth"),
					DataValue: &nonce,
				},
			},
		},
	}
	if webAuthDomain != "" {
		ops = append(ops, xdr.Operation{
			SourceAccount: &serverMuxed,
			Body: xdr.OperationBody{
				Type: xdr.OperationTypeManageData,
				ManageDataOp: &xdr.ManageDataOp{
					DataName:  "web_auth_domain",
					DataValue: &webAuthVal,
				},
			},
		})
	}

	env := xdr.TransactionEnvelope{
		Type: xdr.EnvelopeTypeEnvelopeTypeTx,
		V1: &xdr.TransactionV1Envelope{
			Tx: xdr.Transaction{
				SourceAccount: serverMuxed,
				Fee:           100,
				SeqNum:        seq,
				Cond: xdr.Preconditions{
					Type: xdr.PreconditionTypePrecondTime,
					TimeBounds: &xdr.TimeBounds{
						MinTime: xdr.TimePoint(now.Add(-time.Minute).Unix()),
						MaxTime: xdr.TimePoint(now.Add(5 * time.Minute).Unix()),
					},
				},
				Operations: ops,
			},
		},
	}

	txHash, err := network.HashTransactionInEnvelope(env, network.TestNetworkPassphrase)
	if err != nil {
		t.Fatalf("HashTransactionInEnvelope() error = %v", err)
	}
	if signServer {
		sig, err := serverKP.SignDecorated(txHash[:])
		if err != nil {
			t.Fatalf("SignDecorated(server) error = %v", err)
		}
		env.V1.Signatures = append(env.V1.Signatures, sig)
	}
	if signClient {
		sig, err := clientKP.SignDecorated(txHash[:])
		if err != nil {
			t.Fatalf("SignDecorated(client) error = %v", err)
		}
		env.V1.Signatures = append(env.V1.Signatures, sig)
	}
	return env
}

func TestAssertSEP10Challenge(t *testing.T) {
	t.Parallel()

	serverKP := keypair.MustRandom()
	clientKP := keypair.MustRandom()
	now := time.Unix(1700000000, 0)

	opts := focus.SEP10ChallengeOptions{
		ServerAccountID:   serverKP.Address(),
		ClientAccountID:   clientKP.Address(),
		HomeDomain:        "example.com",
		WebAuthDomain:     "auth.example.com",
		NetworkPassphrase: network.TestNetworkPassphrase,
		Now:               now,
	}

	t.Run("valid challenge", func(t *testing.T) {
		env := buildSEP10Challenge(t, serverKP, clientKP, 0, "example.com", "auth.example.com", now, true, false)
		if !focus.AssertSEP10Challenge(t, env, opts) {
			t.Fatal("expected valid challenge to pass")
		}
	})

	t.Run("non-zero sequence", func(t *testing.T) {
		rec := &fakeTB{}
		env := buildSEP10Challenge(t, serverKP, clientKP, 1, "example.com", "auth.example.com", now, true, false)
		if focus.AssertSEP10Challenge(rec, env, opts) {
			t.Fatal("expected non-zero sequence to fail")
		}
		if !rec.failed {
			t.Fatal("expected fakeTB to record failure")
		}
	})

	t.Run("missing server signature", func(t *testing.T) {
		rec := &fakeTB{}
		env := buildSEP10Challenge(t, serverKP, clientKP, 0, "example.com", "auth.example.com", now, false, false)
		if focus.AssertSEP10Challenge(rec, env, opts) {
			t.Fatal("expected missing server signature to fail")
		}
		if !rec.failed {
			t.Fatal("expected fakeTB to record failure")
		}
	})

	t.Run("require client signature", func(t *testing.T) {
		clientOpts := opts
		clientOpts.RequireClientSignature = true
		env := buildSEP10Challenge(t, serverKP, clientKP, 0, "example.com", "auth.example.com", now, true, true)
		if !focus.AssertSEP10Challenge(t, env, clientOpts) {
			t.Fatal("expected signed challenge to pass")
		}
	})
}

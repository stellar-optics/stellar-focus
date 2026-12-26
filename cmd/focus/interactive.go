// focus assert — the interactive assertion generator.
//
// The command turns a transaction someone already has — a base64 string from
// a log, a fixture file, a capture — into the focus assertions that describe
// it, so the first draft of a test writes itself.
//
// The flow is deliberately small: decode the base64 XDR with lens, summarise
// it, offer one suggestion per field the transaction actually carries, and
// print the kept ones. Given the transaction's result and meta as well, it
// suggests what they show: the outcome, the events, the return value and the
// balances that moved (see candidates.go). Prompts go to standard error and generated code to
// standard output, so `focus assert … > snippet.go` yields a file of nothing
// but assertions. Nothing here touches the network: decode, summary and the
// assertions behind each suggestion all run locally, exactly as they would
// inside a failing test.
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-xdr-lens/pkg/lens"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

// The names generated code uses for the result and the meta. Only the
// transaction's is configurable, through --var.
const (
	resultVar = "result"
	metaVar   = "meta"
)

// assertOptions holds the command's flags.
type assertOptions struct {
	acceptAll bool
	varName   string
	result    string
	meta      string
}

// newAssertCmd builds the `focus assert` subcommand.
//
// The command is assembled here rather than in internal/cli so the whole
// interactive flow lives in one file; cmd/focus passes it to cli.Execute as
// an extra root command at startup, which keeps internal/cli about fixtures
// (capture, verify) and this file about test authoring.
func newAssertCmd() *cobra.Command {
	var opts assertOptions

	cmd := &cobra.Command{
		Use:   "assert [transaction-xdr|fixture]",
		Short: "Interactively generate focus assertions for a transaction",
		Long: `focus assert decodes a transaction and walks you through the focus
assertions it suggests, printing the ones you keep as paste-ready Go.

Give the transaction as base64 XDR or as the path of a golden fixture, or
press Enter at the prompt and paste it. Prompts are written to standard error
and generated code to standard output, so the output can go straight into a
test file:

  focus assert AAAA… --var tx > assertions.txt

Beyond the envelope's own fields, each operation focus has a typed assertion
for gets one: payment, create account, change trust, the DEX offers, and for a
contract call its arguments, resource limits, footprint and authorizations.

--result and --meta take the rest of the transaction, also as base64 or a
fixture path. A result adds the outcome and each operation's result code; a
meta adds the contract events, the return value and every balance that moved.
Generated code calls them result and meta.

Every suggestion is run against the input before it is offered, so what is
printed passes as it stands.

Each suggestion shows the exact call it generates. Keep it with y or just
Enter, drop it with n, keep everything left with a, stop with q. When input
ends — a pipe ran dry or Ctrl-D — the remaining suggestions are kept.

Everything runs offline: lens decodes the transaction and pkg/focus
summarises it locally; no network call is made.`,
		Example: `  # Walk through the suggestions for a transaction
  focus assert AAAA…  # Emit every suggestion without prompting
  focus assert AAAA… --all --var env

  # Everything a captured transaction shows
  focus assert testdata/envelope.golden.json --all \
    --result testdata/result.golden.json --meta testdata/meta.golden.json`,
		Args:          cobra.MaximumNArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAssert(cmd, args, opts)
		},
	}

	cmd.Flags().BoolVarP(&opts.acceptAll, "all", "a", false,
		"keep every suggestion without prompting")
	cmd.Flags().StringVar(&opts.varName, "var", "tx",
		"variable name the generated assertions refer to the transaction by")
	cmd.Flags().StringVar(&opts.result, "result", "",
		"the transaction's result, as base64 XDR or a fixture path")
	cmd.Flags().StringVar(&opts.meta, "meta", "",
		"the transaction's meta, as base64 XDR or a fixture path")
	return cmd
}

// runAssert is the command body: pick the payload, decode it, build the
// suggestions, walk the user through them, print what was kept.
func runAssert(cmd *cobra.Command, args []string, opts assertOptions) error {
	if !isGoIdentifier(opts.varName) {
		return fmt.Errorf("--var must be a Go identifier, got %q", opts.varName)
	}
	if (opts.result != "" && opts.varName == resultVar) || (opts.meta != "" && opts.varName == metaVar) {
		return fmt.Errorf("--var %s is the name generated code gives --%s; choose another",
			opts.varName, opts.varName)
	}

	stdout := cmd.OutOrStdout()
	stderr := cmd.ErrOrStderr()
	in := bufio.NewReader(cmd.InOrStdin())

	payload, err := transactionPayload(in, stderr, args)
	if err != nil {
		return err
	}

	decoded, err := readInput(payload, "TransactionEnvelope")
	if err != nil {
		return fmt.Errorf("reading the transaction: not a valid TransactionEnvelope: %w", err)
	}
	summary, err := lens.Explain(decoded)
	if err != nil {
		return fmt.Errorf("reading the transaction: %w", err)
	}
	env, ok := decoded.Raw.(*xdr.TransactionEnvelope)
	if !ok {
		return fmt.Errorf("internal: decoded a %T, want a TransactionEnvelope", decoded.Raw)
	}

	offered := buildCandidates(summary, env, opts.varName)
	offered = append(offered, operationCandidates(env, opts.varName)...)
	inputs := map[input]focus.Value{inputTransaction: decoded}

	if opts.result != "" {
		result, err := readInput(opts.result, "TransactionResult")
		if err != nil {
			return fmt.Errorf("reading the result: %w", err)
		}
		outcome, err := lens.Explain(result)
		if err != nil {
			return fmt.Errorf("reading the result: %w", err)
		}
		// A result lists no operations when the transaction failed before
		// running any, so only a different count shows a mix-up.
		if n := len(outcome.Operations); n > 0 && n != len(summary.Operations) {
			return fmt.Errorf("the result is for a transaction of %d operation(s), but this one has %d; "+
				"they are not the same transaction", n, len(summary.Operations))
		}
		inputs[inputResult] = result
		offered = append(offered, resultCandidates(outcome)...)
	}
	if opts.meta != "" {
		meta, err := readInput(opts.meta, "TransactionMeta")
		if err != nil {
			return fmt.Errorf("reading the meta: %w", err)
		}
		inputs[inputMeta] = meta
		offered = append(offered, metaCandidates(meta)...)
	}

	candidates, dropped := holding(offered, inputs)
	for _, title := range dropped {
		fmt.Fprintf(stderr, "Left out %q: the assertion does not hold for this input.\n", title)
	}
	if len(candidates) == 0 {
		return errors.New("the transaction carries nothing to assert")
	}

	if summary.Headline != "" {
		fmt.Fprintln(stderr, summary.Headline)
	}
	fmt.Fprintf(stderr, "%d suggestion(s) below; generated code goes to stdout.\n",
		len(candidates))

	accepted := candidates
	if !opts.acceptAll {
		var err error
		accepted, err = selectSuggestions(in, stderr, candidates)
		if err != nil {
			return err
		}
		// The last prompt has no trailing newline of its own.
		fmt.Fprintln(stderr)
	}

	for _, c := range accepted {
		fmt.Fprintln(stdout, c.snippet)
	}
	fmt.Fprintf(stderr, "Generated %d of %d suggested assertion(s).\n",
		len(accepted), len(candidates))
	return nil
}

// readInput decodes an argument that is either base64 XDR or a path to a file
// holding it: a golden fixture in any format, or the bare base64.
func readInput(arg, typeName string) (*lens.Value, error) {
	arg = strings.TrimSpace(arg)

	// Base64 has no dot and a fixture name always does, so an argument with
	// one is a path even when nothing is there, and the error can say so.
	info, statErr := os.Stat(arg)
	if statErr != nil || info.IsDir() {
		if filepath.Ext(arg) != "" || (statErr == nil && info.IsDir()) {
			if statErr == nil {
				statErr = fmt.Errorf("%s is a directory", arg)
			}
			return nil, fmt.Errorf("reading a %s fixture: %w", typeName, statErr)
		}
		return lens.DecodeAs(arg, typeName)
	}

	content, err := golden.ReadFile(arg)
	if err != nil {
		return nil, err
	}
	if decoded, err := lens.DecodeAs(strings.TrimSpace(string(content)), typeName); err == nil {
		return decoded, nil
	}
	fixture, err := golden.Load(arg)
	if err != nil {
		return nil, err
	}
	if fixture.Type != typeName {
		return nil, fmt.Errorf("%s holds a %s, want a %s", arg, fixture.Type, typeName)
	}
	return lens.DecodeAs(fixture.XDR, typeName)
}

// transactionPayload picks the transaction to decode: the positional
// argument when one was given, otherwise the first line pasted at the
// prompt.
func transactionPayload(in *bufio.Reader, stderr io.Writer, args []string) (string, error) {
	if len(args) == 1 {
		payload := strings.TrimSpace(args[0])
		if payload == "" {
			return "", errors.New("the transaction argument is empty")
		}
		return payload, nil
	}

	fmt.Fprint(stderr, "Transaction base64 (paste and press Enter): ")
	line, err := readLine(in)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("reading the transaction: %w", err)
	}
	if line == "" {
		return "", errors.New("no transaction given: pass the base64 XDR as an " +
			"argument, or paste it at the prompt")
	}
	return line, nil
}

// selectSuggestions shows each suggestion in turn and asks whether to keep
// it.
//
// y or an empty line keeps, n drops, a keeps everything left, q stops.
// When input ends — the answers ran out, or stdin closed — the remaining
// suggestions are kept, so a scripted prefix of answers still yields the
// whole file rather than a truncated one. Prompts go to stderr; stdout
// stays reserved for generated code.
func selectSuggestions(in *bufio.Reader, stderr io.Writer, candidates []candidate) ([]candidate, error) {
	var accepted []candidate
	for i, c := range candidates {
		fmt.Fprintf(stderr, "\n[%d/%d] %s\n      %s\n",
			i+1, len(candidates), c.title, c.snippet)
	prompt:
		for {
			fmt.Fprint(stderr, "  keep? [Y/n/a/q] ")
			line, err := readLine(in)
			if err != nil && !errors.Is(err, io.EOF) {
				return accepted, fmt.Errorf("reading your answer: %w", err)
			}
			eof := errors.Is(err, io.EOF)

			answer, answered := parseAnswer(line)
			if !answered {
				if eof {
					return append(accepted, candidates[i:]...), nil
				}
				fmt.Fprintln(stderr, "  please answer y, n, a or q")
				continue
			}

			if answer == answerAll {
				return append(accepted, candidates[i:]...), nil
			}
			if answer == answerQuit {
				return accepted, nil
			}
			if answer == answerYes {
				accepted = append(accepted, c)
			}
			if eof {
				return append(accepted, candidates[i+1:]...), nil
			}
			// The question is answered; move to the next suggestion.
			break prompt
		}
	}
	return accepted, nil
}

// buildCandidates turns a decoded transaction into the assertions worth
// suggesting.
//
// Optional fields — memo, fee-bump wrapper, time and ledger bounds — are
// offered only when the transaction actually carries them: suggesting
// AssertMemo for a memo-less transaction would be noise the user has to
// answer no to.
func buildCandidates(s *lens.Summary, env *xdr.TransactionEnvelope, varName string) []candidate {
	var out []candidate
	add := func(title, snippet string, check func(focus.TB, focus.Value) bool) {
		out = append(out, candidate{title: title, snippet: snippet, check: check})
	}

	if s.Source != "" {
		add("source account",
			fmt.Sprintf("focus.AssertSourceAccount(t, %s, %q)", varName, s.Source),
			func(t focus.TB, tx focus.Value) bool {
				return focus.AssertSourceAccount(t, tx, s.Source)
			})
	}

	add("fee",
		fmt.Sprintf("focus.AssertFee(t, %s, %d)", varName, s.Fee),
		func(t focus.TB, tx focus.Value) bool {
			return focus.AssertFee(t, tx, s.Fee)
		})

	add("sequence number",
		fmt.Sprintf("focus.AssertSequence(t, %s, %d)", varName, s.SeqNum),
		func(t focus.TB, tx focus.Value) bool {
			return focus.AssertSequence(t, tx, s.SeqNum)
		})

	if s.Memo != "" {
		add("memo",
			fmt.Sprintf("focus.AssertMemo(t, %s, %q)", varName, s.Memo),
			func(t focus.TB, tx focus.Value) bool {
				return focus.AssertMemo(t, tx, s.Memo)
			})
	}

	add("operation count",
		fmt.Sprintf("focus.AssertOperationCount(t, %s, %d)", varName, len(s.Operations)),
		func(t focus.TB, tx focus.Value) bool {
			return focus.AssertOperationCount(t, tx, len(s.Operations))
		})

	if len(s.Operations) > 0 {
		types := make([]string, 0, len(s.Operations))
		for _, op := range s.Operations {
			types = append(types, op.Type)
		}
		quoted := make([]string, 0, len(types))
		for _, opType := range types {
			quoted = append(quoted, fmt.Sprintf("%q", opType))
		}
		add("operation types",
			fmt.Sprintf("focus.AssertOperationTypes(t, %s, %s)", varName, strings.Join(quoted, ", ")),
			func(t focus.TB, tx focus.Value) bool {
				return focus.AssertOperationTypes(t, tx, types...)
			})
	}

	add("signature count",
		fmt.Sprintf("focus.AssertSignatureCount(t, %s, %d)", varName, s.SignatureCt),
		func(t focus.TB, tx focus.Value) bool {
			return focus.AssertSignatureCount(t, tx, s.SignatureCt)
		})

	if s.FeeBumpSource != "" {
		add("fee-bump wrapper",
			fmt.Sprintf("focus.AssertFeeBump(t, %s, true)", varName),
			func(t focus.TB, tx focus.Value) bool {
				return focus.AssertFeeBump(t, tx, true)
			})
	}

	if tb := env.TimeBounds(); tb != nil {
		minTime, maxTime := int64(tb.MinTime), int64(tb.MaxTime)
		add("time bounds",
			fmt.Sprintf("focus.AssertTimeboundsValid(t, %s, %d, %d)", varName, minTime, maxTime),
			func(t focus.TB, tx focus.Value) bool {
				return focus.AssertTimeboundsValid(t, tx, minTime, maxTime)
			})
	}

	if lb := env.LedgerBounds(); lb != nil {
		minLedger, maxLedger := uint32(lb.MinLedger), uint32(lb.MaxLedger)
		add("ledger bounds",
			fmt.Sprintf("focus.AssertLedgerboundsValid(t, %s, %d, %d)", varName, minLedger, maxLedger),
			func(t focus.TB, tx focus.Value) bool {
				return focus.AssertLedgerboundsValid(t, tx, minLedger, maxLedger)
			})
	}

	return out
}

// answer is one response to a keep prompt.
type answer int

const (
	answerYes answer = iota
	answerNo
	answerAll
	answerQuit
)

// parseAnswer reads a keep response. An empty line is yes — the prompt
// shows [Y/n/a/q] — so pressing Enter simply takes the suggestion.
func parseAnswer(line string) (answer, bool) {
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "", "y", "yes":
		return answerYes, true
	case "n", "no":
		return answerNo, true
	case "a", "all":
		return answerAll, true
	case "q", "quit":
		return answerQuit, true
	}
	return 0, false
}

// readLine reads one input line with the newline and surrounding space
// trimmed. It returns io.EOF — alongside whatever partial line came before
// it — when input ends.
func readLine(in *bufio.Reader) (string, error) {
	line, err := in.ReadString('\n')
	return strings.TrimSpace(line), err
}

// isGoIdentifier reports whether s can name a Go variable: a letter or
// underscore followed by letters, digits or underscores, and not nothing but
// underscores — the blank identifier names nothing, and a generated
// assertion that reads focus.AssertFee(t, _, 100) would not compile.
func isGoIdentifier(s string) bool {
	if s == "" || strings.Trim(s, "_") == "" {
		return false
	}
	for i, r := range s {
		if r == '_' || unicode.IsLetter(r) {
			continue
		}
		if i > 0 && unicode.IsDigit(r) {
			continue
		}
		return false
	}
	return true
}

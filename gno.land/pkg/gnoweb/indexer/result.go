package indexer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Result is a transaction as its signer wants to hear about it once it is
// in a block: what it cost and, when it failed, why.
type Result struct {
	Tx
	GasFee struct {
		Amount int64  `json:"amount"`
		Denom  string `json:"denom"`
	} `json:"gas_fee"`
	Response struct {
		Error string `json:"error"`
		Log   string `json:"log"`
	} `json:"response"`
}

const resultFields = txFields + `
	gas_fee { amount denom }
	response { error log }`

// Reason is the chain's one-line reason for a failure: a realm's panic
// message, "out of gas error". A panic the node recovered outside the VM,
// such as an argument that does not parse, is only "internal error", and the
// first line of its log names it. The rest of the log, a stack trace with
// the node's file paths, is never returned.
func (r *Result) Reason() string {
	if r.Response.Error == "internal error" {
		line, _, _ := strings.Cut(r.Response.Log, "\n")
		if why, ok := strings.CutPrefix(line, "recovered: "); ok {
			return why
		}
	}
	return r.Response.Error
}

// Calls reports whether the transaction calls pkgPath's fn, from caller, or
// from anyone when caller is empty.
func (r *Result) Calls(caller, pkgPath, fn string) bool {
	return slices.ContainsFunc(r.Messages, func(m Message) bool {
		v := m.Value
		return m.Type() == "MsgCall" && v.PkgPath == pkgPath && v.Func == fn && (caller == "" || v.Caller == caller)
	})
}

// CallWindow is how many blocks above its start CallAfter looks. It bounds
// the query whatever start a caller names.
const CallWindow = 1000

// CallAfter returns caller's first call to pkgPath's fn in the CallWindow
// blocks above after, or ErrNotFound.
func (c *Client) CallAfter(ctx context.Context, caller, pkgPath, fn string, after int) (*Result, error) {
	where := msgFilter("MsgCall", fmt.Sprintf(`caller: { eq: %s } pkg_path: { eq: %s } func: { eq: %s }`,
		gqlString(caller), gqlString(pkgPath), gqlString(fn)))
	q := fmt.Sprintf(`{ getTransactions(
		where: { %s %s }
		order: { heightAndIndex: ASC }
	) { %s } }`, heightBand(after, after+CallWindow), where, resultFields)

	var out struct {
		Txs []Result `json:"getTransactions"`
	}
	// Unrecorded, like the band walks: the size of the answer is the
	// caller's choice, since anyone can pack a failing transaction with
	// matching messages, and must not close the indexer to every reader.
	err := c.query(ctx, q, &out, false)
	if err != nil && !errors.Is(err, ErrTooLarge) {
		return nil, err
	}
	// Re-checked: tx-indexer lets a message it could not decode through a
	// filter on value (see recent). A capped page holds the band's first
	// rows, so its first match is still the answer.
	i := slices.IndexFunc(out.Txs, func(tx Result) bool { return tx.Calls(caller, pkgPath, fn) })
	switch {
	case i >= 0:
		return &out.Txs[i], nil
	case err != nil:
		return nil, err
	}
	return nil, fmt.Errorf("call %w", ErrNotFound)
}

// ResultByHash looks up a single transaction, with its cost and outcome.
func (c *Client) ResultByHash(ctx context.Context, hash string) (*Result, error) {
	return byHash[Result](ctx, c, hash, resultFields)
}

// byHash looks up a single transaction, selecting fields into a T.
func byHash[T any](ctx context.Context, c *Client, hash, fields string) (*T, error) {
	var out struct {
		Txs []T `json:"getTransactions"`
	}
	q := fmt.Sprintf(`{ getTransactions(where: { hash: { eq: %s } }) { %s } }`,
		gqlString(hash), fields)
	if err := c.Query(ctx, q, &out); err != nil {
		return nil, err
	}
	if len(out.Txs) == 0 {
		return nil, fmt.Errorf("transaction %w: %s", ErrNotFound, hash)
	}
	return &out.Txs[0], nil
}

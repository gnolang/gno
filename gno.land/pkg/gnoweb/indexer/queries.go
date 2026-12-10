package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Tx is the subset this package selects. Never file bodies: a deploy carries
// its whole source, and a page of them is megabytes.
type Tx struct {
	Hash     string    `json:"hash"`
	Height   int       `json:"block_height"`
	Success  bool      `json:"success"`
	GasUsed  int       `json:"gas_used"`
	Messages []Message `json:"messages"`
}

// Message flattens the MessageValue union; Type names the populated group.
type Message struct {
	Value struct {
		Type    string `json:"__typename"`
		Caller  string `json:"caller"`
		PkgPath string `json:"pkg_path"`
		Func    string `json:"func"`
		Creator string `json:"creator"`
		From    string `json:"from_address"`
		To      string `json:"to_address"`
		Amount  string `json:"amount"`
		Package *struct {
			Path string `json:"path"`
		} `json:"package"`
	} `json:"value"`
}

// Type reports the message kind, e.g. "MsgCall".
func (m Message) Type() string { return m.Value.Type }

// Path reports the package a message acts on, when it names one.
func (m Message) Path() string {
	if m.Value.PkgPath != "" {
		return m.Value.PkgPath
	}
	if m.Value.Package != nil {
		return m.Value.Package.Path
	}
	return ""
}

// Signer reports the authoring address, whatever the kind calls it.
func (m Message) Signer() string {
	switch {
	case m.Value.Caller != "":
		return m.Value.Caller
	case m.Value.Creator != "":
		return m.Value.Creator
	default:
		return m.Value.From
	}
}

// txFields is shared so the queries cannot drift, and is free of
// `files { body }`.
const txFields = `
	hash
	success
	block_height
	gas_used
	messages {
		value {
			__typename
			... on MsgCall { caller pkg_path func }
			... on MsgAddPackage { creator package { path } }
			... on MsgRun { caller package { path } }
			... on BankMsgSend { from_address to_address amount }
		}
	}`

// heightTTL: every windowed query needs the tip, and without reuse each one
// costs two round trips.
const heightTTL = 5 * time.Second

// LatestBlockHeight returns the chain tip, cached briefly. It doubles as the
// freshness stamp, so a panel can say how far behind the indexer is.
func (c *Client) LatestBlockHeight(ctx context.Context) (int, error) {
	if height, ok := c.cachedTip(); ok {
		return height, nil
	}

	ch := c.tipGroup.DoChan("tip", func() (any, error) {
		// Re-check under the group: the caller that won the race has already
		// stored a fresh value by the time the others get here.
		if height, ok := c.cachedTip(); ok {
			return height, nil
		}

		// Detached from whichever request started it: singleflight has no
		// context, so the leader's would cancel every follower's answer.
		// No deadline of its own either: one armed next to the client's
		// equal timeout always fires first and reads as the caller giving
		// up, so a hung indexer would never open the breaker.
		fetchCtx := context.WithoutCancel(ctx)

		var out struct {
			LatestBlockHeight int `json:"latestBlockHeight"`
		}
		if err := c.Query(fetchCtx, `{ latestBlockHeight }`, &out); err != nil {
			return 0, err
		}

		c.tipMu.Lock()
		c.tip, c.tipAt = out.LatestBlockHeight, time.Now()
		c.tipMu.Unlock()
		return out.LatestBlockHeight, nil
	})

	// Each caller waits on its own deadline, not the leader's.
	select {
	case res := <-ch:
		if res.Err != nil {
			return 0, res.Err
		}
		return res.Val.(int), nil
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

// cachedTip returns the cached chain tip while it is still fresh.
func (c *Client) cachedTip() (int, bool) {
	c.tipMu.Lock()
	defer c.tipMu.Unlock()
	if c.tip > 0 && time.Since(c.tipAt) < heightTTL {
		return c.tip, true
	}
	return 0, false
}

// TxByHash looks up a single transaction.
func (c *Client) TxByHash(ctx context.Context, hash string) (*Tx, error) {
	var out struct {
		Txs []Tx `json:"getTransactions"`
	}
	q := fmt.Sprintf(`{ getTransactions(where: { hash: { eq: %s } }) { %s } }`,
		gqlString(hash), txFields)
	if err := c.Query(ctx, q, &out); err != nil {
		return nil, err
	}
	if len(out.Txs) == 0 {
		return nil, fmt.Errorf("transaction %w: %s", ErrNotFound, hash)
	}
	return &out.Txs[0], nil
}

// RecentByPackage returns the most recent transactions touching a package,
// either calling into it or deploying it.
func (c *Client) RecentByPackage(ctx context.Context, pkgPath string, limit int) ([]Tx, error) {
	p := gqlString(pkgPath)
	where := anyOf(
		msgFilter("MsgCall", `pkg_path: { eq: `+p+` }`),
		msgFilter("MsgAddPackage", `package: { path: { eq: `+p+` } }`),
	)
	return c.recent(ctx, where, limit, func(m Message) bool {
		return (m.Type() == "MsgCall" || m.Type() == "MsgAddPackage") && m.Path() == pkgPath
	})
}

// RecentByAddress returns the most recent transactions an address took part
// in, as caller, deployer, sender or recipient.
func (c *Client) RecentByAddress(ctx context.Context, addr string, limit int) ([]Tx, error) {
	a := gqlString(addr)
	eq := `{ eq: ` + a + ` }`
	where := anyOf(
		msgFilter("MsgCall", `caller: `+eq),
		msgFilter("MsgAddPackage", `creator: `+eq),
		msgFilter("MsgRun", `caller: `+eq),
		msgFilter("BankMsgSend", `from_address: `+eq),
		msgFilter("BankMsgSend", `to_address: `+eq),
	)
	return c.recent(ctx, where, limit, func(m Message) bool {
		v := m.Value
		switch m.Type() {
		case "MsgCall", "MsgRun":
			return v.Caller == addr
		case "MsgAddPackage":
			return v.Creator == addr
		case "BankMsgSend":
			return v.From == addr || v.To == addr
		}
		return false
	})
}

// Deploys returns the deploy history of a package, newest first.
func (c *Client) Deploys(ctx context.Context, pkgPath string, limit int) ([]Tx, error) {
	where := msgFilter("MsgAddPackage", `package: { path: { eq: `+gqlString(pkgPath)+` } }`)
	return c.recent(ctx, where, limit, func(m Message) bool {
		return m.Type() == "MsgAddPackage" && m.Path() == pkgPath
	})
}

// SourceContains matches a substring over every deployed file body — the
// most expensive query tx-indexer answers. Deployed source, not rendered
// output: nothing indexes what Render() prints.
//
// A non-empty author narrows the match on the indexer's side, to deploys
// whose creator is that address or whose path sits in that namespace.
// Filtering the capped answer instead would miss an author's older packages
// whenever newer matches by others fill the page.
func (c *Client) SourceContains(ctx context.Context, text, author string, limit int) ([]Tx, error) {
	// tx-indexer evaluates `like` as a Go regular expression, and one that
	// does not compile matches nothing: quoting keeps `Render(` or `a.b` a
	// plain substring.
	filter := fmt.Sprintf(`package: { files: { body: { like: %s } } }`,
		gqlString(regexp.QuoteMeta(text)))
	if author != "" {
		a := regexp.QuoteMeta(author)
		filter += " " + anyOf(
			`creator: { like: `+gqlString(`(?i)^`+a+`$`)+` }`,
			`package: { path: { like: `+gqlString(`(?i)^[^/]+/[^/]+/`+a+`(/|$)`)+` } }`,
		)
	}
	return c.recent(ctx, msgFilter("MsgAddPackage", filter), limit, isDeploy)
}

// DeploysImporting returns the newest deploys whose source holds pkgPath as
// a Go string literal, interpreted ("…") or raw (`…`), which is how an import
// names it. A bare substring would also match gno.land/r/demo/foobar, and the
// gnomod.toml of every gno.land/r/demo/foo/<sub>.
//
// A transaction matches when any package it deploys matches, and comes back
// whole: the caller keeps the deploy messages and still cannot tell which of
// a batch matched.
func (c *Client) DeploysImporting(ctx context.Context, pkgPath string, limit int) ([]Tx, error) {
	return c.recent(ctx, quotingFilter(pkgPath), limit, isDeploy)
}

// quotingFilter is the where clause for a deploy whose source holds pkgPath as
// a Go string literal. `like` is a Go regexp: the delimiters keep a path from
// matching inside a longer one, and QuoteMeta keeps its dots literal.
func quotingFilter(pkgPath string) string {
	literal := "[\"`]" + regexp.QuoteMeta(pkgPath) + "[\"`]"
	return msgFilter("MsgAddPackage", `package: { files: { body: { like: `+gqlString(literal)+` } } }`)
}

// typeURLs names each message kind this package filters on as tx-indexer does.
var typeURLs = map[string]string{
	"MsgCall":       "exec",
	"MsgAddPackage": "add_package",
	"MsgRun":        "run",
	"BankMsgSend":   "send",
}

// msgFilter is a where clause on one kind of message. tx-indexer lets a message
// it could not decode through any filter on value (see recent), but not one on
// typeUrl: on gno.land, 25 of the 26 rows wugnot's deploy filter gets on value
// alone are session messages.
func msgFilter(kind, fields string) string {
	return fmt.Sprintf(`messages: { typeUrl: { eq: %s } value: { %s: { %s } } }`, gqlString(typeURLs[kind]), kind, fields)
}

// anyOf is a where clause matching a row that any of clauses matches.
func anyOf(clauses ...string) string {
	return `_or: [ { ` + strings.Join(clauses, ` } { `) + ` } ]`
}

// isDeploy matches a deploy whose source the indexer filtered on: the body is
// not selected, so the type is all a row can be checked against.
func isDeploy(m Message) bool { return m.Type() == "MsgAddPackage" }

// Block returns one block's header fields.
func (c *Client) Block(ctx context.Context, height int) (*Block, error) {
	var out struct {
		Blocks []Block `json:"getBlocks"`
	}
	q := fmt.Sprintf(`{ getBlocks(where: { height: { eq: %d } }) {
		hash height chain_id time num_txs
	} }`, height)
	if err := c.Query(ctx, q, &out); err != nil {
		return nil, err
	}
	if len(out.Blocks) == 0 {
		return nil, fmt.Errorf("block %w: %d", ErrNotFound, height)
	}
	return &out.Blocks[0], nil
}

// Block is a block header.
type Block struct {
	Hash    string    `json:"hash"`
	Height  int       `json:"height"`
	ChainID string    `json:"chain_id"`
	Time    time.Time `json:"time"`
	NumTxs  int       `json:"num_txs"`
}

// Window sizes. getTransactions takes only `where` and `order`, so height is
// the only way to bound a query. Start narrow: overshooting costs a payload
// that grows with the chain's density, undershooting one more round trip.
const (
	initialWindow = 2000
	windowGrowth  = 8
	// A quiet package has nothing to find at any width, and a reader waits.
	maxWindowSteps = 4

	// scanMargin doubles a band's predicted scan: on gnoland1 one band
	// scanned in 0.35 s and in 0.88 s in back-to-back runs, and a band
	// started in vain costs the indexer its whole scan and the reader the
	// client's timeout, where one skipped costs older rows.
	scanMargin = 2
)

// ErrPartial reports that a walk stopped short of genesis with fewer rows
// than asked for: the rows returned are the newest, and older ones may exist
// below the lowest band searched. It is not a failure, and the rows travel
// with it.
var ErrPartial = errors.New("searched the most recent blocks only")

// recent walks DESC over successive height bands until it has `need` rows,
// reaches genesis, or runs out of steps. Running out of steps, or of time
// (the request timeout or the caller's deadline), with fewer than `need`
// rows returns them with ErrPartial:
// an empty deploy history must not read as "never deployed". So does a band
// failing after one completed, zero rows included: the bands above it were
// searched, and an empty account must not read as "timed out" (#6510).
//
// Bands, not widening windows: a window restarted from the tip each step, so
// step n re-scanned everything steps 1..n-1 had already covered and
// re-serialized the rows they had already returned. Each band picks up where
// the previous one stopped, and since bands walk from the tip downwards the
// concatenation is still DESC.
//
// match re-checks each row against the filter in where, which tx-indexer does
// not apply to a message it could not decode (see aggregates.go): on onyx in
// October 2026, every row of one package's deploy history was a session
// message. Rows are dropped before they count towards need, so the walk goes
// on until it has real ones.
func (c *Client) recent(ctx context.Context, where string, need int, match func(Message) bool) ([]Tx, error) {
	if need <= 0 {
		return nil, nil
	}
	head, err := c.LatestBlockHeight(ctx)
	if err != nil {
		return nil, err
	}

	var (
		found []Tx
		upper = head + 1 // exclusive: the band below starts here
		width = initialWindow
		lower = upper // lowest height searched, exclusive
	)
	// partial returns what was found, flagged when it may not be all of it.
	partial := func(rows []Tx) ([]Tx, error) {
		rows = trim(rows, need)
		if len(rows) < need && lower > 0 {
			return rows, ErrPartial
		}
		return rows, nil
	}
	// base is the fastest round trip so far, what any band costs whatever
	// its width (latency, TLS); took is the last full band's.
	var base, took time.Duration
	for step := 0; step < maxWindowSteps; step, width = step+1, width*windowGrowth {
		// A band nobody will see costs the indexer its full scan all the
		// same, so do not start one predicted to outlive the request's
		// timeout or the caller's deadline: base, plus the last band's time
		// above it scaled by the growth in width and by scanMargin. Cost
		// follows rows, not blocks, so a band denser than the last can
		// still overrun; it then ends the walk as a partial below. A wait
		// for a slot counts in took, so under load the walk sheds bands.
		if step > 0 {
			left := time.Duration(math.MaxInt64)
			if c.http.Timeout > 0 {
				left = c.http.Timeout
			}
			if dl, ok := ctx.Deadline(); ok {
				left = min(left, time.Until(dl))
			}
			if base+(took-base)*windowGrowth*scanMargin > left {
				break
			}
		}

		bandLower := max(upper-1-width, 0)

		// `gt` excludes its bound, so the bottom band carries none: a chain
		// launched with packages at genesis keeps them at height 0.
		bounds := fmt.Sprintf(`block_height: { gt: %d, lt: %d }`, bandLower, upper)
		if bandLower == 0 {
			bounds = fmt.Sprintf(`block_height: { lt: %d }`, upper)
		}

		var out struct {
			Txs []Tx `json:"getTransactions"`
		}
		q := fmt.Sprintf(`{ getTransactions(
			where: { %s %s }
			order: { heightAndIndex: DESC }
		) { %s } }`, bounds, where, txFields)

		// keep adds this band's rows. A capped page may have ended inside the
		// block this band starts at, which it reads whole: those rows give way
		// to its answer, if it has one.
		keep := func() {
			if len(out.Txs) == 0 {
				return
			}
			found = slices.DeleteFunc(found, func(tx Tx) bool { return tx.Height < upper })
			found = append(found, keepMatching(out.Txs, match)...)
		}

		// Unrecorded: a wide band outliving the client's timeout describes
		// the band, not the indexer. The tip fetch above, which every
		// windowed search makes first, is the health signal.
		start := time.Now()
		err := c.query(ctx, q, &out, false)
		took = time.Since(start)
		if step == 0 || took < base {
			base = took
		}
		switch {
		case err == nil:
		case errors.Is(err, ErrTooLarge):
			// The answer, not a failure: the walk is DESC, so the rows kept
			// before the cap are the newest in this band. Its lower part was
			// not searched, so the next band starts there: rows the match
			// drops may be all the cap kept. At the page's lowest block, read
			// again whole, as an older tx-indexer ends a page inside a block.
			// Its time is the cap's, not the width's, and the walk must go
			// on: the next band is predicted at base alone.
			took = base
			bandLower = upper - 1
			if n := len(out.Txs); n > 0 {
				bandLower = max(out.Txs[n-1].Height, 1)
			}
			if bandLower+1 >= upper {
				// The next band would be this one: heights cannot page past
				// a block filling the cap.
				lower = max(upper-1, 1)
				keep()
				return partial(found)
			}
		default:
			// A first band failing searched nothing: an error, for the
			// caller to report. A later one, whatever the cause, ends the
			// walk on what the bands above it found, even nothing: their
			// rows are still the newest. The cause rides along for the log.
			if step == 0 {
				return nil, err
			}
			return found, fmt.Errorf("%w: %w", ErrPartial, err)
		}

		keep()
		lower = bandLower
		if len(found) >= need || lower == 0 {
			break
		}
		upper = lower + 1
	}
	return partial(found)
}

func trim(txs []Tx, need int) []Tx {
	if len(txs) > need {
		return txs[:need]
	}
	return txs
}

// gqlString renders s as a GraphQL string literal. GraphQL string syntax is
// JSON-compatible, so json.Marshal is the escaping — and the only barrier
// between caller-supplied text and the query.
func gqlString(s string) string {
	b, err := json.Marshal(s)
	if err != nil { // unreachable for a string
		return `""`
	}
	return string(b)
}

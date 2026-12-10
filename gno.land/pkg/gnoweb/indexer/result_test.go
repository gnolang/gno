package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestCallAfterAsksForTheCallInItsWindow(t *testing.T) {
	var query string
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req gqlRequest
		_ = json.Unmarshal(body, &req)
		query = req.Query
		// An undecoded row passes a filter on value; a call by someone else
		// cannot, but the re-check must hold even if it did.
		respond(w, `{"data":{"getTransactions":[
			{"hash":"session","messages":[{"value":{"__typename":"UnexpectedMessage"}}]},
			{"hash":"other","messages":[{"value":{"__typename":"MsgCall","caller":"g1other","pkg_path":"gno.land/r/gov/dao","func":"Vote"}}]},
			{"hash":"mine","block_height":12,"success":false,"gas_used":7,
			 "gas_fee":{"amount":1000000,"denom":"ugnot"},"response":{"error":"already voted"},
			 "messages":[{"value":{"__typename":"MsgCall","caller":"g1me","pkg_path":"gno.land/r/gov/dao","func":"Vote"}}]}
		]}}`)
	})

	res, err := c.CallAfter(context.Background(), "g1me", "gno.land/r/gov/dao", "Vote", 10)
	if err != nil {
		t.Fatalf("CallAfter: %v", err)
	}
	if res.Hash != "mine" || res.Height != 12 || res.Success ||
		res.GasFee.Amount != 1000000 || res.GasFee.Denom != "ugnot" || res.Reason() != "already voted" {
		t.Fatalf("res = %+v, want the caller's own call with its cost and reason", res)
	}
	for _, want := range []string{
		`block_height: { gt: 10, lt: 1011 }`,
		`typeUrl: { eq: "exec" }`,
		`caller: { eq: "g1me" }`,
		`pkg_path: { eq: "gno.land/r/gov/dao" }`,
		`func: { eq: "Vote" }`,
		`heightAndIndex: ASC`,
		`response { error log }`,
	} {
		if !strings.Contains(query, want) {
			t.Errorf("query lacks %q:\n%s", want, query)
		}
	}
}

// The answer's size is the caller's to choose, so failing to get it must not
// close the indexer to everyone.
func TestCallAfterDoesNotFeedTheBreaker(t *testing.T) {
	c, calls := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	})
	for range breakerThreshold + 1 {
		if _, err := c.CallAfter(context.Background(), "g1me", "gno.land/r/gov/dao", "Vote", 10); err == nil {
			t.Fatal("CallAfter: want an error")
		}
	}
	if got := calls.Load(); got != breakerThreshold+1 {
		t.Fatalf("calls = %d, want every query sent: the breaker must stay closed", got)
	}
}

// A busy caller can fill the indexer's element cap: the capped page holds the
// band's first rows, so a match there is the answer.
func TestCallAfterReadsACappedPage(t *testing.T) {
	row := `{"hash":"mine","block_height":12,"messages":[{"value":{"__typename":"MsgCall","caller":"g1me","pkg_path":"gno.land/r/gov/dao","func":"Vote"}}]}`
	capped := func(rows string) *Client {
		c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			respond(w, `{"data":{"getTransactions":[`+rows+`]},"errors":[{"message":"max elements per query reached (10000)"}]}`)
		})
		return c
	}
	res, err := capped(row).CallAfter(context.Background(), "g1me", "gno.land/r/gov/dao", "Vote", 10)
	if err != nil || res.Hash != "mine" {
		t.Fatalf("CallAfter = %+v, %v, want the match in the capped page", res, err)
	}
	_, err = capped(`{"hash":"session","messages":[{"value":{"__typename":"UnexpectedMessage"}}]}`).
		CallAfter(context.Background(), "g1me", "gno.land/r/gov/dao", "Vote", 10)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge when the capped page holds no match", err)
	}
}

func TestCallAfterReportsNotFound(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		// tx-indexer answers null, not [], when nothing matches.
		respond(w, `{"data":{"getTransactions":null}}`)
	})
	_, err := c.CallAfter(context.Background(), "g1me", "gno.land/r/gov/dao", "Vote", 10)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestResultReason(t *testing.T) {
	for name, tc := range map[string]struct{ err, log, want string }{
		"a realm's panic": {"already voted", "--= Error =--\nData: ...", "already voted"},
		"an argument that does not parse": {
			"internal error",
			"recovered: error parsing int \"forty\": invalid syntax\nstack:\ngoroutine 46 [running]:\n/node/path.go:1",
			"error parsing int \"forty\": invalid syntax",
		},
		"an internal error without its line": {"internal error", "something else", "internal error"},
	} {
		t.Run(name, func(t *testing.T) {
			var r Result
			r.Response.Error, r.Response.Log = tc.err, tc.log
			if got := r.Reason(); got != tc.want {
				t.Fatalf("Reason() = %q, want %q", got, tc.want)
			}
		})
	}
}

package omnisearch

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/gnolang/gno/gno.land/pkg/gnoweb/indexer"
	"github.com/gnolang/gno/gnovm/pkg/doc"
)

// Every cut a list goes through is said, so a partial list never reads as a
// complete one.

func TestCappedSelectorResultsAreFlagged(t *testing.T) {
	t.Parallel()

	jdoc := &doc.JSONDocumentation{}
	for i := range MaxResults + 5 {
		jdoc.Funcs = append(jdoc.Funcs, &doc.JSONFunc{
			Name: fmt.Sprintf("Vote%d", i), Crossing: true,
			Signature: fmt.Sprintf("func Vote%d(cur realm)", i), File: "boards.gno", Line: i + 1,
		})
	}
	h := newHandler(t, &mockClient{doc: jdoc}, nil)
	groups, _ := h.Search(context.Background(), mustQuery(t, h, "func:Vote", "/r/demo/boards"))
	if len(groups) != 1 || len(groups[0].Results) != MaxResults {
		t.Fatalf("groups = %+v, want one group of %d", groups, MaxResults)
	}
	if g := groups[0]; !g.Truncated || !strings.Contains(g.Notice, "first 20") {
		t.Fatalf("Truncated = %v, Notice = %q", g.Truncated, g.Notice)
	}
}

// However many rows a package or its transactions hold, a resolver builds
// only the rows a group shows plus the one that says more matched, in an
// array that does not grow with the input.
func TestResolversBuildOnlyTheRowsAGroupShows(t *testing.T) {
	t.Parallel()

	handlerFor := func(items int) *Handler {
		// Two transactions, so the limit has to count rows across them.
		txs := []indexer.Tx{{Hash: "h1", Height: 7, Success: true}, {Hash: "h2", Height: 6, Success: true}}
		jdoc := &doc.JSONDocumentation{}
		var files []string
		for i := range items {
			// Every third item is one the search skips, so the limit has to
			// count rows built rather than items read.
			kind, name := "MsgAddPackage", "Match"
			if i%3 == 0 {
				kind, name = "MsgCall", "Other"
			}
			var m indexer.Message
			m.Value.Type = kind
			m.Value.Package = &struct {
				Path string `json:"path"`
			}{Path: fmt.Sprintf("gno.land/r/alice/p%d", i)}
			tx := &txs[i*len(txs)/items]
			tx.Messages = append(tx.Messages, m)
			files = append(files, fmt.Sprintf("%s%d.gno", name, i))
			jdoc.Funcs = append(jdoc.Funcs, &doc.JSONFunc{Name: fmt.Sprintf("%s%d", name, i), File: "a.gno", Line: i + 1})
			jdoc.Types = append(jdoc.Types, &doc.JSONType{Name: fmt.Sprintf("%s%d", name, i), File: "a.gno", Line: i + 1})
			jdoc.Imports = append(jdoc.Imports, fmt.Sprintf("gno.land/p/alice/%s%d", name, i))
		}
		return newHandler(t, &mockClient{doc: jdoc, files: files}, &mockIndexer{txs: txs})
	}
	small, large := handlerFor(5*MaxResults), handlerFor(50*MaxResults)

	for _, raw := range []string{"importers", "content:avl.Tree", "file:match", "func:match", "type:match", "imports:match"} {
		var caps []int
		for _, h := range []*Handler{small, large} {
			q := mustQuery(t, h, raw, "/r/demo/foo")
			sel, term := h.selectorFor(q)
			built, err := sel.resolve(context.Background(), h, q, term)
			if err != nil {
				t.Fatalf("%s: %v", raw, err)
			}
			if len(built) != MaxResults+1 {
				t.Errorf("%s: built %d rows, want %d", raw, len(built), MaxResults+1)
			}
			caps = append(caps, cap(built))
		}
		if caps[0] != caps[1] {
			t.Errorf("%s: row array of capacity %d for 100 items and %d for 1000, want it not to grow", raw, caps[0], caps[1])
		}
	}
}

func TestDiscoveryCapSaysHowManyMatched(t *testing.T) {
	t.Parallel()

	dir := &mockDirectory{}
	for i := range 25 {
		dir.realms = append(dir.realms, fmt.Sprintf("gno.land/r/u%c/blog", 'a'+i))
	}
	h := newHandlerWithDir(t, newDiscoveryClient(), dir, nil)
	out := renderText(t, h.build(context.Background(), mustQuery(t, h, "blog", "")))
	for _, want := range []string{"Showing 10 of 25 matches.", "Users 10 Showing 10 of 25 matches."} {
		if !strings.Contains(out, want) {
			t.Errorf("page does not say %q:\n%s", want, out)
		}
	}
}

// discover drops empty groups; a capped listing with no match in its visible
// part still says the listing was capped.
func TestTruncatedListingWithNoMatchKeepsItsNotice(t *testing.T) {
	t.Parallel()

	dir := newDiscoveryDir()
	dir.truncated = true
	h := newHandlerWithDir(t, newDiscoveryClient(), dir, nil)
	out := renderText(t, h.build(context.Background(), mustQuery(t, h, "zzzz", "")))
	if !strings.Contains(out, "the node caps this listing") {
		t.Fatalf("no truncation notice:\n%s", out)
	}
}

// A node that answers none of the candidates is "Could not answer", never a
// realm lacking the text.
func TestRenderFailureIsNotNothingMatched(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ raw, scope string }{
		{"render:voting", "/r/alice/blog"},
		{"render:voting author:alice", ""},
	} {
		c := newDiscoveryClient() // no renders: every Realm call fails
		h := newHandlerWithDir(t, c, newDiscoveryDir(), nil)
		groups, _ := h.Search(context.Background(), mustQuery(t, h, tc.raw, tc.scope))
		if len(groups) != 1 || groups[0].Err == nil {
			t.Errorf("%s: groups = %+v, want a failed group", tc.raw, groups)
		}
	}
}

// Past maxRenderCandidates, or over a capped listing, the field was cut.
func TestRenderCapIsFlagged(t *testing.T) {
	t.Parallel()

	paths := make([]string, 0, maxRenderCandidates+1)
	renders := map[string]string{}
	for i := range maxRenderCandidates + 1 {
		p := fmt.Sprintf("gno.land/r/alice/app%c", 'a'+i)
		paths = append(paths, p)
		renders[strings.TrimPrefix(p, "gno.land")] = "nothing here"
	}
	h := newHandlerWithDir(t, &mockClient{renders: renders}, &mockDirectory{realms: paths}, nil)
	groups, _ := h.Search(context.Background(), mustQuery(t, h, "render:voting author:alice", ""))
	if len(groups) != 1 || !groups[0].Truncated || !strings.Contains(groups[0].Notice, "first 8") {
		t.Fatalf("groups = %+v, want the candidate cap flagged", groups)
	}

	dir := newDiscoveryDir()
	dir.truncated = true
	h = newHandlerWithDir(t, &mockClient{renders: map[string]string{"/r/alice/blog": "x"}}, dir, nil)
	groups, _ = h.Search(context.Background(), mustQuery(t, h, "render:voting author:alice", ""))
	if len(groups) != 1 || !groups[0].Truncated || !strings.Contains(groups[0].Notice, "caps the realm listing") {
		t.Fatalf("groups = %+v, want the listing cap flagged", groups)
	}
}

// Results come back in completion order; the page shows them sorted.
func TestRenderResultsAreSorted(t *testing.T) {
	t.Parallel()

	paths := []string{"gno.land/r/alice/c", "gno.land/r/alice/a", "gno.land/r/alice/b"}
	renders := map[string]string{"/r/alice/a": "voting", "/r/alice/b": "voting", "/r/alice/c": "voting"}
	for range 20 {
		h := newHandlerWithDir(t, &mockClient{renders: renders}, &mockDirectory{realms: paths}, nil)
		groups, _ := h.Search(context.Background(), mustQuery(t, h, "render:voting author:alice", ""))
		var got []string
		for _, r := range groups[0].Results {
			got = append(got, r.Title)
		}
		if strings.Join(got, ",") != "/r/alice/a,/r/alice/b,/r/alice/c" {
			t.Fatalf("order = %v", got)
		}
	}
}

func TestSnippetKeepsRunesWhole(t *testing.T) {
	t.Parallel()

	// The cuts sit a fixed byte count from the match: 0 to 2 ASCII bytes
	// between it and the three-byte runes move them inside a rune.
	for pad := range 3 {
		gap := strings.Repeat("x", pad)
		body := []byte(strings.Repeat("日", 100) + gap + "voting" + gap + strings.Repeat("日", 100))
		from := strings.Index(string(body), "voting")
		if s := snippetAround(body, from, from+len("voting")); !utf8.ValidString(s) {
			t.Fatalf("pad %d: snippet splits a rune: %q", pad, s)
		}
	}
}

// An indexer walk that stopped short of genesis keeps its rows and says so.
func TestPartialIndexerWalkIsFlagged(t *testing.T) {
	t.Parallel()

	idx := &mockIndexer{err: indexer.ErrPartial}
	h := newHandler(t, &mockClient{}, idx)
	groups, _ := h.Search(context.Background(), mustQuery(t, h, "deploys", "/r/demo/boards"))
	if len(groups) != 1 || groups[0].Err != nil || !groups[0].Truncated || groups[0].Notice != recentNotice {
		t.Fatalf("groups = %+v, want a flagged partial answer", groups)
	}
	out := renderText(t, SearchData{Query: "deploys", Groups: groups})
	if !strings.Contains(out, "most recent blocks only") {
		t.Fatalf("page does not say the walk stopped:\n%s", out)
	}
}

// A content search that filled its page says older deploys may match too.
func TestFullContentPageIsFlagged(t *testing.T) {
	t.Parallel()

	var txs []indexer.Tx
	for i := range recentLimit {
		var m indexer.Message
		m.Value.Type = "MsgAddPackage"
		m.Value.Package = &struct {
			Path string `json:"path"`
		}{Path: fmt.Sprintf("gno.land/r/alice/p%d", i)}
		txs = append(txs, indexer.Tx{Height: 100 - i, Messages: []indexer.Message{m}})
	}
	h := newHandler(t, &mockClient{}, &mockIndexer{txs: txs})
	groups, _ := h.Search(context.Background(), mustQuery(t, h, "content:avl.Tree", ""))
	if len(groups) != 1 || !groups[0].Truncated || !strings.Contains(groups[0].Notice, "newest") {
		t.Fatalf("groups = %+v, want the full page flagged", groups)
	}

	// A real failure is still a failure.
	h = newHandler(t, &mockClient{}, &mockIndexer{err: errors.New("boom")})
	groups, _ = h.Search(context.Background(), mustQuery(t, h, "content:avl.Tree", ""))
	if len(groups) != 1 || groups[0].Err == nil {
		t.Fatalf("groups = %+v, want a failed group", groups)
	}
}

// A render row's detail shows about 25 characters: the match must start near
// the snippet's head, not after the full context before it.
func TestSnippetStartsNearTheMatch(t *testing.T) {
	t.Parallel()

	body := []byte(strings.Repeat("context ", 20) + "voting" + strings.Repeat(" after", 20))
	from := strings.Index(string(body), "voting")
	s := snippetAround(body, from, from+len("voting"))
	if i := strings.Index(s, "voting"); i < 0 || utf8.RuneCountInString(s[:i]) > 16 {
		t.Fatalf("match at rune %d of %q, want within the first 16", utf8.RuneCountInString(s[:max(i, 0)]), s)
	}
}

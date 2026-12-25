package omnisearch

import (
	"context"
	"errors"
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// Every term must find what `(?i)` + regexp.QuoteMeta(term) finds, at the
// same offsets. The pieces are the runes whose folding differs from ASCII's
// (the Kelvin sign, long s, final sigma, dotted I, title-case DŽ), the ASCII
// letters' edges and their neighbours, U+FFFD, and bytes that are not UTF-8.
func TestIndexCaseFoldedMatchesTheRegexp(t *testing.T) {
	t.Parallel()

	pieces := []string{
		"a", "A", "k", "K", "\u212a", "s", "S", "\u017f", "σ", "ς", "Σ",
		"é", "É", "Ǆ", "ǅ", "ǆ", "ß", "ẞ", "i", "I", "İ", "ı", "z", "Z", "@", "[", "`", "{",
		"\ufffd", "\xff", "\x80", "\xe2\x84",
	}
	random := rand.New(rand.NewPCG(1, 2))
	join := func(n int) string {
		var b strings.Builder
		for range n {
			b.WriteString(pieces[random.IntN(len(pieces))])
		}
		return b.String()
	}

	for range 20000 {
		body := join(random.IntN(24))
		term := join(1 + random.IntN(4))
		if !utf8.ValidString(term) {
			continue // refused before any search
		}
		if folded := appendCaseFolded(nil, []byte(body)); len(folded) > len(body) {
			t.Fatalf("body %q folds to %q, longer than itself", body, folded)
		}
		want := regexp.MustCompile(`(?i)` + regexp.QuoteMeta(term)).FindStringIndex(body)
		from, to, found := indexCaseFolded([]byte(body), appendCaseFolded(nil, []byte(term)))
		if found != (want != nil) || (found && (from != want[0] || to != want[1])) {
			t.Fatalf("term %q in body %q: got (%d, %d, %t), want %v", term, body, from, to, found, want)
		}
	}
}

// One search renders up to maxRenderCandidates bodies of up to gnoweb's
// maxRPCResponseSize each, and the visitor picks the term, so the cost must
// not grow with the term: a (?i) regexp's grows with the body times the term,
// and held a core for seconds. A term about seventy times longer must cost
// about the same.
func TestRenderSearchCostDoesNotGrowWithTheTerm(t *testing.T) {
	t.Parallel()

	c := newDiscoveryClient()
	c.renders = map[string]string{"/r/alice/blog": strings.Repeat("a", 1<<20)}
	h := newHandlerWithDir(t, c, newDiscoveryDir(), nil)

	fastest := func(term string) time.Duration {
		q := mustQuery(t, h, "render:"+term+" in:/r/alice/blog", "")
		h.scope(q, parseURL(t, "/$search"))
		best := time.Duration(1<<63 - 1)
		for range 3 {
			start := time.Now()
			if groups, _ := h.Search(context.Background(), q); len(groups) != 1 || groups[0].Err != nil {
				t.Fatalf("groups = %+v, want one group and no error", groups)
			}
			best = min(best, time.Since(start))
		}
		return best
	}
	short := fastest("aab")
	long := fastest(strings.Repeat("a", 199) + "b")
	if long > 4*short {
		t.Errorf("a 200-byte term took %v, a 3-byte one %v: the cost grows with the term", long, short)
	}
}

// A term that is not UTF-8 is refused with an inputError rather than matching
// the bytes that are not UTF-8 in a body, and before the realm listing.
func TestRenderSearchRefusesATermThatIsNotUTF8(t *testing.T) {
	t.Parallel()

	c := newDiscoveryClient()
	c.renders = map[string]string{"/r/alice/blog": "raw\xff\xfe bytes"}
	dir := newDiscoveryDir()
	h := newHandlerWithDir(t, c, dir, nil)

	groups, _ := h.Search(context.Background(), mustQuery(t, h, "render:raw\xff\xfe author:alice", ""))
	var inputErr inputError
	if len(groups) != 1 || len(groups[0].Results) != 0 || !errors.As(groups[0].Err, &inputErr) {
		t.Errorf("groups = %+v, want one group, no result and an input error", groups)
	}
	if dir.calls != 0 || c.realmCalls != 0 {
		t.Errorf("Directory.Paths called %d times, Realm %d, want 0 and 0", dir.calls, c.realmCalls)
	}
}

// A UTF-8 term outside ASCII searches like any other, as the (?i) regexp did:
// É finds é, the Kelvin sign finds k, and U+FFFD finds a byte that is not
// UTF-8.
func TestRenderSearchFindsATermOutsideASCII(t *testing.T) {
	t.Parallel()

	c := newDiscoveryClient()
	c.renders = map[string]string{"/r/alice/blog": "café, kelvin, raw\xff bytes"}
	h := newHandlerWithDir(t, c, newDiscoveryDir(), nil)

	for _, term := range []string{"CAFÉ", "\u212aELVIN", "RAW\ufffd"} {
		groups, _ := h.Search(context.Background(), mustQuery(t, h, "render:"+term+" author:alice", ""))
		if len(groups) != 1 || groups[0].Err != nil || len(groups[0].Results) != 1 {
			t.Errorf("term %q: groups = %+v, want one group holding /r/alice/blog", term, groups)
		}
	}
}

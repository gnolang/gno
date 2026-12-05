package omnisearch

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sync/errgroup"
)

// Bounds on the rendered-content search. One candidate costs one Render on
// the node — a page view — so the field must be narrowed first, then capped.
const (
	maxRenderCandidates = 8
	renderConcurrency   = 4
	// A render snippet keeps renderSnippetLead bytes before the match and
	// renderSnippetTail after it: .detail shows about 25 characters on one
	// line, so the match must start near its head.
	renderSnippetLead = 12
	renderSnippetTail = 60
)

// errRenderNeedsNarrowing states the one precondition.
var errRenderNeedsNarrowing error = inputError(
	"rendered-content search needs a narrower field: add author:<name> or in:/r/<path>")

// renderSelector searches what realms display. Chain data, not indexer: the
// node executes Render(), so a hit is what a reader would see.
func renderSelector() *Selector {
	return &Selector{
		Name:  "render",
		Hint:  "render:<text>",
		Label: "Rendered content",
		Help:  "Text in rendered pages",
		Scope: ScopeGlobal,
		Group: GroupText,
		// Executing Render costs what serving a page view costs, so this one
		// never runs on a keystroke — only on a committed navigation.
		PageOnly: true,
		MinTerm:  3,
		resolve: func(ctx context.Context, h *Handler, q *Query, term string) ([]Result, error) {
			return h.resolveRender(ctx, q, term)
		},
	}
}

func (h *Handler) resolveRender(ctx context.Context, q *Query, term string) ([]Result, error) {
	// Folded, each byte of a term that is not UTF-8 would match any such
	// byte in a body; refuse the term instead.
	if !utf8.ValidString(term) {
		return nil, inputError("rendered-content search needs valid UTF-8 text")
	}
	foldedTerm := appendCaseFolded(nil, []byte(term))

	candidates, notices, err := h.renderCandidates(ctx, q)
	if err != nil {
		return nil, err
	}
	if len(candidates) == 0 {
		return nil, joinNotices(notices)
	}

	var (
		mu       sync.Mutex
		hits     []Result
		failed   int
		firstErr error
	)
	fail := func(err error) {
		mu.Lock()
		defer mu.Unlock()
		if failed++; firstErr == nil {
			firstErr = err
		}
	}

	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(renderConcurrency)
	for _, pkgPath := range candidates {
		g.Go(func() (err error) {
			// errgroup does not recover and net/http's does not reach here:
			// a panic on hostile chain data would take the process down.
			defer func() {
				if r := recover(); r != nil {
					h.deps.Logger.Error("omnisearch: render fetcher panic recovered",
						"path", pkgPath, "panic", fmt.Sprintf("%.512s", r))
					fail(fmt.Errorf("render %s: panic recovered", pkgPath))
					err = nil
				}
			}()

			body, err := h.deps.Client.Realm(gctx, pkgPath, "")
			if err != nil {
				// Not fatal to the search: the other candidates still
				// answer. Counted, so a node that answered none of them
				// is not reported as a realm lacking the text.
				h.deps.Logger.Debug("omnisearch: render failed", "path", pkgPath, "error", err)
				fail(err)
				return nil
			}
			from, to, found := indexCaseFolded(body, foldedTerm)
			if !found {
				return nil
			}

			mu.Lock()
			defer mu.Unlock()
			hits = append(hits, Result{
				Title:  pkgPath,
				Detail: snippetAround(body, from, to),
				Href:   safePathHref(pkgPath),
				Tags:   []string{"rendered"},
			})
			return nil
		})
	}
	// Wait never reports an error: every goroutine records its own failure,
	// because a realm that does not render is not a search failure. errgroup
	// is here for SetLimit and the shared context, not for propagation.
	_ = g.Wait()

	if failed == len(candidates) {
		// Not one realm answered: the node, not the realms, is the story.
		return nil, firstErr
	}
	// Completion order changes between reloads; the reader's list must not.
	slices.SortFunc(hits, func(a, b Result) int { return strings.Compare(a.Title, b.Title) })
	if failed > 0 {
		notices = append(notices, fmt.Sprintf("%d of %d realms could not be rendered.", failed, len(candidates)))
	}
	return hits, joinNotices(notices)
}

// renderScope is the one realm a render: search renders without a listing:
// the in: scope, or the page's own realm when no author: widens the field.
// A package page has nothing to render, so it names none.
func (q *Query) renderScope() string {
	if scope := q.discoveryScope(); scope != "" {
		return scope
	}
	if author, _ := q.Get(FilterAuthor); author != "" || !strings.HasPrefix(q.PkgPath, "/r/") {
		return ""
	}
	return q.PkgPath
}

// renderCandidates is the field this search may render: `in:` names one
// realm, `author:` costs one listing and is then capped, and the page's own
// realm answers only when neither is given, since the omnibar sends every
// query from the page path. The notices say where the field was cut.
func (h *Handler) renderCandidates(ctx context.Context, q *Query) ([]string, []string, error) {
	if scope := q.renderScope(); scope != "" {
		return []string{scope}, nil, nil
	}

	author, _ := q.Get(FilterAuthor)
	if author == "" {
		return nil, nil, errRenderNeedsNarrowing
	}

	paths, _, truncated, err := h.deps.Directory.Paths(ctx)
	if err != nil {
		return nil, nil, err
	}

	var notices []string
	if truncated {
		notices = append(notices, "The node caps the realm listing, so some of this namespace may be missing.")
	}
	out := make([]string, 0, maxRenderCandidates)
	for _, p := range paths {
		rel := strings.TrimPrefix(p, h.deps.Domain)
		if !strings.EqualFold(namespaceOf(rel), author) || !isSafeRelPath(rel) {
			continue
		}
		if len(out) == maxRenderCandidates {
			notices = append(notices, fmt.Sprintf(
				"Rendered the first %d realms of this namespace only: narrow with in:/r/<path>.", maxRenderCandidates))
			break
		}
		out = append(out, rel)
	}
	return out, notices, nil
}

// joinNotices folds notices into one partial answer, or nil when there are
// none.
func joinNotices(notices []string) error {
	if len(notices) == 0 {
		return nil
	}
	return partialAnswerError(strings.Join(notices, " "))
}

// snippetAround returns the match with a little context before it and more
// after. Bounds are clamped: a snippet is not worth a panic.
func snippetAround(body []byte, from, to int) string {
	start := max(0, min(from, len(body))-renderSnippetLead)
	end := min(len(body), max(to, 0)+renderSnippetTail)
	// Byte offsets can land inside a multi-byte rune, which would print as
	// U+FFFD at either edge: move each bound to a rune start.
	for start > 0 && start < len(body) && !utf8.RuneStart(body[start]) {
		start--
	}
	for end < len(body) && !utf8.RuneStart(body[end]) {
		end++
	}
	if start >= end {
		return ""
	}

	s := strings.Join(strings.Fields(string(body[start:end])), " ")
	if start > 0 {
		s = "…" + s
	}
	if end < len(body) {
		s += "…"
	}
	return s
}

// invalidRuneFold is the byte appendRuneFolded writes for utf8.RuneError,
// whether the source held U+FFFD or a byte that is not UTF-8: Go's regexp
// reads both as U+FFFD, so both fold alike. 0xFF occurs nowhere in UTF-8, so
// it is never part of a folded rune and a match in folded text starts and
// ends on a rune. Being one byte, it keeps folded text no longer than its
// source, as folding to the lowest rune of an orbit does.
const invalidRuneFold = 0xFF

// appendCaseFolded appends src with each rune replaced by the lowest rune of
// its unicode.SimpleFold orbit, itself included, so two runes are equal under
// (?i) exactly when they fold to the same bytes: k, K and the Kelvin sign all
// fold to K.
func appendCaseFolded(dst, src []byte) []byte {
	for len(src) > 0 {
		r, size := utf8.DecodeRune(src)
		src = src[size:]
		dst = appendRuneFolded(dst, r)
	}
	return dst
}

// appendRuneFolded appends the fold of one rune. ASCII skips the SimpleFold
// loop and gives what it would: the lowest rune of an ASCII letter's orbit
// is its upper case.
func appendRuneFolded(dst []byte, r rune) []byte {
	switch {
	case r == utf8.RuneError:
		return append(dst, invalidRuneFold)
	case r < utf8.RuneSelf:
		if 'a' <= r && r <= 'z' {
			r -= 'a' - 'A'
		}
		return append(dst, byte(r))
	}
	lowest := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		lowest = min(lowest, f)
	}
	return utf8.AppendRune(dst, lowest)
}

// indexCaseFolded returns the byte range in body of the first match of a
// UTF-8 term, given foldedTerm, its appendCaseFolded: the range
// `(?i)` + regexp.QuoteMeta(term) finds. It costs a folded copy of the body,
// a bytes.Index, and on a match a second walk of the body, whatever the term.
func indexCaseFolded(body, foldedTerm []byte) (from, to int, found bool) {
	// Folding never lengthens, so the body's length is the capacity it needs.
	foldedBody := appendCaseFolded(make([]byte, 0, len(body)), body)
	at := bytes.Index(foldedBody, foldedTerm)
	if at < 0 {
		return 0, 0, false
	}
	// Walk the body and its folded copy in step to turn the folded offsets
	// back into body offsets: a fold can shorten a rune, so the two differ.
	// Each rune of the body is one rune of the copy, 0xFF included, and a
	// match starts and ends on a rune, so the walk meets both offsets exactly.
	for i, j := 0, 0; ; {
		if j == at {
			from = i
		}
		if j == at+len(foldedTerm) {
			return from, i, true
		}
		_, size := utf8.DecodeRune(body[i:])
		_, foldedSize := utf8.DecodeRune(foldedBody[j:])
		i, j = i+size, j+foldedSize
	}
}

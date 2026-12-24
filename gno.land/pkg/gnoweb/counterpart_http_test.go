package gnoweb_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gnolang/gno/gno.land/pkg/gnoweb"
	"github.com/gnolang/gno/gnovm/pkg/doc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var renderFuncs = []*doc.JSONFunc{{
	Name:    "Render",
	Params:  []*doc.JSONField{{Name: "path", Type: "string"}},
	Results: []*doc.JSONField{{Type: "string"}},
}}

func golfPackages() []*gnoweb.MockPackage {
	return []*gnoweb.MockPackage{
		{
			Path:      "/r/alice/golf/game",
			Files:     map[string]string{"game.gno": "package game"},
			Functions: renderFuncs,
		},
		{Path: "/p/alice/golf/course", Files: map[string]string{"course.gno": "package course"}},
		{Path: "/p/alice/golf/physics", Files: map[string]string{"physics.gno": "package physics"}},
		{Path: "/p/alice/golfer", Files: map[string]string{"golfer.gno": "package golfer"}},
		{
			Path:      "/r/bob/solo",
			Files:     map[string]string{"solo.gno": "package solo"},
			Functions: renderFuncs,
		},
	}
}

func newCounterpartHandler(t *testing.T, client gnoweb.ClientAdapter) http.Handler {
	t.Helper()

	handler, err := gnoweb.NewHTTPHandler(
		slog.New(slog.NewTextHandler(&testingLogger{t}, nil)),
		newTestHandlerConfig(t, client),
	)
	require.NoError(t, err)
	return handler
}

func serve(handler http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	return rr
}

func serveCounterpart(t *testing.T, client gnoweb.ClientAdapter, target string) *httptest.ResponseRecorder {
	t.Helper()
	return serve(newCounterpartHandler(t, client), httptest.NewRequest(http.MethodGet, target, nil))
}

func TestCounterpart_HeaderLink(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		target  string
		want    []string
		notWant []string
	}{
		{
			name:   "realm links the project's packages",
			target: "/r/alice/golf/game",
			want: []string{
				`popovertarget="kind-switch-menu"`,
				`<a href="/p/alice/golf" class="item item--primary">`,
				`<span class="item-label">2 matching packages</span>`,
				`<span class="item-path">/<wbr>p/<wbr>alice/<wbr>golf</span>`,
				`<use href="#ico-pure"></use>`,
				`<a href="/r/" class="item item--inline">`,
				`<a href="/u/alice" class="item item--inline">`,
				`<span class="item-label">All in alice</span>`,
			},
			notWant: []string{"/p/alice/golfer"},
		},
		{
			name:   "source tab keeps the link",
			target: "/r/alice/golf/game$source",
			want:   []string{`<a href="/p/alice/golf" class="item item--primary">`},
		},
		{
			name:   "state page keeps the link",
			target: "/r/alice/golf/game$state",
			want:   []string{`<a href="/p/alice/golf" class="item item--primary">`},
		},
		{
			name:   "package links its only realm directly",
			target: "/p/alice/golf/physics",
			want: []string{
				`<a href="/r/alice/golf/game" class="item item--primary">`,
				`<span class="item-label">Matching realm</span>`,
				`<span class="item-label">All packages</span>`,
			},
		},
		{
			name:   "project listing links the other side's listing",
			target: "/r/alice/golf/",
			want:   []string{`<a href="/p/alice/golf" class="item item--primary">`},
		},
		{
			name:   "nothing on the other side keeps the menu without the switch",
			target: "/r/bob/solo",
			want: []string{
				`popovertarget="kind-switch-menu"`,
				`<a href="/r/" class="item item--inline">`,
				`<a href="/u/bob" class="item item--inline">`,
			},
			notWant: []string{"item--primary"},
		},
		{
			name:    "kind listing has no namespace, no menu",
			target:  "/r/",
			notWant: []string{"kind-switch"},
		},
		{
			name:    "user page has no counterpart",
			target:  "/u/alice",
			notWant: []string{"kind-switch"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rr := serveCounterpart(t, gnoweb.NewMockClient(golfPackages()...), tc.target)
			body := rr.Body.String()
			for _, s := range tc.want {
				assert.Contains(t, body, s)
			}
			for _, s := range tc.notWant {
				assert.NotContains(t, body, s)
			}
		})
	}
}

// sortedListClient lists paths in key order, as the chain does; the mock
// ranges over a map.
type sortedListClient struct{ *gnoweb.MockClient }

func (c sortedListClient) ListPaths(ctx context.Context, prefix string, limit int) ([]string, error) {
	paths, err := c.MockClient.ListPaths(ctx, prefix, math.MaxInt)
	slices.Sort(paths)
	return paths[:min(limit, len(paths))], err
}

// Sibling projects sharing the root's name prefix fill the listing past the
// root's own subtree, which is complete, so the count stays exact.
func TestCounterpart_SiblingProjectsKeepCountExact(t *testing.T) {
	t.Parallel()

	pkgs := []*gnoweb.MockPackage{
		{Path: "/r/alice/golf/game", Files: map[string]string{"game.gno": "package game"}, Functions: renderFuncs},
		{Path: "/p/alice/golf/course", Files: map[string]string{"p.gno": "package p"}},
		{Path: "/p/alice/golf/physics", Files: map[string]string{"p.gno": "package p"}},
		{Path: "/p/alice/golf/rules", Files: map[string]string{"p.gno": "package p"}},
	}
	for i := range 120 {
		pkgs = append(pkgs, &gnoweb.MockPackage{Path: fmt.Sprintf("/p/alice/golfclub/m%03d", i), Files: map[string]string{"p.gno": "package p"}})
	}

	body := serveCounterpart(t, sortedListClient{gnoweb.NewMockClient(pkgs...)}, "/r/alice/golf/game").Body.String()
	assert.Contains(t, body, `<span class="item-label">3 matching packages</span>`)
}

func TestCounterpart_LookupFailureKeepsPage(t *testing.T) {
	t.Parallel()

	client := &stubClient{
		realmFunc: func(context.Context, string, string) ([]byte, error) {
			return []byte("hello"), nil
		},
		listPathsFunc: func(context.Context, string, int) ([]string, error) {
			return nil, errors.New("node down")
		},
	}

	rr := serveCounterpart(t, client, "/r/alice/golf/game")
	assert.Equal(t, http.StatusOK, rr.Code)
	assert.Contains(t, rr.Body.String(), "hello")
	assert.NotContains(t, rr.Body.String(), "item--primary")
}

// A slow lookup must not hold the page back, and its answer, once in, must
// serve the next page from the cache.
func TestCounterpart_SlowLookupFillsCache(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	answered := make(chan struct{})
	client := &stubClient{
		realmFunc: func(context.Context, string, string) ([]byte, error) {
			return []byte("hello"), nil
		},
		listPathsFunc: func(ctx context.Context, _ string, _ int) ([]string, error) {
			calls.Add(1)
			defer close(answered)
			select {
			case <-time.After(time.Second):
				return []string{"/p/alice/golf/game"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}
	handler := newCounterpartHandler(t, client)
	get := func() *httptest.ResponseRecorder {
		return serve(handler, httptest.NewRequest(http.MethodGet, "/r/alice/golf/game", nil))
	}

	start := time.Now()
	rr := get()
	assert.Less(t, time.Since(start), 900*time.Millisecond)
	assert.Equal(t, http.StatusOK, rr.Code)
	assert.NotContains(t, rr.Body.String(), "item--primary")

	select {
	case <-answered:
	case <-time.After(3 * time.Second):
		t.Fatal("lookup did not finish")
	}
	assert.Contains(t, get().Body.String(), `<a href="/p/alice/golf/game" class="item item--primary">`)
	assert.Equal(t, int32(1), calls.Load())
}

// Views of one project arriving while its lookup is slow must share that
// lookup and leave nothing behind once served: a goroutine per view left
// waiting on it lets a burst of requests grow the process for as long as the
// node takes to answer.
func TestCounterpart_ServedViewsLeaveOnlyTheLookup(t *testing.T) {
	// Not parallel: it counts every goroutine in the process.
	release := make(chan struct{})
	var calls atomic.Int32
	var deadlines atomic.Int32
	client := &stubClient{
		realmFunc: func(context.Context, string, string) ([]byte, error) {
			return []byte("hello"), nil
		},
		listPathsFunc: func(ctx context.Context, _ string, _ int) ([]string, error) {
			calls.Add(1)
			// counterpartTimeout, 5 s, bounds the lookup.
			if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= 5*time.Second {
				deadlines.Add(1)
			}
			select {
			case <-release:
				return []string{"/p/alice/golf/game"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}
	handler := newCounterpartHandler(t, client)
	get := func() *httptest.ResponseRecorder {
		return serve(handler, httptest.NewRequest(http.MethodGet, "/r/alice/golf/game", nil))
	}
	before := runtime.NumGoroutine()

	const views = 50
	var wg sync.WaitGroup
	for range views {
		wg.Go(func() { get() })
	}
	wg.Wait()

	// A goroutine that has signalled the wait group may not have exited yet.
	left := runtime.NumGoroutine() - before
	for deadline := time.Now().Add(time.Second); left > 1 && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
		left = runtime.NumGoroutine() - before
	}
	assert.LessOrEqual(t, left, 1, "goroutines left after %d views were served: only their one lookup may remain", views)

	close(release)
	assert.Eventually(t, func() bool {
		return strings.Contains(get().Body.String(), `<a href="/p/alice/golf/game" class="item item--primary">`)
	}, 3*time.Second, 10*time.Millisecond, "the shared lookup's answer serves the next view")
	assert.Equal(t, int32(1), calls.Load())
	assert.Equal(t, int32(1), deadlines.Load(), "the shared lookup ends within counterpartTimeout")
}

// A lookup still running when the page has its own content is waited for,
// within counterpartGrace, and its answer gives the page its link.
func TestCounterpart_PageWaitsForLookupWithinGrace(t *testing.T) {
	t.Parallel()

	rendered := make(chan struct{})
	client := &stubClient{
		realmFunc: func(context.Context, string, string) ([]byte, error) {
			close(rendered)
			return []byte("hello"), nil
		},
		listPathsFunc: func(context.Context, string, int) ([]string, error) {
			<-rendered
			time.Sleep(50 * time.Millisecond) // past the page's own work, inside the grace
			return []string{"/p/alice/golf/game"}, nil
		},
	}

	body := serveCounterpart(t, client, "/r/alice/golf/game").Body.String()
	assert.Contains(t, body, `<a href="/p/alice/golf/game" class="item item--primary">`)
}

// A node answering more paths than asked for is cut to maxCounterpartPaths,
// so the link counts what the listing holds and marks it as a floor.
func TestCounterpart_LongAnswerIsCut(t *testing.T) {
	t.Parallel()

	client := &stubClient{
		realmFunc: func(context.Context, string, string) ([]byte, error) {
			return []byte("hello"), nil
		},
		listPathsFunc: func(context.Context, string, int) ([]string, error) {
			paths := make([]string, 150)
			for i := range paths {
				paths[i] = fmt.Sprintf("/p/alice/golf/pkg%03d", i)
			}
			return paths, nil
		},
	}

	body := serveCounterpart(t, client, "/r/alice/golf/game").Body.String()
	assert.Contains(t, body, `<span class="item-label">100&#43; matching packages</span>`)
}

// State fragments and JSON render no header, so they must not pay for a lookup.
func TestCounterpart_StateAPISkipsLookup(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	client := &stubClient{
		listPathsFunc: func(context.Context, string, int) ([]string, error) {
			calls.Add(1)
			return nil, nil
		},
	}

	for _, target := range []string{
		"/r/alice/golf/game$state&json",
		"/r/alice/golf/game$state&frag=tree",
	} {
		serveCounterpart(t, client, target)
	}
	assert.Zero(t, calls.Load())
}

// A $state view the rate limiter turns away renders no header, so it must
// not send a lookup to the node. Reported by gfanton on #6262.
func TestCounterpart_RateLimitedStateSkipsLookup(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	client := &stubClient{
		listPathsFunc: func(context.Context, string, int) ([]string, error) {
			calls.Add(1)
			return nil, nil
		},
	}
	config := newTestHandlerConfig(t, client)
	config.StateRateLimitPerMinute = 1
	handler, err := gnoweb.NewHTTPHandler(slog.New(slog.NewTextHandler(&testingLogger{t}, nil)), config)
	require.NoError(t, err)

	serve(handler, httptest.NewRequest(http.MethodGet, "/r/alice/golf/game$state", nil))
	rr := serve(handler, httptest.NewRequest(http.MethodGet, "/r/bob/solo/game$state", nil))
	require.Equal(t, http.StatusTooManyRequests, rr.Code)
	assert.Equal(t, int32(1), calls.Load())
	// A lookup runs in the background, so give a stray one time to land.
	assert.Never(t, func() bool { return calls.Load() > 1 }, 200*time.Millisecond, 10*time.Millisecond,
		"only the view served looks the other side up")
}

// A markdown answer (Accept: text/markdown) renders no header either.
func TestCounterpart_MarkdownAnswerSkipsLookup(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	client := &stubClient{
		listPathsFunc: func(context.Context, string, int) ([]string, error) {
			calls.Add(1)
			return nil, nil
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/r/alice/golf/game", nil)
	req.Header.Set("Accept", "text/markdown")
	serve(newCounterpartHandler(t, client), req)
	assert.Zero(t, calls.Load())
}

var rePrimaryLink = regexp.MustCompile(`<a href="([^"]*)" class="item item--primary">\s*<svg[^>]*><use[^>]*></use></svg>\s*<span class="item-label">([^<]*)</span>\s*<span class="item-path">((?:[^<]|<wbr>)*)</span>`)

// The "N matching" line must open a page that lists exactly those N paths. A
// directory that is itself a package or realm opens that one package, so the
// line then points at its overview's Directories section, which lists its
// direct children when two or more match, or names the package alone.
// Reported by davd-gzl on #6262.
func TestCounterpart_LinkOpensWhatItCounts(t *testing.T) {
	t.Parallel()

	realm := func(path string) *gnoweb.MockPackage {
		return &gnoweb.MockPackage{Path: path, Files: map[string]string{"r.gno": "package r"}, Functions: renderFuncs}
	}
	pure := func(path string) *gnoweb.MockPackage {
		return &gnoweb.MockPackage{Path: path, Files: map[string]string{"p.gno": "package p"}}
	}

	cases := []struct {
		name   string
		pkgs   []*gnoweb.MockPackage
		page   string
		href   string
		label  string
		listed []string // what the opened page must show, one per counted path
	}{
		{
			name:   "twin's directory is a realm (/r/tests/vm shape)",
			pkgs:   []*gnoweb.MockPackage{realm("/r/tests/vm"), realm("/r/tests/vm/crossrealm"), realm("/r/tests/vm/subtests"), pure("/p/tests/vm/crossrealm")},
			page:   "/p/tests/vm/crossrealm",
			href:   "/r/tests/vm$source#subpackages",
			label:  "2 matching realms",
			listed: []string{"/r/tests/vm/crossrealm", "/r/tests/vm/subtests"},
		},
		{
			name:   "twin's directory is a package",
			pkgs:   []*gnoweb.MockPackage{pure("/p/alice/golf"), pure("/p/alice/golf/v1"), pure("/p/alice/golf/v2"), realm("/r/alice/golf/v1")},
			page:   "/r/alice/golf/v1",
			href:   "/p/alice/golf$source#subpackages",
			label:  "2 matching packages",
			listed: []string{"/p/alice/golf/v1", "/p/alice/golf/v2"},
		},
		{
			name:   "no twin, a realm above it has matching children (/r/tests/vm shape)",
			pkgs:   []*gnoweb.MockPackage{realm("/r/tests/vm"), realm("/r/tests/vm/crossrealm"), realm("/r/tests/vm/subtests"), pure("/p/tests/vm/foo")},
			page:   "/p/tests/vm/foo",
			href:   "/r/tests/vm$source#subpackages",
			label:  "2 matching realms",
			listed: []string{"/r/tests/vm/crossrealm", "/r/tests/vm/subtests"},
		},
		{
			name:  "no twin, project root is a realm (/r/gov/dao shape)",
			pkgs:  []*gnoweb.MockPackage{realm("/r/gov/dao"), realm("/r/gov/dao/impl/v0"), realm("/r/gov/dao/init/v0"), pure("/p/gov/dao/utils")},
			page:  "/p/gov/dao/utils",
			href:  "/r/gov/dao",
			label: "Matching realm",
		},
		{
			name:   "twin's listing counts the whole subtree it shows",
			pkgs:   []*gnoweb.MockPackage{pure("/p/alice/golf/v0"), pure("/p/alice/golf/v2"), pure("/p/alice/golf/ui/board"), realm("/r/alice/golf/v0")},
			page:   "/r/alice/golf/v0",
			href:   "/p/alice/golf",
			label:  "3 matching packages",
			listed: []string{"/p/alice/golf/v0", "/p/alice/golf/v2", "/p/alice/golf/ui/board"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			h := newCounterpartHandler(t, gnoweb.NewMockClient(tc.pkgs...))
			body := serve(h, httptest.NewRequest(http.MethodGet, tc.page, nil)).Body.String()
			m := rePrimaryLink.FindStringSubmatch(body)
			require.NotNil(t, m, "no switch link on %s", tc.page)
			assert.Equal(t, tc.href, m[1])
			assert.Equal(t, tc.label, m[2])
			// The grey path line shows the plain path, without the tab or anchor.
			plain, _, _ := strings.Cut(tc.href, "$")
			assert.Equal(t, plain, strings.ReplaceAll(m[3], "<wbr>", ""))

			target, fragment, _ := strings.Cut(tc.href, "#")
			rr := serve(h, httptest.NewRequest(http.MethodGet, target, nil))
			require.Equal(t, http.StatusOK, rr.Code)
			opened := rr.Body.String()
			if fragment != "" {
				assert.True(t, strings.Contains(opened, `id="`+fragment+`"`), "%s has no #%s", target, fragment)
			}
			for _, p := range tc.listed {
				assert.True(t, strings.Contains(opened, `href="`+p+`"`), "%s does not list %s", target, p)
			}
		})
	}
}

// Past maxCounterpartLookups in flight, a page goes without its link and never
// reaches the node, and a freed slot serves the next view.
func TestCounterpart_PastTheCapPageGoesWithoutLink(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	var golfCalls atomic.Int32
	client := &stubClient{
		realmFunc: func(context.Context, string, string) ([]byte, error) {
			return []byte("hello"), nil
		},
		listPathsFunc: func(ctx context.Context, path string, _ int) ([]string, error) {
			if strings.Contains(path, "/slow") {
				select {
				case <-release:
					return nil, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			golfCalls.Add(1)
			return []string{"/p/alice/golf/game"}, nil
		},
	}
	handler := newCounterpartHandler(t, client)
	get := func(target string) *httptest.ResponseRecorder {
		return serve(handler, httptest.NewRequest(http.MethodGet, target, nil))
	}

	// More slow projects than maxCounterpartLookups, so every slot is taken.
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() { get(fmt.Sprintf("/r/slow%d/proj/game", i)) })
	}
	wg.Wait()

	rr := get("/r/alice/golf/game")
	assert.Equal(t, http.StatusOK, rr.Code)
	assert.NotContains(t, rr.Body.String(), "item--primary")
	assert.Zero(t, golfCalls.Load(), "a view past the cap must not reach the node")

	close(release)
	assert.Eventually(t, func() bool {
		return strings.Contains(get("/r/alice/golf/game").Body.String(), `<a href="/p/alice/golf/game" class="item item--primary">`)
	}, 3*time.Second, 10*time.Millisecond, "a freed slot serves the next view")
}

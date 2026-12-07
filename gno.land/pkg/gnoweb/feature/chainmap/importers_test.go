package chainmap

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gnolang/gno/gno.land/pkg/gnoweb/feature/internal/flight"
	"github.com/gnolang/gno/gno.land/pkg/gnoweb/indexer"
)

const avl = "gno.land/p/nt/avl/v0"

func newImporterHandler(f *fakeIndexer, imps fakeImports, lim Limiter) *Handler {
	return New(Deps{Indexer: f, Imports: imps, Domain: "gno.land", Limiter: lim})
}

// A batched deploy matches as a whole: only the chain can say which of its
// packages imports the path.
func TestImportersChecksEveryCandidateOnChain(t *testing.T) {
	t.Parallel()

	f := &fakeIndexer{tip: 10, deploys: []indexer.Tx{
		deploy("gno.land/r/user"),
		deploy("gno.land/p/batch/one", "gno.land/p/batch/two"), // only one imports avl
		deploy(avl),                   // the package itself
		deploy("gno.land/r/user"),     // redeployed: listed once
		deploy("gno.land/r/gone"),     // no longer live
		deploy("gno.land/r/testonly"), // quotes avl in a test only
	}}
	imps := fakeImports{imports: map[string][]string{
		"gno.land/r/user":      {avl, "chain"},
		"gno.land/p/batch/one": {avl},
		"gno.land/p/batch/two": {"strings"},
		"gno.land/r/testonly":  {"strings"},
	}}

	got, err := newImporterHandler(f, imps, nil).Importers(context.Background(), nil, avl)
	if err != nil {
		t.Fatalf("Importers: %v", err)
	}
	want := []string{"gno.land/p/batch/one", "gno.land/r/user"}
	if !slices.Equal(got.Paths, want) {
		t.Fatalf("importers = %v, want %v", got.Paths, want)
	}
	if got.Capped || got.Unread {
		t.Error("every candidate was checked: the answer is complete")
	}
	if got.AsOf != 10 {
		t.Errorf("as of = %d, want the indexer tip 10", got.AsOf)
	}
	if len(f.quoted) == 0 || f.quoted[0] != avl {
		t.Errorf("searched %q, want the import path", f.quoted)
	}
}

// A candidate the node could not read is unknown, not "imports nothing".
func TestImportersSaysAtLeastWhenACheckFails(t *testing.T) {
	t.Parallel()

	f := &fakeIndexer{tip: 10, deploys: []indexer.Tx{deploy("gno.land/r/a"), deploy("gno.land/r/b")}}
	imps := fakeImports{
		imports: map[string][]string{"gno.land/r/a": {avl}},
		fail:    map[string]bool{"gno.land/r/b": true},
	}
	got, err := newImporterHandler(f, imps, nil).Importers(context.Background(), nil, avl)
	if err != nil {
		t.Fatalf("Importers: %v", err)
	}
	if !got.Unread || got.Capped {
		t.Error("an unread candidate must mark the answer unread, not capped")
	}
	if !slices.Equal(got.Paths, []string{"gno.land/r/a"}) {
		t.Errorf("importers = %v", got.Paths)
	}
}

func TestImportersSaysAtLeastWhenTheIndexerCaps(t *testing.T) {
	t.Parallel()

	f := &fakeIndexer{
		tip:        10,
		deploys:    []indexer.Tx{deploy("gno.land/r/a")},
		deploysErr: fmt.Errorf("%w: max elements per query", indexer.ErrTooLarge),
	}
	imps := fakeImports{imports: map[string][]string{"gno.land/r/a": {avl}}}
	got, err := newImporterHandler(f, imps, nil).Importers(context.Background(), nil, avl)
	if err != nil {
		t.Fatalf("Importers: %v", err)
	}
	if !got.Capped || len(got.Paths) != 1 {
		t.Fatalf("got %+v, want the kept row checked and the answer marked capped", got)
	}
}

func TestImportersCapsTheChecks(t *testing.T) {
	t.Parallel()

	var deploys []indexer.Tx
	imports := make(map[string][]string)
	for i := range maxCandidates + 5 {
		p := fmt.Sprintf("gno.land/r/u%04d", i)
		deploys = append(deploys, deploy(p))
		imports[p] = []string{avl}
	}
	got, err := newImporterHandler(&fakeIndexer{tip: 1, deploys: deploys}, fakeImports{imports: imports}, nil).
		Importers(context.Background(), nil, avl)
	if err != nil {
		t.Fatalf("Importers: %v", err)
	}
	if len(got.Paths) != maxCandidates || !got.Capped {
		t.Fatalf("checked %d (capped: %v), want %d and a capped answer", len(got.Paths), got.Capped, maxCandidates)
	}
}

type denyAll struct{ asked int }

func (d *denyAll) AllowRequest(*http.Request) bool { d.asked++; return false }

// The limiter guards the expensive miss only: a cached answer is free.
func TestImportersLimitsOnlyCacheMisses(t *testing.T) {
	t.Parallel()

	f := &fakeIndexer{tip: 10}
	lim := &denyAll{}
	h := newImporterHandler(f, fakeImports{}, lim)

	if _, err := h.Importers(context.Background(), nil, avl); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("err = %v, want ErrRateLimited on a miss", err)
	}
	seed(h.importers.answers, avl, &Importers{AsOf: 7}, nil)
	got, err := h.Importers(context.Background(), nil, avl)
	if err != nil || got.AsOf != 7 {
		t.Fatalf("got %+v, %v; want the cached answer", got, err)
	}
	if lim.asked != 1 {
		t.Errorf("limiter asked %d times, want once: a cache hit costs nothing", lim.asked)
	}
}

func TestImportersWithoutAnIndexer(t *testing.T) {
	t.Parallel()

	h := New(Deps{Imports: fakeImports{}})
	if h.HasIndexer() {
		t.Fatal("no indexer configured, yet HasIndexer")
	}
	if _, err := h.Importers(context.Background(), nil, avl); err == nil {
		t.Fatal("Importers must refuse without an indexer")
	}
}

// The first failing band stops the scan: later bands would only fail too.
func TestScanStopsAfterAFailingBand(t *testing.T) {
	t.Parallel()

	f := &fakeIndexer{tip: 20 * scanBand, deploysErr: errors.New("indexer down")}
	h := newImporterHandler(f, fakeImports{}, nil)
	if _, err := h.Importers(context.Background(), nil, avl); err == nil {
		t.Fatal("a failing scan must fail the lookup")
	}
	if n := len(f.quoted); n > 2*scanConcurrency {
		t.Errorf("%d bands queried after the first failure, want at most a concurrent handful", n)
	}
}

// With every slot taken a lookup is refused at once, and the refusal is not
// remembered: the next reader may find a slot.
func TestImportersBusyIsNotRemembered(t *testing.T) {
	t.Parallel()

	f := &fakeIndexer{tip: 10, deploys: []indexer.Tx{deploy("gno.land/r/a")}}
	h := newImporterHandler(f, fakeImports{imports: map[string][]string{"gno.land/r/a": {avl}}}, nil)
	for range maxLookups {
		h.importers.slots <- struct{}{}
	}
	if _, err := h.Importers(context.Background(), nil, avl); !errors.Is(err, ErrBusy) {
		t.Fatalf("err = %v, want ErrBusy", err)
	}
	for range maxLookups {
		<-h.importers.slots
	}
	got, err := h.Importers(context.Background(), nil, avl)
	if err != nil || len(got.Paths) != 1 {
		t.Fatalf("got %+v, %v; a busy refusal must not be cached", got, err)
	}
}

// A reader joining a lookup already running is not charged: reloading as the
// page asks must not end in "too many lookups". Only the reader who starts
// the lookup pays, since the limiter is asked inside the shared fetch.
func TestImportersJoiningIsFree(t *testing.T) {
	t.Parallel()

	f := &fakeIndexer{tip: 10, block: make(chan struct{})}
	lim := &countingLimiter{allow: 1}
	h := newImporterHandler(f, fakeImports{}, lim)

	short := func() context.Context {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		t.Cleanup(cancel)
		return ctx
	}
	// The first call registers the fetch before it returns, so every later
	// call joins it whatever the scheduling.
	for range 4 {
		if _, err := h.Importers(short(), nil, avl); !errors.Is(err, flight.ErrPending) {
			t.Fatalf("err = %v, want flight.ErrPending, not a rate limit", err)
		}
	}
	close(f.block)
	if _, err := h.Importers(context.Background(), nil, avl); err != nil {
		t.Fatalf("after the lookup: %v", err)
	}
	if lim.asked != 1 {
		t.Errorf("limiter asked %d times, want once: only the reader who started the lookup pays", lim.asked)
	}
}

// A lookup refused for want of a slot costs the reader nothing.
func TestImportersBusyIsFree(t *testing.T) {
	t.Parallel()

	lim := &countingLimiter{allow: 100}
	h := newImporterHandler(&fakeIndexer{tip: 10}, fakeImports{}, lim)
	for range maxLookups {
		h.importers.slots <- struct{}{}
	}
	for range 5 {
		if _, err := h.Importers(context.Background(), nil, avl); !errors.Is(err, ErrBusy) {
			t.Fatalf("err = %v, want ErrBusy", err)
		}
	}
	if lim.asked != 0 {
		t.Errorf("limiter asked %d times for refused lookups, want none", lim.asked)
	}
}

type countingLimiter struct {
	mu           sync.Mutex
	allow, asked int
}

func (c *countingLimiter) AllowRequest(*http.Request) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.asked++
	return c.asked <= c.allow
}

// denyFirst refuses the first request and allows every one after.
type denyFirst struct{ asked int }

func (d *denyFirst) AllowRequest(*http.Request) bool { d.asked++; return d.asked > 1 }

// A rate-limited reader is not remembered: every other reader of the package
// would get a 429 for as long as a failure is kept.
func TestImportersRateLimitIsNotRemembered(t *testing.T) {
	t.Parallel()

	f := &fakeIndexer{tip: 10, deploys: []indexer.Tx{deploy("gno.land/r/a")}}
	h := newImporterHandler(f, fakeImports{imports: map[string][]string{"gno.land/r/a": {avl}}}, &denyFirst{})
	if _, err := h.Importers(context.Background(), nil, avl); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("err = %v, want ErrRateLimited", err)
	}
	got, err := h.Importers(context.Background(), nil, avl)
	if err != nil || len(got.Paths) != 1 {
		t.Fatalf("got %+v, %v; a refusal must not be cached", got, err)
	}
}

// cancelOnRead ends the lookup's time on its first read.
type cancelOnRead struct{ cancel context.CancelFunc }

func (c cancelOnRead) Imports(context.Context, string) ([]string, error) {
	c.cancel()
	return nil, ErrNotLive
}

// A lookup that runs out of time reads unread, not complete: the answer says
// there may be more.
func TestImportersOutOfTimeIsUnread(t *testing.T) {
	t.Parallel()

	var deploys []indexer.Tx
	for i := range 4 * checkConcurrency {
		deploys = append(deploys, deploy(fmt.Sprintf("gno.land/r/a/p%d", i)))
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := New(Deps{Indexer: &fakeIndexer{tip: 10, deploys: deploys}, Imports: cancelOnRead{cancel}, Domain: "gno.land"})
	imp, err := h.findImporters(ctx, avl)
	if err != nil || !imp.Unread {
		t.Fatalf("got %+v, %v; want an unread answer", imp, err)
	}
}

// panickingTipIndexer panics where an importer lookup starts, on the answers
// flight's own goroutine.
type panickingTipIndexer struct{ *fakeIndexer }

func (panickingTipIndexer) LatestBlockHeight(context.Context) (int, error) { panic("boom") }

// panickingScanIndexer panics in scanCandidates' band goroutines, which
// errgroup runs out of reach of the flight's recover.
type panickingScanIndexer struct{ *fakeIndexer }

func (panickingScanIndexer) DeploysQuoting(context.Context, string, int, int) ([]indexer.Tx, error) {
	panic("boom in a scan band")
}

// A panicking lookup is logged once, by the flight, wherever it panicked:
// the dependencies page shows it as unavailable and logs nothing more for
// the readers that get the remembered failure.
func TestDeps_PanicIsLoggedOnce(t *testing.T) {
	t.Parallel()

	for name, idx := range map[string]Indexer{
		"lookup":    panickingTipIndexer{&fakeIndexer{tip: 10}},
		"scan band": panickingScanIndexer{&fakeIndexer{tip: 10}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var logs syncBuffer
			h := New(Deps{
				Indexer: idx,
				Imports: fakeImports{imports: map[string][]string{avl: {"strings"}}},
				Domain:  "gno.land",
				Logger:  logs.logger(),
			})
			for range 3 {
				r := httptest.NewRequest("GET", "/p/nt/avl/v0$deps", nil)
				if _, _, err := h.DepsView(r, "/p/nt/avl/v0", "avl/v0"); err != nil {
					t.Fatalf("DepsView: %v", err)
				}
			}
			if n := strings.Count(logs.String(), "level=ERROR"); n != 1 || strings.Contains(logs.String(), "importers unavailable") {
				t.Fatalf("logged %d errors, want the flight's one and nothing more:\n%s", n, logs.String())
			}
		})
	}
}

// failThenPanicScanIndexer fails the bottom scan band once another band is
// reading, and panics in the others once the errgroup has cancelled them.
type failThenPanicScanIndexer struct {
	*fakeIndexer
	reading chan struct{}
}

func (f failThenPanicScanIndexer) DeploysQuoting(ctx context.Context, _ string, lower, _ int) ([]indexer.Tx, error) {
	if lower == -1 {
		<-f.reading
		return nil, errors.New("indexer down")
	}
	f.reading <- struct{}{}
	<-ctx.Done()
	panic("boom in a scan band after a sibling failed")
}

// The same for an importer lookup's scan.
func TestScanCandidatesPanicAfterASiblingFailsIsLogged(t *testing.T) {
	t.Parallel()

	var logs syncBuffer
	h := New(Deps{
		Indexer: failThenPanicScanIndexer{&fakeIndexer{tip: 2 * scanBand}, make(chan struct{}, 8)},
		Imports: fakeImports{},
		Domain:  "gno.land",
		Logger:  logs.logger(),
	})
	if _, err := h.Importers(context.Background(), nil, avl); !errors.Is(err, flight.ErrFetchPanicked) {
		t.Fatalf("Importers = %v, want the panic over the sibling's error", err)
	}
	if n := strings.Count(logs.String(), "level=ERROR"); n != 1 || !strings.Contains(logs.String(), "boom in a scan band") {
		t.Fatalf("logged %d errors, want the panic once:\n%s", n, logs.String())
	}
}

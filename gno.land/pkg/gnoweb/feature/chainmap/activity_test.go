package chainmap

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gnolang/gno/gno.land/pkg/gnoweb/indexer"
)

// A week of one-second blocks is 604 800 of them; a tip past that puts the
// window's start inside the chain.
const weekOfBlocks = int(activityWindow / time.Second)

func TestComputeActivityCountsTheWindow(t *testing.T) {
	t.Parallel()

	tip := weekOfBlocks + 50_000
	from := tip - weekOfBlocks
	f := &fakeIndexer{
		tip: tip,
		t0:  time.Unix(0, 0),
		calls: map[int][]indexer.Tx{
			from - 1: {call(from-1, true, "g1old", "gno.land/r/a")}, // before the window
			from:     {call(from, true, "g1x", "gno.land/r/a")},
			from + 9: {call(from+9, true, "g1x", "gno.land/r/a"), call(from+9, true, "g1y", "gno.land/r/a")},
			tip - 1:  {call(tip-1, false, "g1z", "gno.land/r/a")}, // failed: not a call that happened
			tip:      {call(tip, true, "g1z", "gno.land/r/b")},
		},
	}

	a, err := computeActivity(context.Background(), f, nil)
	if err != nil {
		t.Fatalf("computeActivity: %v", err)
	}
	if a.From != from || a.To != tip {
		t.Fatalf("window = [%d, %d], want [%d, %d]", a.From, a.To, from, tip)
	}
	if got := a.Calls["gno.land/r/a"]; got != 3 {
		t.Errorf("calls to r/a = %d, want 3 (in window, successful)", got)
	}
	if got := a.Callers["gno.land/r/a"]; got != 2 {
		t.Errorf("callers of r/a = %d, want 2 distinct", got)
	}
	if got := a.Calls["gno.land/r/b"]; got != 1 {
		t.Errorf("calls to r/b = %d, want 1: the tip itself is in the window", got)
	}
	if a.Partial {
		t.Error("a fully read window must not be partial")
	}
}

// Bands must tile the window exactly: a gap drops calls, an overlap counts
// them twice.
func TestComputeActivityBandsTileTheWindow(t *testing.T) {
	t.Parallel()

	f := &fakeIndexer{tip: weekOfBlocks + 1234, t0: time.Unix(0, 0)}
	a, err := computeActivity(context.Background(), f, nil)
	if err != nil {
		t.Fatalf("computeActivity: %v", err)
	}

	covered := make(map[int]int)
	for _, b := range f.bandsQueried {
		for h := b[0] + 1; h <= b[1]; h++ {
			covered[h]++
		}
	}
	for h := a.From; h <= a.To; h++ {
		if covered[h] != 1 {
			t.Fatalf("height %d read %d times, want once", h, covered[h])
		}
	}
}

// A refresh reads only what can have changed: the band the window now starts
// in, the one it ends in, and any band closed since. Whole bands below the
// tip are final and come from the cache, and the counts stay the same.
func TestComputeActivityReadsClosedBandsOnce(t *testing.T) {
	t.Parallel()

	tip := weekOfBlocks + 50_000
	from := tip - weekOfBlocks
	f := &fakeIndexer{
		tip: tip,
		t0:  time.Unix(0, 0),
		calls: map[int][]indexer.Tx{
			from + 100_000: {call(from+100_000, true, "g1x", "gno.land/r/a")},
			from + 300_000: {call(from+300_000, true, "g1y", "gno.land/r/a")},
		},
	}
	closed := new(closedBands)
	if _, err := computeActivity(context.Background(), f, closed); err != nil {
		t.Fatalf("first count: %v", err)
	}

	f.tip += 30_000 // one more band closes, a new one opens
	f.bandsQueried = nil
	a, err := computeActivity(context.Background(), f, closed)
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if n := len(f.bandsQueried); n > 4 {
		t.Errorf("refresh read %d bands, want at most 4: %v", n, f.bandsQueried)
	}
	if a.Calls["gno.land/r/a"] != 2 || a.Callers["gno.land/r/a"] != 2 {
		t.Errorf("r/a = %d calls by %d callers, want 2 by 2", a.Calls["gno.land/r/a"], a.Callers["gno.land/r/a"])
	}
	for lower := range closed.m {
		if lower+bandWidth <= a.From-1 {
			t.Errorf("band at %d left the window but is still kept", lower)
		}
	}
}

// The band the window starts in was cached whole when it sat inside the
// window; once the window starts within it, the heights before the start
// must not be counted.
func TestComputeActivityClipsTheCachedFirstBand(t *testing.T) {
	t.Parallel()

	tip := weekOfBlocks + 50_000
	// Inside the first window, and before the next one, in the band the
	// next window starts in.
	early := tip + 30_000 - weekOfBlocks - 5
	f := &fakeIndexer{
		tip:   tip,
		t0:    time.Unix(0, 0),
		calls: map[int][]indexer.Tx{early: {call(early, true, "g1x", "gno.land/r/a")}},
	}
	closed := new(closedBands)
	first, err := computeActivity(context.Background(), f, closed)
	if err != nil || first.Calls["gno.land/r/a"] != 1 {
		t.Fatalf("first count = %v, %v; want the call counted", first, err)
	}

	f.tip += 30_000
	a, err := computeActivity(context.Background(), f, closed)
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if n := a.Calls["gno.land/r/a"]; n != 0 {
		t.Errorf("a call before the window was counted: %d", n)
	}
}

// A band the indexer caps is split until it fits, so a dense chain still
// gets a complete count.
func TestComputeActivitySplitsCappedBands(t *testing.T) {
	t.Parallel()

	tip := weekOfBlocks + 10
	f := &fakeIndexer{
		tip:     tip,
		t0:      time.Unix(0, 0),
		capOver: 5_000,
		calls:   map[int][]indexer.Tx{tip - 3: {call(tip-3, true, "g1x", "gno.land/r/a")}},
	}
	a, err := computeActivity(context.Background(), f, nil)
	if err != nil {
		t.Fatalf("computeActivity: %v", err)
	}
	if a.Partial {
		t.Error("splitting under the cap must still give a complete count")
	}
	if a.Calls["gno.land/r/a"] != 1 {
		t.Errorf("calls = %d, want 1", a.Calls["gno.land/r/a"])
	}
}

// A band still over the cap at the narrowest width is left out and the
// aggregate says so, rather than passing a hole for zero calls.
func TestComputeActivityMarksUnreadBandsPartial(t *testing.T) {
	t.Parallel()

	f := &fakeIndexer{tip: weekOfBlocks + 10, t0: time.Unix(0, 0), capOver: minBandWidth / 2}
	a, err := computeActivity(context.Background(), f, nil)
	if err != nil {
		t.Fatalf("computeActivity: %v", err)
	}
	if !a.Partial {
		t.Error("bands the indexer would not answer must mark the aggregate partial")
	}
}

func TestComputeActivityFailsWhenTheIndexerDoes(t *testing.T) {
	t.Parallel()

	f := &fakeIndexer{tip: weekOfBlocks + 10, t0: time.Unix(0, 0), failBands: true}
	if _, err := computeActivity(context.Background(), f, nil); err == nil {
		t.Fatal("a failed band must fail the aggregate, not count as no calls")
	}
}

// A chain younger than the window is counted from its first block.
func TestComputeActivityOnAYoungChain(t *testing.T) {
	t.Parallel()

	f := &fakeIndexer{
		tip:   100,
		t0:    time.Unix(0, 0),
		calls: map[int][]indexer.Tx{1: {call(1, true, "g1x", "gno.land/r/a")}},
	}
	a, err := computeActivity(context.Background(), f, nil)
	if err != nil {
		t.Fatalf("computeActivity: %v", err)
	}
	if a.From != 1 || a.Calls["gno.land/r/a"] != 1 {
		t.Fatalf("from = %d, calls = %d; want the whole chain counted", a.From, a.Calls["gno.land/r/a"])
	}
}

// A refresh that runs out of time fails as a whole, so the last good week
// stays served, and no band starts after it gave up.
func TestComputeActivityOutOfTimeFails(t *testing.T) {
	t.Parallel()

	f := &fakeIndexer{tip: weekOfBlocks + 10, t0: time.Unix(0, 0), bandDelay: 40 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := computeActivity(ctx, f, nil); err == nil {
		t.Fatal("a refresh out of time must fail, not return a partial week as fresh")
	}
	total := (weekOfBlocks + bandWidth) / bandWidth
	if n := len(f.bandsQueried); n >= total {
		t.Errorf("queried %d of %d bands: none should start after the deadline", n, total)
	}
}

// The indexer reports gas per transaction: it is shared evenly between the
// messages that do work (calls, runs, deploys), so a call batched with a run
// gets half. A plain send does no VM work and takes no share; a failed
// transaction counts for nothing.
func TestCountBandSharesGasBetweenCalls(t *testing.T) {
	t.Parallel()

	batched := call(5, true, "g1x", "gno.land/r/a")
	run, send := indexer.Message{}, indexer.Message{}
	run.Value.Type, send.Value.Type = "MsgRun", "BankMsgSend"
	batched.Messages = append(batched.Messages, run, send)
	batched.GasUsed = 300
	pair := call(6, true, "g1x", "gno.land/r/a")
	pair.Messages = append(pair.Messages, call(6, true, "g1x", "gno.land/r/b").Messages...)
	pair.GasUsed = 1000
	failed := call(7, false, "g1y", "gno.land/r/a")
	failed.GasUsed = 1000

	b := countBand([]indexer.Tx{batched, pair, failed}, true)
	if b.gas["gno.land/r/a"] != 150+500 || b.gas["gno.land/r/b"] != 500 {
		t.Errorf("gas = %v, want r/a 650 (150 + 500), r/b 500", b.gas)
	}
}

// A band whose answer is over the client's size cap is split like one over
// the element cap, rather than failing the whole refresh for the week.
func TestComputeActivitySplitsOversizedBands(t *testing.T) {
	t.Parallel()

	tip := weekOfBlocks + 50_000
	f := &fakeIndexer{tip: tip, t0: time.Unix(0, 0), bytesOver: 5_000,
		calls: map[int][]indexer.Tx{tip - 3: {call(tip-3, true, "g1x", "gno.land/r/a")}}}
	a, err := computeActivity(context.Background(), f, nil)
	if err != nil {
		t.Fatalf("computeActivity: %v", err)
	}
	if a.Calls["gno.land/r/a"] != 1 || a.Partial {
		t.Errorf("calls = %d, partial = %v; want 1, complete", a.Calls["gno.land/r/a"], a.Partial)
	}
}

// A band read only in part is not kept: its missing calls would otherwise
// stay missing until it leaves the window.
func TestComputeActivityDoesNotKeepPartialBands(t *testing.T) {
	t.Parallel()

	tip := weekOfBlocks + 50_000
	f := &fakeIndexer{tip: tip, t0: time.Unix(0, 0), capOver: minBandWidth / 2}
	closed := new(closedBands)
	a, err := computeActivity(context.Background(), f, closed)
	if err != nil || !a.Partial {
		t.Fatalf("computeActivity = partial %v, %v; want a partial window", a.Partial, err)
	}
	if n := len(closed.m); n != 0 {
		t.Errorf("%d partial bands were kept", n)
	}
}

// panickingBandIndexer panics in computeActivity's band goroutines, which
// errgroup runs out of reach of the flight's recover.
type panickingBandIndexer struct{ *fakeIndexer }

func (panickingBandIndexer) CallsBetween(context.Context, int, int) ([]indexer.Tx, error) {
	panic("boom in a band")
}

// A band that panics fails the scan instead of ending gnoweb, and the flight
// logs it once, with the band's stack.
func TestComputeActivityPanickingBandFails(t *testing.T) {
	t.Parallel()

	var logs syncBuffer
	h := New(Deps{
		Indexer: panickingBandIndexer{&fakeIndexer{tip: 100, t0: time.Now().Add(-100 * time.Second)}},
		Imports: fakeImports{},
		Domain:  "gno.land",
		Logger:  logs.logger(),
	})
	if _, err := h.weekActivity(context.Background()); !errors.Is(err, errFetchPanicked) {
		t.Fatalf("weekActivity = %v, want a panicked fetch", err)
	}
	if n := strings.Count(logs.String(), "level=ERROR"); n != 1 || !strings.Contains(logs.String(), "CallsBetween") {
		t.Fatalf("logged %d errors, want one with the band's stack:\n%s", n, logs.String())
	}
}

// failThenPanicIndexer fails the window's first band once another band is
// reading, and panics in the others once the errgroup has cancelled them.
type failThenPanicIndexer struct {
	*fakeIndexer
	reading chan struct{}
}

func (f failThenPanicIndexer) CallsBetween(ctx context.Context, lower, _ int) ([]indexer.Tx, error) {
	if lower == 0 {
		<-f.reading
		return nil, errors.New("indexer down")
	}
	f.reading <- struct{}{}
	<-ctx.Done()
	panic("boom after a sibling failed")
}

// errgroup keeps only the first error: a band that panics after a sibling's
// failure cancelled it must still reach the flight, and its log.
func TestComputeActivityPanicAfterASiblingFailsIsLogged(t *testing.T) {
	t.Parallel()

	var logs syncBuffer
	h := New(Deps{
		Indexer: failThenPanicIndexer{&fakeIndexer{tip: 60_000, t0: time.Now().Add(-60_000 * time.Second)}, make(chan struct{}, 8)},
		Imports: fakeImports{},
		Domain:  "gno.land",
		Logger:  logs.logger(),
	})
	if _, err := h.weekActivity(context.Background()); !errors.Is(err, errFetchPanicked) {
		t.Fatalf("weekActivity = %v, want the panic over the sibling's error", err)
	}
	if n := strings.Count(logs.String(), "level=ERROR"); n != 1 || !strings.Contains(logs.String(), "boom after a sibling failed") {
		t.Fatalf("logged %d errors, want the panic once:\n%s", n, logs.String())
	}
}

type rateChangeIndexer struct{ *fakeIndexer }

func (f rateChangeIndexer) Block(ctx context.Context, h int) (*indexer.Block, error) {
	b, err := f.fakeIndexer.Block(ctx, h)
	if err == nil && h <= f.tip-rateProbe {
		b.Time = b.Time.Add(-time.Duration(f.tip-rateProbe-h) * time.Second)
	}
	return b, err
}

func TestWeeklyUsersWindow(t *testing.T) {
	t.Parallel()

	const pkg = "gno.land/r/demo/page"
	f := rateChangeIndexer{&fakeIndexer{tip: 700000, t0: time.Unix(0, 0), calls: map[int][]indexer.Tx{
		300000: {call(300000, true, "past", pkg)},
		699999: {call(699999, true, "recent", pkg)},
	}}}
	ctx := context.Background()
	a, err := computeActivity(ctx, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.Until.Sub(a.Since) > activityWindow {
		t.Errorf("window span = %s, want at most %s", a.Until.Sub(a.Since), activityWindow)
	}
	if got := a.Callers[pkg]; got != 1 {
		t.Errorf("want one weekly user, got %d (from=%d since=%s until=%s)", got, a.From, a.Since, a.Until)
	}
}

type slowDownIndexer struct{ *fakeIndexer }

func (f slowDownIndexer) Block(ctx context.Context, h int) (*indexer.Block, error) {
	b, err := f.fakeIndexer.Block(ctx, h)
	if err == nil && h > f.tip-rateProbe {
		b.Time = b.Time.Add(time.Duration(h-f.tip+rateProbe) * time.Second)
	}
	return b, err
}

func TestWeeklyUsersWindowSlow(t *testing.T) {
	t.Parallel()

	const pkg = "gno.land/r/demo/page"
	f := slowDownIndexer{&fakeIndexer{tip: 700000, t0: time.Unix(0, 0), calls: map[int][]indexer.Tx{
		288000: {call(288000, true, "fivedays", pkg)},
		699999: {call(699999, true, "recent", pkg)},
	}}}
	ctx := context.Background()
	a, err := computeActivity(ctx, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := a.Callers[pkg]; got != 2 {
		t.Errorf("want two weekly users, got %d (from=%d since=%s until=%s)", got, a.From, a.Since, a.Until)
	}
}

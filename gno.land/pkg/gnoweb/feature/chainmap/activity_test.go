package chainmap

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gnolang/gno/gno.land/pkg/gnoweb/components"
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

// changingRate switches block intervals at height change, produced at t0.
type changingRate struct {
	*fakeIndexer
	change        int
	before, after time.Duration
}

func (f changingRate) Block(ctx context.Context, height int) (*indexer.Block, error) {
	b, err := f.fakeIndexer.Block(ctx, height)
	if err != nil {
		return nil, err
	}
	interval := f.after
	if height < f.change {
		interval = f.before
	}
	b.Time = f.t0.Add(time.Duration(height-f.change) * interval)
	return b, nil
}

func TestWeeklyUsersAcrossRateChanges(t *testing.T) {
	t.Parallel()

	const pkg = "gno.land/r/demo/page"
	for _, tc := range []struct {
		name                       string
		tip, change                int
		before, after              time.Duration
		early, wantFrom, wantUsers int
	}{
		// The earlier call is over nine days old in the first case and five days old in the second.
		{"faster", 700_000, 680_000, 2 * time.Second, time.Second, 300_000, 387_600, 1},
		{"slower", 700_000, 680_000, time.Second, 2 * time.Second, 288_000, 115_200, 2},
		// A chain with few blocks can still span more than a week.
		{"gap", 4, 3, 8 * 24 * time.Hour, time.Second, 2, 3, 1},
		{"tip alone", 4, 3, time.Second, 8 * 24 * time.Hour, 2, 4, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			recent := tc.tip - 1
			f := changingRate{
				fakeIndexer: &fakeIndexer{tip: tc.tip, t0: time.Unix(int64(tc.change), 0), calls: map[int][]indexer.Tx{
					tc.early: {call(tc.early, true, "early", pkg)},
					recent:   {call(recent, true, "recent", pkg)},
				}},
				change: tc.change, before: tc.before, after: tc.after,
			}
			a, err := computeActivity(t.Context(), f, nil)
			if err != nil {
				t.Fatal(err)
			}
			var card components.PackageCard
			fillActivity(&card, a, pkg)
			if card.WeeklyUsers != tc.wantUsers || card.AtLeast || a.Partial {
				t.Errorf("weekly users = %d, at least = %t, partial = %t; want %d, complete", card.WeeklyUsers, card.AtLeast, a.Partial, tc.wantUsers)
			}
			start, err := f.Block(t.Context(), tc.wantFrom)
			if err != nil {
				t.Fatal(err)
			}
			if a.From != tc.wantFrom || !a.Since.Equal(start.Time) {
				t.Errorf("window starts at %d (%v), want %d (%v)", a.From, a.Since, tc.wantFrom, start.Time)
			}
		})
	}
}

type jitteredChain struct {
	changingRate
	lookups int
}

func (f *jitteredChain) Block(ctx context.Context, height int) (*indexer.Block, error) {
	f.lookups++
	b, err := f.changingRate.Block(ctx, height)
	if err != nil {
		return nil, err
	}
	b.Time = b.Time.Add(time.Duration(height%7) * 10 * time.Millisecond)
	return b, nil
}

func TestWindowStartLookups(t *testing.T) {
	t.Parallel()

	// A small rate change and jitter put the estimate about 300 blocks
	// either side of the cutoff. Each Block call is a serial round trip.
	for _, tc := range []struct {
		name     string
		before   time.Duration
		wantFrom int
	}{
		{"estimate too early", time.Second + 500*time.Microsecond, 795_493},
		{"estimate too late", time.Second - 500*time.Microsecond, 794_908},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			f := &jitteredChain{changingRate: changingRate{
				fakeIndexer: &fakeIndexer{tip: 1_400_000, t0: time.Unix(0, 0)},
				change:      1_380_000, before: tc.before, after: time.Second,
			}}
			from, _, _, err := windowStart(t.Context(), f, f.tip)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("from %d, %d block lookups", from, f.lookups)
			if from != tc.wantFrom {
				t.Errorf("window starts at %d, want %d", from, tc.wantFrom)
			}
			if f.lookups > 8 {
				t.Errorf("made %d block lookups, want at most 8", f.lookups)
			}
		})
	}
}

// limitedHistory models an indexer whose first block can be above one.
type limitedHistory struct {
	changingRate
	first int
	err   error
}

func (f limitedHistory) Block(ctx context.Context, height int) (*indexer.Block, error) {
	if height < f.first {
		return nil, f.err
	}
	return f.changingRate.Block(ctx, height)
}

func TestWeeklyUsersWithLimitedHistory(t *testing.T) {
	t.Parallel()

	const (
		pkg = "gno.land/r/demo/page"
		tip = 1_400_000
	)
	for _, tc := range []struct {
		name     string
		first    int
		recent   time.Duration
		wantFrom int
	}{
		{"estimate at boundary", 704_053, 1001 * time.Millisecond, 795_805},
		{"estimate inside week", 704_053, 1100 * time.Millisecond, 797_783},
		{"estimate below first block", 750_000, 900 * time.Millisecond, 793_787},
		{"rate probe below first block", 1_385_000, 41 * time.Second, 1_385_249},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			from := tc.wantFrom
			f := limitedHistory{
				changingRate: changingRate{
					fakeIndexer: &fakeIndexer{tip: tip, t0: time.Unix(0, 0), calls: map[int][]indexer.Tx{
						from - 1: {call(from-1, true, "old", pkg)},
						from:     {call(from, true, "inside", pkg)},
						tip:      {call(tip, true, "tip", pkg)},
					}},
					change: 1_380_000, before: 1001 * time.Millisecond, after: tc.recent,
				},
				first: tc.first, err: indexer.ErrNotFound,
			}
			a, err := computeActivity(t.Context(), f, nil)
			if err != nil {
				t.Fatal(err)
			}
			var card components.PackageCard
			fillActivity(&card, a, pkg)
			if a.From != from || card.WeeklyUsers != 2 || card.AtLeast || a.Partial {
				t.Errorf("from %d, users %d, partial %t; want %d, 2 users, complete", a.From, card.WeeklyUsers, a.Partial, from)
			}
		})
	}
}

func TestWindowStartNeedsAConfirmedBoundary(t *testing.T) {
	t.Parallel()

	// The first available block falls just inside the week. Its predecessor
	// could also be in the week, so a complete count cannot be established.
	for _, want := range []error{indexer.ErrNotFound, errors.New("indexer down")} {
		f := limitedHistory{
			changingRate: changingRate{
				fakeIndexer: &fakeIndexer{tip: 1_400_000, t0: time.Unix(0, 0)},
				change:      1_380_000, before: 1001 * time.Millisecond, after: 1001 * time.Millisecond,
			},
			first: 795_805, err: want,
		}
		if _, err := computeActivity(t.Context(), f, nil); !errors.Is(err, want) {
			t.Errorf("got %v, want %v", err, want)
		}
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

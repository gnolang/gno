package chainmap

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestFlightServesAFreshAnswerWithoutFetching(t *testing.T) {
	t.Parallel()

	f := &flight[int]{ttl: time.Minute, timeout: time.Second, max: 4}
	var fetches atomic.Int32
	fetch := func(context.Context) (int, error) { fetches.Add(1); return 7, nil }
	for range 3 {
		if v, err := f.get(context.Background(), "k", fetch); v != 7 || err != nil {
			t.Fatalf("get = %d, %v", v, err)
		}
	}
	if n := fetches.Load(); n != 1 {
		t.Fatalf("fetched %d times, want once", n)
	}
}

// A stale answer comes back at once, and the refresh it started lands for
// the next reader.
func TestFlightServesStaleWhileRefreshing(t *testing.T) {
	t.Parallel()

	f := &flight[int]{ttl: time.Minute, timeout: time.Second, max: 1, stale: true}
	f.store("k", 1, nil)
	f.entries["k"] = flightEntry[int]{val: 1, at: time.Now().Add(-2 * time.Minute)}

	release := make(chan struct{})
	v, err := f.get(context.Background(), "k", func(context.Context) (int, error) { <-release; return 2, nil })
	if v != 1 || err != nil {
		t.Fatalf("get = %d, %v; want the stale answer at once", v, err)
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if e, ok := f.fresh("k"); ok && e.val == 2 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the refresh never landed")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A failure is remembered for errTTL, so a backend that is down is not asked
// again by every reader; a stale flight keeps its last good answer instead.
func TestFlightRemembersFailures(t *testing.T) {
	t.Parallel()

	boom := errors.New("down")
	f := &flight[int]{ttl: time.Minute, errTTL: time.Minute, timeout: time.Second, max: 4}
	var fetches atomic.Int32
	fail := func(context.Context) (int, error) { fetches.Add(1); return 0, boom }
	for range 3 {
		if _, err := f.get(context.Background(), "k", fail); !errors.Is(err, boom) {
			t.Fatalf("err = %v, want the failure", err)
		}
	}
	if n := fetches.Load(); n != 1 {
		t.Fatalf("fetched %d times, want once: the failure is remembered", n)
	}

	s := &flight[int]{ttl: time.Minute, errTTL: time.Minute, timeout: time.Second, max: 1, stale: true}
	s.entries = map[string]flightEntry[int]{"k": {val: 5, at: time.Now().Add(-2 * time.Minute)}}
	if e := s.store("k", 0, boom); e.err != nil || e.val != 5 {
		t.Fatalf("store = %+v, want the last good answer kept", e)
	}
	if e, ok := s.fresh("k"); !ok || e.val != 5 {
		t.Fatal("after a failed refresh the last good answer must hold for errTTL")
	}

	n := &flight[int]{ttl: time.Minute, timeout: time.Second, max: 4}
	n.store("k", 0, boom)
	if _, ok := n.fresh("k"); ok {
		t.Fatal("with no errTTL a failure must not be remembered")
	}
}

func TestFlightIsBounded(t *testing.T) {
	t.Parallel()

	f := &flight[int]{ttl: time.Minute, timeout: time.Second, max: 8}
	for i := range 20 {
		f.store(fmt.Sprint(i), i, nil)
	}
	if len(f.entries) != 8 {
		t.Fatalf("entries = %d, want the cap 8", len(f.entries))
	}
	if _, ok := f.fresh("0"); ok {
		t.Error("the oldest answer must be the one evicted")
	}
}

func TestFlightExpires(t *testing.T) {
	t.Parallel()

	f := &flight[int]{ttl: time.Minute, timeout: time.Second, max: 1}
	f.entries = map[string]flightEntry[int]{"k": {val: 1, at: time.Now().Add(-2 * time.Minute)}}
	if _, ok := f.fresh("k"); ok {
		t.Error("an expired answer must not be served as fresh")
	}
}

// A reader already out of time starts no fetch: under an expired deadline a
// loop over keys would otherwise launch every fetch at once.
func TestFlightStartsNothingForAnExpiredReader(t *testing.T) {
	t.Parallel()

	f := &flight[int]{ttl: time.Minute, timeout: time.Second, max: 4}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var fetches atomic.Int32
	_, err := f.get(ctx, "k", func(context.Context) (int, error) { fetches.Add(1); return 1, nil })
	if !errors.Is(err, ErrPending) {
		t.Fatalf("err = %v, want ErrPending", err)
	}
	time.Sleep(20 * time.Millisecond)
	if fetches.Load() != 0 {
		t.Fatal("an expired reader started a fetch")
	}
}

// A reader whose wait already ran out still gets a stale flight's last good
// answer, and starts no fetch.
func TestFlightServesStaleToAnExpiredReader(t *testing.T) {
	t.Parallel()

	f := &flight[int]{ttl: time.Minute, timeout: time.Second, max: 4, stale: true}
	f.entries = map[string]flightEntry[int]{"k": {val: 1, at: time.Now().Add(-2 * time.Minute)}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var fetches atomic.Int32
	v, err := f.get(ctx, "k", func(context.Context) (int, error) { fetches.Add(1); return 2, nil })
	if v != 1 || err != nil {
		t.Fatalf("get = %d, %v; want the stale answer", v, err)
	}
	time.Sleep(20 * time.Millisecond)
	if fetches.Load() != 0 {
		t.Fatal("an expired reader started a fetch")
	}
}

// A fetch that panics is a failure, remembered like one, and every reader
// waiting on it gets the error.
func TestFlightRecoversAPanickingFetch(t *testing.T) {
	t.Parallel()

	var logs syncBuffer
	f := &flight[int]{ttl: time.Minute, errTTL: time.Minute, timeout: time.Second, max: 4, logger: logs.logger()}
	_, err := f.get(context.Background(), "k", func(context.Context) (int, error) { panic("boom") })
	if !errors.Is(err, errFetchPanicked) {
		t.Fatalf("err = %v, want errFetchPanicked", err)
	}
	if e, ok := f.fresh("k"); !ok || !errors.Is(e.err, errFetchPanicked) {
		t.Fatal("the failure must be remembered")
	}
}

// Kept answers go last: keys nobody bounds push out each other, not them.
func TestFlightEvictsKeptAnswersLast(t *testing.T) {
	t.Parallel()

	f := &flight[int]{ttl: time.Minute, timeout: time.Second, max: 4, keep: func(v int) bool { return v == 0 }}
	f.store("genesis", 0, nil)
	for i := 1; i <= 20; i++ {
		f.store(fmt.Sprint(i), i, nil)
	}
	if _, ok := f.fresh("genesis"); !ok {
		t.Fatal("a kept answer was evicted while others were left")
	}
	if _, ok := f.fresh("16"); ok {
		t.Error("the oldest other answer must be the one evicted")
	}

	// Once only kept answers are left, the oldest of them goes.
	g := &flight[int]{ttl: time.Minute, timeout: time.Second, max: 2, keep: func(int) bool { return true }}
	for _, k := range []string{"a", "b", "c"} {
		g.store(k, 0, nil)
	}
	if _, ok := g.fresh("a"); ok || len(g.entries) != 2 {
		t.Error("with every answer kept, the oldest must go")
	}
}

// Only the reader's own wait is pending. A fetch that failed on its own
// deadline is a failure, and must not read as "still working".
func TestFlightTellsPendingFromFailedOnADeadline(t *testing.T) {
	t.Parallel()

	f := &flight[int]{ttl: time.Minute, errTTL: time.Minute, timeout: time.Second, max: 4}
	_, err := f.get(context.Background(), "k", func(context.Context) (int, error) {
		return 0, context.DeadlineExceeded
	})
	if err == nil || errors.Is(err, ErrPending) {
		t.Fatalf("err = %v, want the failure, not ErrPending", err)
	}
	if _, err := f.get(context.Background(), "k", nil); errors.Is(err, ErrPending) {
		t.Fatal("a remembered failure must not read as pending")
	}

	slow := &flight[int]{ttl: time.Minute, timeout: time.Second, max: 4}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	_, err = slow.get(ctx, "k", func(c context.Context) (int, error) { <-c.Done(); return 0, c.Err() })
	if !errors.Is(err, ErrPending) {
		t.Fatalf("err = %v, want ErrPending for the reader's own wait", err)
	}
}

// An answer marked partial is kept only as long as a failure, so a reload
// soon retries the reads that failed.
func TestFlightKeepsPartialAnswersBriefly(t *testing.T) {
	t.Parallel()

	f := &flight[int]{ttl: time.Hour, errTTL: time.Minute, timeout: time.Second, max: 4, partial: func(v int) bool { return v < 0 }}
	f.entries = map[string]flightEntry[int]{
		"partial":  {val: -1, at: time.Now().Add(-2 * time.Minute)},
		"complete": {val: 1, at: time.Now().Add(-2 * time.Minute)},
	}
	if _, ok := f.fresh("partial"); ok {
		t.Error("a partial answer outlived errTTL")
	}
	if _, ok := f.fresh("complete"); !ok {
		t.Error("a complete answer expired before ttl")
	}
}

// A fetch past its timeout is ended, and get says why.
func TestFlightTimeoutCancelsTheFetch(t *testing.T) {
	t.Parallel()

	f := &flight[int]{ttl: time.Minute, timeout: 10 * time.Millisecond, max: 1}
	var seen error
	_, err := f.get(context.Background(), "k", func(ctx context.Context) (int, error) {
		<-ctx.Done()
		seen = ctx.Err()
		return 0, ctx.Err()
	})
	if !errors.Is(seen, context.Canceled) {
		t.Errorf("fetch ended with %v, want context.Canceled", seen)
	}
	if !errors.Is(err, errFetchTimeout) {
		t.Errorf("get = %v, want errFetchTimeout", err)
	}
}

// A reader leaving does not end the fetch it started: the answer lands for
// the next reader.
func TestFlightFetchOutlivesItsReader(t *testing.T) {
	t.Parallel()

	f := &flight[int]{ttl: time.Minute, timeout: time.Second, max: 1}
	ctx, cancel := context.WithCancel(context.Background())
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := f.get(ctx, "k", func(fctx context.Context) (int, error) {
			close(started)
			<-release
			return 7, fctx.Err()
		})
		done <- err
	}()
	<-started
	cancel()
	if err := <-done; !errors.Is(err, ErrPending) {
		t.Fatalf("get = %v, want ErrPending for the reader who left", err)
	}
	close(release)
	// Joins the running fetch or reads what it stored: never fetches again.
	v, err := f.get(context.Background(), "k", func(context.Context) (int, error) {
		t.Error("fetched again: the first fetch stored nothing")
		return 0, nil
	})
	if v != 7 || err != nil {
		t.Fatalf("get = %d, %v; want the answer of the fetch whose reader left", v, err)
	}
}

// A panic on a warm stale flight is served over by the last good answer, so
// no reader sees it: the flight logs it, once, and the answer stops counting
// as current until a refresh succeeds.
func TestFlightLogsAPanicOnceAndMarksTheAnswer(t *testing.T) {
	t.Parallel()

	var logs syncBuffer
	f := &flight[int]{ttl: time.Minute, errTTL: time.Minute, timeout: time.Second, max: 1, stale: true,
		logger: logs.logger()}
	f.entries = map[string]flightEntry[int]{"k": {val: 1, at: time.Now().Add(-2 * time.Minute)}}

	for range 3 {
		if v, err := f.get(context.Background(), "k", func(context.Context) (int, error) { panic("boom") }); v != 1 || err != nil {
			t.Fatalf("get = %d, %v; want the last good answer", v, err)
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, ok := f.current("k"); !ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the failed refresh never marked the answer")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if v, ok := f.held("k"); v != 1 || !ok {
		t.Fatalf("held = %d, %v; want the last good answer kept", v, ok)
	}
	if n := strings.Count(logs.String(), "level=ERROR"); n != 1 {
		t.Fatalf("logged %d errors, want 1:\n%s", n, logs.String())
	}

	f.store("k", 2, nil)
	if v, ok := f.current("k"); v != 2 || !ok {
		t.Fatalf("current = %d, %v; a refresh that succeeds is current again", v, ok)
	}
}

// A flight that remembers no failure still remembers a panic, so a read that
// panics is logged once a minute, not once per reader.
func TestFlightRemembersAPanicWithoutErrTTL(t *testing.T) {
	t.Parallel()

	var logs syncBuffer
	f := &flight[int]{ttl: time.Minute, timeout: time.Second, max: 4, logger: logs.logger()}
	for range 3 {
		if _, err := f.get(context.Background(), "k", func(context.Context) (int, error) { panic("boom") }); !errors.Is(err, errFetchPanicked) {
			t.Fatalf("get = %v, want the panicked fetch", err)
		}
	}
	if n := strings.Count(logs.String(), "level=ERROR"); n != 1 {
		t.Fatalf("logged %d errors, want 1:\n%s", n, logs.String())
	}
	if _, err := f.get(context.Background(), "other", func(context.Context) (int, error) { return 0, errors.New("down") }); err == nil {
		t.Fatal("want the failure")
	}
	if _, ok := f.fresh("other"); ok {
		t.Fatal("any other failure is still not remembered")
	}
}

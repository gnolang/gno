package chainmap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/singleflight"
)

// ErrPending is returned when a reader's own wait ran out before the answer
// came. The fetch carries on; a reader can say "still working" for this
// error, and only for this one, since a fetch that failed on a deadline is a
// failure.
var ErrPending = errors.New("answer still pending")

// errTransient marks a fetch error that says nothing about the answer, such
// as no capacity or no budget to start the fetch: it is returned, to the
// reader who started the fetch and to any that joined it, but never
// remembered.
var errTransient = errors.New("transient")

// errFetchTimeout is why a fetch that ran past its flight's timeout ended.
var errFetchTimeout = errors.New("fetch timed out")

// errFetchPanicked is why a fetch that panicked ended.
var errFetchPanicked = errors.New("fetch panicked")

// flight memoizes one answer per key and refreshes it on request. It runs
// nothing in the background: a fetch is started by a reader, detached from
// that reader so a closed tab does not waste the work, and shared by every
// reader asking for the same key while it runs.
type flight[T any] struct {
	// ttl is how long an answer is served as fresh.
	ttl time.Duration
	// errTTL is how long a failure is remembered, so a failing backend is not
	// asked again by every reader. Zero remembers none but a panic, which is
	// kept failureTTL.
	errTTL time.Duration
	// timeout bounds one fetch, whoever started it. A fetch cut short is a
	// failure here.
	timeout time.Duration
	// max bounds the number of keys; the oldest answer goes first, a kept
	// one last.
	max int
	// stale serves an expired answer at once while it is refreshed.
	stale bool
	// partial, when set, marks answers kept only for errTTL, like failures:
	// an answer some reads failed to complete is worth retrying soon.
	partial func(T) bool
	// keep, when set, marks answers evicted only once no other is left, so
	// keys a caller does not bound cannot push out the ones it does.
	keep func(T) bool
	// logger reports a recovered panic, once per panic; nil is slog.Default.
	logger *slog.Logger

	mu      sync.Mutex
	entries map[string]flightEntry[T]
	// stored numbers the answers in the order they were stored, which is the
	// eviction order: clocks too coarse to tell two stores apart would leave
	// "oldest" to map order.
	stored uint64
	group  singleflight.Group
}

type flightEntry[T any] struct {
	val T
	err error
	at  time.Time
	seq uint64
	// failed is set on a good answer a stale flight kept when the refresh
	// after it failed.
	failed bool
}

// fresh returns the answer for key if it is still fresh.
func (f *flight[T]) fresh(key string) (flightEntry[T], bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.entries[key]
	if !ok {
		return e, false
	}
	ttl := f.ttl
	if e.err != nil || (f.partial != nil && f.partial(e.val)) {
		ttl = f.errTTL
		if errors.Is(e.err, errFetchPanicked) {
			ttl = max(ttl, failureTTL)
		}
	}
	return e, time.Since(e.at) < ttl
}

// get answers key, fetching it when no fresh answer is held, and waits for
// the fetch only as long as ctx allows; the fetch carries on for the next
// reader.
func (f *flight[T]) get(ctx context.Context, key string, fetch func(context.Context) (T, error)) (T, error) {
	if e, ok := f.fresh(key); ok {
		return e.val, e.err
	}
	// A reader already out of time starts nothing: a loop over keys under an
	// expired deadline would otherwise launch every fetch at once. A stale
	// flight still serves what it holds.
	if err := ctx.Err(); err != nil {
		if v, ok := f.held(key); ok && f.stale {
			return v, nil
		}
		var zero T
		return zero, fmt.Errorf("%w: %w", ErrPending, err)
	}

	ch := f.group.DoChan(key, func() (any, error) {
		// A reader arriving as the previous fetch lands must not start
		// another one.
		if e, ok := f.fresh(key); ok {
			return e, nil
		}
		val, err := f.run(ctx, fetch)
		// Logged here, once: a stale flight serves its last good answer over
		// the failure, and a cold one hands it to every reader for errTTL.
		if pe := (*panicError)(nil); errors.As(err, &pe) {
			logger := f.logger
			if logger == nil {
				logger = slog.Default()
			}
			logger.Error("fetch panicked", "key", key, "error", err, "stack", string(pe.stack))
			pe.stack = nil // the failure is remembered for errTTL; its stack need not be
		}
		return f.store(key, val, err), nil
	})

	if f.stale {
		if v, ok := f.held(key); ok {
			return v, nil
		}
	}

	select {
	case res := <-ch:
		e := res.Val.(flightEntry[T])
		return e.val, e.err
	case <-ctx.Done():
		var zero T
		return zero, fmt.Errorf("%w: %w", ErrPending, ctx.Err())
	}
}

// run is one fetch, bounded by the flight's timeout. singleflight re-raises a
// panic on a goroutine of its own, out of reach of net/http's per-request
// recover, where it would end gnoweb: a fetch that panics fails like any
// other.
func (f *flight[T]) run(ctx context.Context, fetch func(context.Context) (T, error)) (val T, err error) {
	defer recovered(&err)
	fctx, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	defer cancel(nil)
	stop := time.AfterFunc(f.timeout, func() { cancel(errFetchTimeout) })
	defer stop.Stop()
	val, err = fetch(fctx)
	if err != nil && errors.Is(context.Cause(fctx), errFetchTimeout) {
		err = fmt.Errorf("%w: %w", errFetchTimeout, err)
	}
	return val, err
}

// panicError is a recovered panic, with the stack it was raised on.
type panicError struct {
	value string
	stack []byte
}

func (e *panicError) Error() string { return errFetchPanicked.Error() + ": " + e.value }
func (e *panicError) Unwrap() error { return errFetchPanicked }

// recovered turns a panic into *err; a fetch defers it.
func recovered(err *error) {
	if r := recover(); r != nil {
		*err = newPanicError(r)
	}
}

func newPanicError(r any) *panicError {
	return &panicError{value: fmt.Sprintf("%.512v", r), stack: debug.Stack()}
}

// workers runs the goroutines a fetch fans out to, out of reach of the
// flight's recover. errgroup neither recovers nor keeps more than the first
// error, so a panic on a worker its sibling's failure cancelled would go
// unlogged: Wait returns the first panic over any other error.
type workers struct {
	g        *errgroup.Group
	panicked atomic.Pointer[panicError]
}

func (w *workers) Go(fn func() error) {
	w.g.Go(func() (err error) {
		defer w.recover(&err)
		return fn()
	})
}

func (w *workers) recover(err *error) {
	if r := recover(); r != nil {
		pe := newPanicError(r)
		w.panicked.CompareAndSwap(nil, pe)
		*err = pe
	}
}

func (w *workers) Wait() error {
	err := w.g.Wait()
	if pe := w.panicked.Load(); pe != nil {
		return pe
	}
	return err
}

// held returns key's last good answer, however old, without fetching.
func (f *flight[T]) held(key string) (T, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.entries[key]
	return e.val, ok && e.err == nil
}

// current is held, less an answer whose last refresh failed: a backend that
// stopped answering.
func (f *flight[T]) current(key string) (T, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.entries[key]
	return e.val, ok && e.err == nil && !e.failed
}

// store records an answer, evicting the oldest when full, and returns what
// readers get. A failure is remembered for errTTL; a stale flight keeps
// serving its last good answer instead, and asks again after errTTL.
func (f *flight[T]) store(key string, val T, err error) flightEntry[T] {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stored++
	e := flightEntry[T]{val: val, err: err, at: time.Now(), seq: f.stored}
	if err != nil {
		// A panic is remembered even where no other failure is, or each
		// reader would log it again.
		if errors.Is(err, errTransient) || (f.errTTL == 0 && !errors.Is(err, errFetchPanicked)) {
			return e
		}
		if old, ok := f.entries[key]; ok && f.stale && old.err == nil {
			old.at = time.Now().Add(f.errTTL - f.ttl)
			old.failed = true
			f.entries[key] = old
			return old
		}
	}
	if f.entries == nil {
		f.entries = make(map[string]flightEntry[T])
	}
	if _, ok := f.entries[key]; !ok && len(f.entries) >= f.max {
		var oldest string
		var oldestKept bool
		for k, old := range f.entries {
			kept := f.keep != nil && old.err == nil && f.keep(old.val)
			if oldest == "" || (oldestKept && !kept) || (kept == oldestKept && old.seq < f.entries[oldest].seq) {
				oldest, oldestKept = k, kept
			}
		}
		delete(f.entries, oldest)
	}
	f.entries[key] = e
	return e
}

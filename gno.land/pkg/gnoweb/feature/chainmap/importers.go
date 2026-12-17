package chainmap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/gnolang/gno/gno.land/pkg/gnoweb/feature/internal/flight"
	"github.com/gnolang/gno/gno.land/pkg/gnoweb/indexer"
)

const (
	// importersTTL is how long an answer, and a candidate's imports, are
	// served. A new importer needs a deploy, and the page states the block
	// it is as of.
	importersTTL = 10 * time.Minute

	// importersTimeout bounds one lookup. On gnoland-1 in October 2026 the
	// scan took about 5 s and checking gno.land/p/nt/avl/v0's 265 candidates
	// another 38 s (qdoc averaged 1.1 s on the public RPC). A reader waits
	// depsWait at most; the lookup finishes for the next one.
	importersTimeout = 60 * time.Second

	// scanBand is the height span of one candidate query. A whole-chain scan
	// took 4.9 s on gnoland-1 in October 2026, past the indexer client's 4 s
	// request timeout; bands of this width took 0.6 to 1.6 s unloaded.
	scanBand = 75_000

	// scanConcurrency bounds the band queries in flight for one lookup.
	scanConcurrency = 2

	// maxLookups bounds the lookups running at once across all readers. Each
	// is a whole-chain scan plus up to maxCandidates node reads; the per-IP
	// limiter alone lets many addresses run them side by side. A lookup that
	// finds no free slot is refused at once rather than queued, so waiting
	// never eats its budget.
	maxLookups = 2

	// maxCandidates bounds the chain reads one lookup makes. Past it the
	// answer is "at least": gno.land/p/nt/avl/v0 had 265 candidates.
	maxCandidates = 400

	// checkConcurrency bounds the qdoc reads in flight for one lookup.
	checkConcurrency = 8

	// importReadTimeout bounds one candidate's qdoc read.
	importReadTimeout = 10 * time.Second

	// LookupsPerMinute and LookupsBurst bound the importer lookups one
	// address may start: a reader browsing dependencies starts a few, not
	// dozens. A lookup only a cached answer serves, or one joining another
	// in flight, is not charged.
	LookupsPerMinute = 6
	LookupsBurst     = 3

	// maxImporterEntries and maxImportEntries bound the caches, so a crawler
	// walking every package cannot grow them without limit.
	maxImporterEntries = 512
	maxImportEntries   = 4096
)

var (
	// ErrRateLimited is returned when a reader asks for more lookups than
	// the limiter allows. It is not remembered.
	ErrRateLimited = fmt.Errorf("%w: too many requests", flight.ErrTransient)

	// ErrNotLive is what an ImportReader returns for a path with no live
	// package.
	ErrNotLive = errors.New("package is not live")

	// ErrBusy is returned when every lookup slot is taken. It is not
	// remembered: the next reader may find a free slot.
	ErrBusy = fmt.Errorf("%w: every lookup slot is taken", flight.ErrTransient)
)

// Importers are the live packages whose non-test source imports a package.
//
// The indexer only proposes candidates: it can say which deploys quote the
// import path, not which package in a batched deploy did, nor whether the
// quote is an import, a test import or a string. Each candidate is then
// checked against the chain's own import list, so every path here is an
// import as of the chain's current state.
type Importers struct {
	// Paths are fully qualified and sorted.
	Paths []string
	// Capped is set when the search stopped at a limit: the indexer capped a
	// band, or there were more than maxCandidates. A retry cannot lift it.
	Capped bool
	// Unread is set when a candidate read failed or ran out of time, which a
	// retry can complete. The answer is then kept only briefly.
	Unread bool
	// AsOf is the indexer's last block when the lookup ran.
	AsOf int
}

// importerFlights hold the answers per package, and each candidate's imports
// so that lookups for packages sharing importers read them once.
type importerFlights struct {
	answers *flight.Flight[*Importers]
	imports *flight.Flight[[]string]
	// slots admits maxLookups lookups at a time.
	slots chan struct{}
}

func newImporterFlights(logger *slog.Logger) importerFlights {
	return importerFlights{
		slots: make(chan struct{}, maxLookups),
		answers: &flight.Flight[*Importers]{
			TTL: importersTTL, ErrTTL: failureTTL, Timeout: importersTimeout, Max: maxImporterEntries,
			Partial: func(imp *Importers) bool { return imp != nil && imp.Unread },
			Logger:  logger,
		},
		// A failure is not remembered: ErrNotLive turns into imports the
		// moment a parked deploy is approved.
		imports: &flight.Flight[[]string]{TTL: importersTTL, Timeout: importReadTimeout, Max: maxImportEntries, Logger: logger},
	}
}

// Importers answers which live packages import pkgPath, a fully qualified
// package path.
//
// Only the reader who starts a lookup pays for it: the slot and the limiter
// are taken inside the shared fetch, which runs once however many readers
// ask. A held answer, or joining a lookup already running, costs nothing. A
// lookup refused for want of a slot is refused before the limiter is asked,
// so it costs the reader nothing either.
func (h *Handler) Importers(ctx context.Context, r *http.Request, pkgPath string) (*Importers, error) {
	if !h.HasIndexer() {
		return nil, errors.New("no indexer configured")
	}
	return h.importers.answers.Get(ctx, pkgPath, func(ctx context.Context) (*Importers, error) {
		select {
		case h.importers.slots <- struct{}{}:
			defer func() { <-h.importers.slots }()
		default:
			return nil, ErrBusy
		}
		if h.deps.Limiter != nil && !h.deps.Limiter.AllowRequest(r) {
			return nil, ErrRateLimited
		}
		return h.findImporters(ctx, pkgPath)
	})
}

// imports reads a package's imports through the cache the importer checks
// share, so a dependencies page and the lookups it starts read each once.
func (h *Handler) imports(ctx context.Context, pkgPath string) ([]string, error) {
	return h.importers.imports.Get(ctx, pkgPath, func(ctx context.Context) ([]string, error) {
		return h.deps.Imports.Imports(ctx, pkgPath)
	})
}

// findImporters gathers candidates from the indexer, then keeps those whose
// current import list on chain names pkgPath.
func (h *Handler) findImporters(ctx context.Context, pkgPath string) (*Importers, error) {
	asOf, err := h.deps.Indexer.LatestBlockHeight(ctx)
	if err != nil {
		return nil, err
	}
	candidates, capped, err := h.scanCandidates(ctx, pkgPath, asOf)
	if err != nil {
		return nil, err
	}

	imp := &Importers{AsOf: asOf, Capped: capped}
	if len(candidates) > maxCandidates {
		candidates, imp.Capped = candidates[:maxCandidates], true
	}

	var (
		mu sync.Mutex
		g  errgroup.Group
	)
	g.SetLimit(checkConcurrency)
	for _, cand := range candidates {
		if ctx.Err() != nil {
			// Out of time: the rest stay unread, and the answer says so.
			mu.Lock()
			imp.Unread = true
			mu.Unlock()
			break
		}
		g.Go(func() error {
			imports, err := h.imports(ctx, cand)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				if slices.Contains(imports, pkgPath) {
					imp.Paths = append(imp.Paths, cand)
				}
			case errors.Is(err, ErrNotLive):
				// Not live any more, or never was (a parked deploy): it
				// imports nothing today.
			default:
				// Unread, whether the node failed or time ran out: what was
				// checked stands, and the answer says there may be more.
				imp.Unread = true
			}
			return nil
		})
	}
	_ = g.Wait()
	slices.Sort(imp.Paths)
	return imp, nil
}

// scanCandidates lists, once each and sorted, the packages added by every
// deploy quoting pkgPath as a string literal, band by band up to tip. capped
// reports a band the indexer cut short. The first failing band cancels the
// others: the answer is an error either way.
func (h *Handler) scanCandidates(ctx context.Context, pkgPath string, tip int) (paths []string, capped bool, err error) {
	var mu sync.Mutex
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(scanConcurrency)
	w := &flight.Workers{G: g}
	// The bottom band starts below 0: genesis packages live at height 0.
	for lower := -1; lower < tip; lower += scanBand {
		upper := min(lower+scanBand, tip)
		w.Go(func() error {
			// Checked here, not before w.Go, which may block on the limit
			// past the moment the lookup gave up: a band started then would
			// only fail.
			if err := gctx.Err(); err != nil {
				return err
			}
			txs, err := h.deps.Indexer.DeploysQuoting(gctx, pkgPath, lower, upper)
			bandCapped := errors.Is(err, indexer.ErrTooLarge)
			if err != nil && !bandCapped {
				return err
			}
			mu.Lock()
			defer mu.Unlock()
			capped = capped || bandCapped
			for _, tx := range txs {
				for _, m := range tx.Messages {
					if p := m.Path(); m.Type() == "MsgAddPackage" && p != "" && p != pkgPath {
						paths = append(paths, p)
					}
				}
			}
			return nil
		})
	}
	if err := w.Wait(); err != nil {
		return nil, false, err
	}
	slices.Sort(paths)
	return slices.Compact(paths), capped, nil
}

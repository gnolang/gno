package gnoweb

import (
	"context"
	"errors"
	gopath "path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gnolang/gno/gno.land/pkg/gnoweb/components"
	"github.com/gnolang/gno/gno.land/pkg/gnoweb/weburl"
)

// A realm and the pure packages it is built on often share a project
// directory in the same namespace (/r/alice/golf/game next to
// /p/alice/golf/physics), but nothing on chain links them: the only tie is the
// path, so the header calls the other side "matching", never related.

// maxCounterpartPaths caps the listing of the other side's project directory.
// Past it the link still points at the project, only the count is a floor.
const maxCounterpartPaths = 100

// counterpartGrace is how long a rendered page waits for a lookup still in
// flight. The lookup runs alongside the page's own queries, so a node that is
// slow to list paths costs a missing link, never a slower page. $state pages
// are the exception: their lookup starts once the state limiter has let the
// view through, so they wait up to this long after their own queries.
const counterpartGrace = 300 * time.Millisecond

// maxCounterpartLookups caps the lookups in flight. A lookup outlives its
// page by up to counterpartTimeout while holding one of the RPC slots every
// page shares, so without a cap a burst of views on new roots against a slow
// node would take them all and slow unrelated pages down. Past the cap a view
// goes without its link; errors are not cached, so the next view retries.
const maxCounterpartLookups = 4

// errCounterpartBusy reports a lookup skipped because
// maxCounterpartLookups are already in flight.
var errCounterpartBusy = errors.New("too many counterpart lookups in flight")

// counterpartTimeout bounds a lookup on its own: a page that stops waiting
// does not cancel it, so a slow answer still fills the cache.
const counterpartTimeout = 5 * time.Second

// counterpartTTL is how long a project listing is reused. Most pages have no
// counterpart, so caching the empty answers matters as much as the others; a
// package deployed meanwhile shows up within the TTL.
const counterpartTTL = time.Minute

// maxCounterpartEntries bounds the cache; past it, new roots go uncached
// until entries expire.
const maxCounterpartEntries = 4096

// counterpartRoots returns, for a realm or pure package path, the same path on
// the other side (twin) and the project directory it belongs to there (root).
// ok is false for anything else, and for a bare namespace: /u/<name> is where
// a namespace is viewed whole.
func counterpartRoots(pkgPath string) (twin, root string, ok bool) {
	kind, rest, _ := strings.Cut(strings.TrimPrefix(pkgPath, "/"), "/")
	switch kind {
	case "r":
		kind = "p"
	case "p":
		kind = "r"
	default:
		return "", "", false
	}

	segs := strings.Split(strings.Trim(rest, "/"), "/")
	if len(segs) < 2 || slices.Contains(segs, "") {
		return "", "", false
	}

	return "/" + kind + "/" + strings.Join(segs, "/"),
		"/" + kind + "/" + segs[0] + "/" + segs[1],
		true
}

// counterpartTarget picks the page the link opens, given the paths live under
// root, and n, how many packages that page lists; zero means no link.
//
// The twin opens directly unless it has siblings (v0 next to v2); without a
// twin, the only package opens when there is one, and otherwise the deepest
// directory above the twin that holds any. A directory gnoweb shows as a
// listing only when no package lives there, and that listing holds its whole
// subtree, so n counts the subtree. A directory that is itself a package
// opens that package instead, so the link then points at its overview's
// Directories section, which lists direct children only: it holds the twin's
// siblings, or, on the twinless walk, the package's own children when two or
// more match. With fewer the walk names that package alone, since no page
// lists what lies deeper below it.
//
// cut reports a listing that stopped at maxCounterpartPaths before root's
// subtree ended. The twin may then lie past the cut, so the twinless walk
// names no single package rather than the wrong one.
func counterpartTarget(twin, root string, paths []string, cut bool) (target string, n int) {
	members := make([]string, 0, len(paths))
	hasTwin := false
	for _, p := range paths {
		if !isUnder(p, root) || !(weburl.GnoURL{Path: p}).IsValidPath() || strings.Contains(p, "//") {
			continue
		}
		hasTwin = hasTwin || p == twin
		members = append(members, p)
	}

	if hasTwin {
		dir := gopath.Dir(twin)
		siblings := countChildren(members, dir)
		switch {
		case siblings == 1:
			return twin, 1
		case slices.Contains(members, dir):
			return dir + "$source#subpackages", siblings
		default:
			return dir, countUnder(members, dir)
		}
	}

	for dir := twin; ; dir = gopath.Dir(dir) {
		var last string
		for _, m := range members {
			if isUnder(m, dir) {
				n++
				last = m
			}
		}
		switch {
		// The listing is in key order: a cut past dir's subtree ('0' sorts
		// right after '/') leaves dir listed whole.
		case n == 1 && cut && paths[len(paths)-1] < dir+"0":
			return "", 0
		case n == 1:
			return last, 1
		case n > 1 && slices.Contains(members, dir):
			if children := countChildren(members, dir); children > 1 {
				return dir + "$source#subpackages", children
			}
			return dir, 1
		case n > 1:
			return dir, n
		case dir == root:
			return "", 0
		}
	}
}

// countChildren counts the members lying directly below dir.
func countChildren(members []string, dir string) int {
	n := 0
	for _, m := range members {
		if gopath.Dir(m) == dir {
			n++
		}
	}
	return n
}

// countUnder counts the members lying below dir.
func countUnder(members []string, dir string) int {
	n := 0
	for _, m := range members {
		if isUnder(m, dir) {
			n++
		}
	}
	return n
}

// isUnder reports whether p is dir or lies below it. It must not allocate:
// the twinless walk calls it once per member for every level of a request
// path up to 4096 bytes long.
func isUnder(p, dir string) bool {
	return strings.HasPrefix(p, dir) && (len(p) == len(dir) || p[len(dir)] == '/')
}

// counterpartLink builds the header link for a lookup result. cut reports a
// listing that reached maxCounterpartPaths, where n may miss paths past it.
func counterpartLink(target, root string, n int, cut bool) *components.HeaderLink {
	kind, icon := "package", "ico-pure"
	if strings.HasPrefix(root, "/r/") {
		kind, icon = "realm", "ico-realm"
	}
	label := "Matching " + kind
	if n > 1 {
		count := strconv.Itoa(n)
		if cut {
			count += "+"
		}
		label = count + " matching " + kind + "s"
	}
	path, _, _ := strings.Cut(target, "$")
	return &components.HeaderLink{
		Label: label,
		URL:   target,
		Path:  path,
		Icon:  icon,
	}
}

// startCounterpart looks the other side up in the background and returns a
// function that collects the link, or nil when there is none, it failed, or
// it did not arrive within counterpartGrace of being asked for. Views of one
// root share one lookup goroutine and wait on it only inside the returned
// function, so no goroutine per view outlives its request.
func (h *HTTPHandler) startCounterpart(ctx context.Context, gnourl *weburl.GnoURL) func() *components.HeaderLink {
	twin, root, ok := counterpartRoots(gnourl.Path)
	if !ok {
		return func() *components.HeaderLink { return nil }
	}

	// Only the view that starts a lookup runs this; later views of root share
	// its result.
	listing, err := h.counterparts.listing(root, func() (paths []string, err error) {
		defer recoverAsError(&err)
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), counterpartTimeout)
		defer cancel()
		paths, err = h.Client.ListPaths(ctx, gopath.Join(h.Static.Domain, root), maxCounterpartPaths)
		if err != nil {
			h.Logger.Debug("counterpart lookup failed", "root", root, "error", err)
		}
		if len(paths) > maxCounterpartPaths {
			paths = paths[:maxCounterpartPaths]
		}
		return paths, err
	})
	if err != nil {
		h.Logger.Debug("counterpart lookup skipped", "root", root, "error", err)
		return func() *components.HeaderLink { return nil }
	}

	return func() *components.HeaderLink {
		select {
		case <-listing.done:
			return listing.link(twin, root)
		case <-time.After(counterpartGrace):
			return nil
		}
	}
}

// counterpartCache keeps each project listing for counterpartTTL, runs at most
// one lookup per root at a time however many views ask for it, and at most
// maxCounterpartLookups at once. Errors are not kept: a node that failed once
// may answer the next request.
type counterpartCache struct {
	mu       sync.Mutex
	entries  map[string]counterpartEntry
	inflight map[string]*counterpartListing // lookups running, by root
	sweep    time.Time                      // when a full cache next has an entry to drop
	now      func() time.Time               // for tests; time.Now when nil
}

type counterpartEntry struct {
	listing *counterpartListing
	expires time.Time
}

// counterpartListing is a project listing. paths and err are set before done
// closes and read only after it; any number of views wait on one listing by
// receiving from done.
type counterpartListing struct {
	done  chan struct{}
	paths []string
	err   error
}

// link builds the header link to twin's side of root from a listing that is
// done, or returns nil when the lookup failed or nothing matches.
func (l *counterpartListing) link(twin, root string) *components.HeaderLink {
	if l.err != nil {
		return nil
	}
	cut := listingCut(l.paths, root)
	target, n := counterpartTarget(twin, root, l.paths, cut)
	if n == 0 {
		return nil
	}
	return counterpartLink(target, root, n, cut)
}

// listing returns root's listing: the cached one, else the lookup already
// running for root, else a new lookup calling list on a goroutine of its own.
// With maxCounterpartLookups already running it starts none and returns
// errCounterpartBusy.
func (c *counterpartCache) listing(root string, list func() ([]string, error)) (*counterpartListing, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if cached, ok := c.lookup(root); ok {
		return cached, nil
	}
	if running, ok := c.inflight[root]; ok {
		return running, nil
	}
	if len(c.inflight) >= maxCounterpartLookups {
		return nil, errCounterpartBusy
	}
	if c.inflight == nil {
		c.inflight = make(map[string]*counterpartListing)
	}
	listing := &counterpartListing{done: make(chan struct{})}
	c.inflight[root] = listing
	go func() {
		paths, err := list()
		listing.paths, listing.err = paths, err
		c.mu.Lock()
		delete(c.inflight, root)
		if err == nil {
			c.store(root, listing)
		}
		c.mu.Unlock()
		close(listing.done)
	}()
	return listing, nil
}

func (c *counterpartCache) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

// lookup returns root's cached listing. Callers sharing c hold c.mu.
func (c *counterpartCache) lookup(root string) (*counterpartListing, bool) {
	e, ok := c.entries[root]
	if !ok || !c.clock().Before(e.expires) {
		return nil, false
	}
	return e.listing, true
}

// store keeps the listing unless the cache is full of live entries. Callers
// sharing c hold c.mu.
func (c *counterpartCache) store(root string, listing *counterpartListing) {
	now := c.clock()
	if c.entries == nil {
		c.entries = make(map[string]counterpartEntry)
	}
	if len(c.entries) >= maxCounterpartEntries {
		if now.Before(c.sweep) {
			return
		}
		c.sweep = now.Add(counterpartTTL)
		for k, e := range c.entries {
			if !now.Before(e.expires) {
				delete(c.entries, k)
			} else if e.expires.Before(c.sweep) {
				c.sweep = e.expires
			}
		}
		if len(c.entries) >= maxCounterpartEntries {
			return
		}
	}
	c.entries[root] = counterpartEntry{listing: listing, expires: now.Add(counterpartTTL)}
}

// listingCut reports whether a listing stopped at maxCounterpartPaths before
// root's subtree ended. The node lists in key order, where '-' sorts before
// '/', so a sibling such as root+"-x" comes first: comparing against the end
// of root's subtree ('0' sorts right after '/') catches a cut inside it or
// before it.
func listingCut(paths []string, root string) bool {
	return len(paths) >= maxCounterpartPaths && paths[len(paths)-1] < root+"0"
}

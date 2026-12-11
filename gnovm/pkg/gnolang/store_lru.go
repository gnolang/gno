package gnolang

import (
	"cmp"
	"iter"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
)

// lruNodes is the root block-node map when lazy nodes have a package budget.
// It records which package each node belongs to and when that package was
// last read, so trim can drop the coldest packages; lazyBuild brings them back.
type lruNodes struct {
	mu    sync.RWMutex
	m     map[Location]lruEntry
	pkgs  map[string]*lruPkg
	clock atomic.Uint64
	max   int // packages with stored source kept after trim
}

type lruEntry struct {
	bn  BlockNode
	pkg *lruPkg
}

type lruPkg struct {
	path   string
	used   atomic.Uint64
	locs   map[Location]struct{} // guarded by lruNodes.mu
	source int8                  // 1 stored source, -1 none, 0 unknown; guarded by mu
}

func newLRUNodes(max int) *lruNodes {
	return &lruNodes{m: map[Location]lruEntry{}, pkgs: map[string]*lruPkg{}, max: max}
}

func (l *lruNodes) Get(loc Location) (BlockNode, bool) {
	l.mu.RLock()
	e, ok := l.m[loc]
	l.mu.RUnlock()
	if !ok {
		return nil, false
	}
	e.pkg.used.Store(l.clock.Add(1))
	return e.bn, true
}

func (l *lruNodes) Set(loc Location, bn BlockNode) {
	l.mu.Lock()
	defer l.mu.Unlock()
	p := l.pkgs[loc.PkgPath]
	if p == nil {
		p = &lruPkg{path: loc.PkgPath, locs: map[Location]struct{}{}}
		l.pkgs[loc.PkgPath] = p
	}
	p.locs[loc] = struct{}{}
	p.source = 0 // a (re)deploy may have changed it; trim re-checks
	p.used.Store(l.clock.Add(1))
	l.m[loc] = lruEntry{bn, p}
}

func (l *lruNodes) Delete(loc Location) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e, ok := l.m[loc]; ok {
		delete(l.m, loc)
		delete(e.pkg.locs, loc)
		if len(e.pkg.locs) == 0 {
			delete(l.pkgs, e.pkg.path)
		}
	}
}

func (l *lruNodes) Iterate() iter.Seq2[Location, BlockNode] {
	l.mu.RLock()
	snap := make(map[Location]BlockNode, len(l.m))
	for k, e := range l.m {
		snap[k] = e.bn
	}
	l.mu.RUnlock()
	return maps.All(snap)
}

// trim drops the least recently used packages until at most l.max packages
// with stored source remain, and returns how many it dropped. A package goes
// only together with every cached package that imports it, directly or not:
// their nodes point into it. Stdlibs, and packages hasSource says cannot be
// rebuilt (and whatever they import), stay.
func (l *lruNodes) trim(hasSource func(pkgPath string) bool) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	var cands []*lruPkg
	for path, p := range l.pkgs {
		if path == "" || IsStdlib(path) {
			continue
		}
		if p.source == 0 {
			p.source = -1
			if hasSource(path) {
				p.source = 1
			}
		}
		if p.source > 0 {
			cands = append(cands, p)
		}
	}
	if len(cands) <= l.max {
		return 0
	}
	importers := map[string][]string{}
	for path, p := range l.pkgs {
		for loc := range p.locs {
			fn, ok := l.m[loc].bn.(*FileNode)
			if !ok {
				continue
			}
			for _, d := range fn.Decls {
				if id, ok := d.(*ImportDecl); ok && id.PkgPath != path && l.pkgs[id.PkgPath] != nil {
					importers[id.PkgPath] = append(importers[id.PkgPath], path)
				}
			}
		}
	}
	// eff: latest use across the package and everything importing it.
	// depth: 1 + deepest importer, so importers sort before what they import.
	type rank struct{ eff, depth uint64 }
	ranks := map[string]rank{}
	var visit func(string) rank
	visit = func(path string) rank {
		if r, ok := ranks[path]; ok {
			return r
		}
		ranks[path] = rank{^uint64(0), 0} // import cycle guard: never evicted first
		r := rank{l.pkgs[path].used.Load(), 0}
		for _, imp := range importers[path] {
			ri := visit(imp)
			r.eff = max(r.eff, ri.eff)
			r.depth = max(r.depth, ri.depth+1)
		}
		ranks[path] = r
		return r
	}
	for _, p := range cands {
		visit(p.path)
	}
	slices.SortFunc(cands, func(a, b *lruPkg) int {
		ra, rb := ranks[a.path], ranks[b.path]
		return cmp.Or(cmp.Compare(ra.eff, rb.eff), cmp.Compare(ra.depth, rb.depth), cmp.Compare(a.path, b.path))
	})
	evicted := map[string]bool{}
	for _, p := range cands {
		if len(cands)-len(evicted) <= l.max {
			break
		}
		if !slices.ContainsFunc(importers[p.path], func(imp string) bool { return !evicted[imp] }) {
			evicted[p.path] = true
			for loc := range p.locs {
				delete(l.m, loc)
			}
			delete(l.pkgs, p.path)
		}
	}
	return len(evicted)
}

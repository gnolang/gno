package gnolang

import "sync"

// lazyNodes rebuilds a stored package's block nodes on first lookup instead
// of at node start (PoC, off by default). The rebuild is detached from the
// caller: no gas, its store writes are dropped, only its nodes are kept.
type lazyNodes struct {
	root     *defaultStore
	mu       sync.Mutex // one rebuild at a time, process-wide
	built    map[string]bool
	building map[string]bool
}

// EnableLazyBlockNodes turns on lazy rebuild; call on the root store only,
// before any transaction is forked from it.
func (ds *defaultStore) EnableLazyBlockNodes() {
	if !ds.publishesDirectly() {
		panic("EnableLazyBlockNodes must be called on the root store")
	}
	ds.lazy = &lazyNodes{
		root:     ds,
		built:    make(map[string]bool),
		building: make(map[string]bool),
	}
}

// lazyBuild rebuilds pkgPath's nodes into the root map if they were never
// built; it reports whether a rebuild ran.
func (ds *defaultStore) lazyBuild(pkgPath string) bool {
	lz := ds.lazy
	if pkgPath == "" {
		return false
	}
	if !ds.lazyHeld {
		lz.mu.Lock()
		defer lz.mu.Unlock()
	}
	if lz.built[pkgPath] || lz.building[pkgPath] {
		return false
	}
	// The caller already sees this package's node: it is (re)deploying it, so
	// its view may hold source that is not committed yet. Never publish that.
	if _, ok := ds.cacheNodes.Get(PackageNodeLocation(pkgPath)); ok {
		return false
	}
	// Built from the caller's view of state (cache-wrapped, never written),
	// so a query sees its own snapshot and a tx sees what it has written.
	root := lz.root
	fork := root.BeginTransaction(ds.baseStore.CacheWrap(), ds.iavlStore.CacheWrap(), nil, nil).(transactionStore)
	fork.preprocessAlloc = nil
	fork.lazyHeld = true
	mpkg := fork.getMemPackage(pkgPath, true)
	if mpkg == nil {
		return false
	}
	lz.building[pkgPath] = true
	defer delete(lz.building, pkgPath)

	m := NewMachineWithOptions(MachineOptions{Store: fork, BoundedPanicRender: true})
	defer m.Release()
	m.preprocessMemPackageNodes(mpkg)
	// Seal and publish the nodes only; types and objects die with the fork.
	fork.Write()
	lz.built[pkgPath] = true
	return true
}

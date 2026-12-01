package gnolang

// EnableLazyBlockNodes makes a stored package's block nodes rebuild on first
// lookup instead of at node start (PoC, off by default). Call on the root
// store before forking any transaction from it.
func (ds *defaultStore) EnableLazyBlockNodes() {
	if !ds.publishesDirectly() {
		panic("EnableLazyBlockNodes must be called on the root store")
	}
	ds.lazy = true
}

// lazyBuild rebuilds pkgPath's nodes into the caller's own node overlay; it
// reports whether a rebuild ran. Nodes reach the shared map only when the
// caller's transaction is written, so a query or a failed tx never shares
// them, and redeploys and rebuilds publish in block order.
func (ds *defaultStore) lazyBuild(pkgPath string) bool {
	if pkgPath == "" || ds.lazyBuilding[pkgPath] {
		return false
	}
	// The caller already has this package's node: it is (re)deploying it and
	// a missing node is a real miss, not an unbuilt package.
	if _, ok := ds.cacheNodes.Get(PackageNodeLocation(pkgPath)); ok {
		return false
	}
	// No gas, no allocator cap; the fork's state writes are dropped.
	fork := ds.BeginTransaction(ds.baseStore.CacheWrap(), ds.iavlStore.CacheWrap(), nil, nil).(transactionStore)
	fork.preprocessAlloc = nil
	mpkg := fork.getMemPackage(pkgPath, true)
	if mpkg == nil {
		return false
	}
	// Per build chain, to stop import cycles; never shared across goroutines.
	building := make(map[string]bool, len(ds.lazyBuilding)+1)
	for k := range ds.lazyBuilding {
		building[k] = true
	}
	building[pkgPath] = true
	fork.lazyBuilding = building

	m := NewMachineWithOptions(MachineOptions{Store: fork, BoundedPanicRender: true})
	defer m.Release()
	m.preprocessMemPackageNodes(mpkg)
	fork.Write() // nodes into ds.cacheNodes; types and objects die with fork
	return true
}

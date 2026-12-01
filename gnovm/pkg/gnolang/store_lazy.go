package gnolang

import "github.com/gnolang/gno/tm2/pkg/store"

// EnableLazyBlockNodes makes a stored package's block nodes rebuild on first
// lookup instead of at node start (PoC, off by default). source opens a
// read-only view of the last committed height. Call on the root store before
// forking any transaction from it.
func (ds *defaultStore) EnableLazyBlockNodes(source func() (base, iavl store.Store, release func())) {
	if !ds.publishesDirectly() {
		panic("EnableLazyBlockNodes must be called on the root store")
	}
	ds.lazy = source
}

// lazyBuild rebuilds pkgPath's nodes into the caller's overlay; only a
// delivered tx's commit shares them. Source comes from the last committed
// height: reading via the caller's cache would make its later reads free, and
// a package absent from the shared map is unchanged since boot.
func (ds *defaultStore) lazyBuild(loc Location) (BlockNode, bool) {
	pkgPath := loc.PkgPath
	if ds.lazy == nil || pkgPath == "" {
		return nil, false
	}
	// The caller already has this package's node: it is (re)deploying or
	// rebuilding it (this also stops cycles), so the miss is real.
	if _, ok := ds.cacheNodes.Get(PackageNodeLocation(pkgPath)); ok {
		return nil, false
	}
	// No gas and no allocator cap (the machine installs an uncapped one);
	// the fork's state writes are dropped.
	base, iavl, release := ds.lazy()
	defer release()
	fork := ds.BeginTransaction(base.CacheWrap(), iavl.CacheWrap(), nil, nil).(transactionStore)
	fork.SetAllocator(nil)
	fork.SetPreprocessAllocator(nil)
	mpkg := fork.getMemPackage(pkgPath, true)
	if mpkg == nil {
		return nil, false
	}
	m := NewMachineWithOptions(MachineOptions{Store: fork, BoundedPanicRender: true})
	defer m.Release()
	m.preprocessMemPackageNodes(mpkg)
	fork.Write() // nodes into ds.cacheNodes; types and objects die with fork
	return ds.cacheNodes.Get(loc)
}

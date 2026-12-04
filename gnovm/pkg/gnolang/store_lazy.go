package gnolang

import "github.com/gnolang/gno/tm2/pkg/store"

// EnableLazyBlockNodes makes a stored package's block nodes rebuild on first
// lookup instead of at node start (PoC, off by default). source opens a
// read-only view of the last committed height. maxPackages > 0 caps how many
// packages TrimBlockNodes keeps. Call on the root store before forking any
// transaction from it.
func (ds *defaultStore) EnableLazyBlockNodes(source func() (base, iavl store.Store, release func()), maxPackages int) {
	if !ds.publishesDirectly() {
		panic("EnableLazyBlockNodes must be called on the root store")
	}
	ds.lazy = source
	if maxPackages > 0 {
		l := newLRUNodes(maxPackages)
		for k, v := range ds.cacheNodes.Iterate() {
			l.Set(k, v)
		}
		ds.cacheNodes = l
	}
}

// TrimBlockNodes drops the coldest packages' nodes down to the budget and
// returns how many packages it dropped. Call only between blocks: mid-block,
// a package redeployed in this block would rebuild from its older source.
func (ds *defaultStore) TrimBlockNodes() int {
	l, ok := ds.cacheNodes.(*lruNodes)
	if !ok {
		return 0
	}
	var iavl store.Store
	var release func()
	defer func() {
		if release != nil {
			release()
		}
	}()
	return l.trim(func(pkgPath string) bool {
		if iavl == nil {
			_, iavl, release = ds.lazy()
		}
		return iavl.Has(nil, []byte(backendPackagePathKey(pkgPath)))
	})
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

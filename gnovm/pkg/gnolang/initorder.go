package gnolang

import (
	"container/heap"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// initNode is a declaration in the package initialization graph.
type initNode struct {
	index, low int  // Tarjan discovery order and lowest reachable index
	comp       int  // component id, set once the component is complete
	onPath     bool // on the walk's current path
	onSCCStack bool // walked, its component not yet complete
	edges      []Decl
}

// initializationOrder returns the indices of pending (the package's non-func
// declarations, in declaration order) in the order Go's spec initializes
// them: stepwise, each step taking the earliest declaration whose
// dependencies are all initialized.
//
// The dependency graph has a node per declaration reachable from pending and
// an edge per name in ATTR_DECL_DEPS. Functions are pass-through nodes: they
// have nothing to initialize, and are complete once everything they reach is.
// Variables already in fdeclared are complete and their edges are dropped.
//
// Phase 1 is Tarjan's strongly-connected-components walk, from pending in
// declaration order with each node's deps in sorted order, so cycle reports
// are deterministic. Mutually recursive functions form one component; a
// component that holds a variable and more than one node is a circular
// dependency, as is a variable met again on the walk's own path.
//
// Phase 2 is Kahn's algorithm over the components, with a min-heap on the
// declaration index so the earliest ready declaration runs first. A function
// component completes as soon as its count of unfinished deps reaches zero.
//
// Both phases are O(V + E + V log V); no node's transitive deps are
// materialized.
func initializationOrder(pending []Decl, pn *PackageNode, fdeclared map[Name]struct{}) []int {
	// inFDeclared reports whether all names declared by d are already in
	// fdeclared, meaning d has already been initialized.
	inFDeclared := func(d *ValueDecl) bool {
		if len(fdeclared) == 0 {
			return false
		}
		for _, n := range d.GetDeclNames() {
			if _, ok := fdeclared[n]; !ok {
				return false
			}
		}
		return true
	}

	// Phase 1: Tarjan.
	nodes := map[Decl]*initNode{}
	var sccStack []Decl
	var comps [][]Decl // in completion order: a component after all it reaches

	// path holds the dependency names from the current root, for cycle
	// messages; walk pushes and pops it, so it is never copied.
	var path []Name
	var walk func(d Decl) *initNode
	walk = func(d Decl) *initNode {
		nd := &initNode{index: len(nodes), onPath: true, onSCCStack: true}
		nd.low = nd.index
		nodes[d] = nd
		sccStack = append(sccStack, d)

		for _, name := range sortedDeclDeps(d) {
			dep := resolveDeclDep(name, pn)
			switch dep := dep.(type) {
			case *FuncDecl:
			case *ValueDecl:
				if dn := nodes[dep]; dn != nil && dn.onPath {
					panicCircularDep(pn, append(slices.Clone(path), name))
				}
				if inFDeclared(dep) {
					continue
				}
			default:
				panic(fmt.Sprintf("unexpected gnolang.Decl: %#v", dep))
			}
			nd.edges = append(nd.edges, dep)
			dn := nodes[dep]
			if dn == nil {
				path = append(path, name)
				dn = walk(dep)
				path = path[:len(path)-1]
			}
			if dn.onSCCStack {
				nd.low = min(nd.low, dn.low)
			}
		}
		nd.onPath = false

		if nd.low < nd.index {
			return nd // not the root of its component
		}
		i := len(sccStack) - 1
		for sccStack[i] != d {
			i--
		}
		members := slices.Clone(sccStack[i:])
		sccStack = sccStack[:i]
		for _, m := range members {
			mn := nodes[m]
			mn.onSCCStack = false
			mn.comp = len(comps)
		}
		if len(members) > 1 {
			for _, m := range members {
				if _, ok := m.(*ValueDecl); ok {
					// A variable reaches itself through a function
					// the walk had already entered.
					panicCircularDep(pn, sccCyclePath(m, members, pn))
				}
			}
		}
		comps = append(comps, members)
		return nd
	}

	for _, d := range pending {
		if nodes[d] != nil {
			continue
		}
		rootName := Name("_")
		if names := d.GetDeclNames(); len(names) > 0 {
			rootName = names[0]
		}
		path = append(path[:0], rootName)
		walk(d)
	}

	// Phase 2: Kahn over components. Edges inside a component (recursion)
	// are dropped; the others are counted once per edge on both sides.
	unsatisfied := make([]int, len(comps))
	dependents := make([][]int, len(comps))
	for c, members := range comps {
		for _, m := range members {
			for _, dep := range nodes[m].edges {
				if dc := nodes[dep].comp; dc != c {
					unsatisfied[c]++
					dependents[dc] = append(dependents[dc], c)
				}
			}
		}
	}
	pendingIdx := make(map[Decl]int, len(pending))
	for i, d := range pending {
		pendingIdx[d] = i
	}

	ready := &initHeap{}
	// Function components complete without running anything; they wait in
	// a work list rather than recursing, so long call chains stay iterative.
	var funcsDone []int
	enqueue := func(c int) {
		// A component that holds a pending decl is that one decl (a
		// variable in a larger component panicked above).
		if i, ok := pendingIdx[comps[c][0]]; ok {
			heap.Push(ready, i)
		} else if _, ok := comps[c][0].(*FuncDecl); ok {
			funcsDone = append(funcsDone, c)
		}
		// Otherwise a variable outside pending and fdeclared: it never
		// completes, and the check below reports its dependents.
	}
	complete := func(c int) {
		for _, dc := range dependents[c] {
			unsatisfied[dc]--
			if unsatisfied[dc] == 0 {
				enqueue(dc)
			}
		}
	}
	for c := range comps {
		if unsatisfied[c] == 0 {
			enqueue(c)
		}
	}

	order := make([]int, 0, len(pending))
	for {
		for len(funcsDone) > 0 {
			c := funcsDone[len(funcsDone)-1]
			funcsDone = funcsDone[:len(funcsDone)-1]
			complete(c)
		}
		if ready.Len() == 0 {
			break
		}
		i := heap.Pop(ready).(int)
		order = append(order, i)
		complete(nodes[pending[i]].comp)
	}

	// Sanity check: every pending decl must be ordered. If one is not, a
	// cycle went undetected or a dependency can never complete.
	if len(order) < len(pending) {
		for _, d := range pending {
			if c := nodes[d].comp; unsatisfied[c] > 0 {
				panic(fmt.Sprintf(
					"incomplete initialization: %v still has %d unsatisfied deps",
					d.GetDeclNames(), unsatisfied[c],
				))
			}
		}
	}
	return order
}

// initHeap is a min-heap of pending-declaration indices, used by initializationOrder
// to always pick the earliest-in-declaration-order ready entry.
type initHeap []int

func (h initHeap) Len() int           { return len(h) }
func (h initHeap) Less(i, j int) bool { return h[i] < h[j] }
func (h initHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *initHeap) Push(x any)        { *h = append(*h, x.(int)) }

func (h *initHeap) Pop() any {
	old := *h
	n := len(old)
	x := old[n-1]
	*h = old[:n-1]
	return x
}

// sortedDeclDeps returns d's ATTR_DECL_DEPS names in sorted order, for a
// deterministic walk.
func sortedDeclDeps(d Decl) []Name {
	m, _ := d.GetAttribute(ATTR_DECL_DEPS).(map[Name]struct{})
	return slices.Sorted(maps.Keys(m))
}

// sccCyclePath returns a cycle from the variable vd back to itself through
// members of its strongly connected component, following dependency names in
// sorted order so the reported chain is deterministic.
func sccCyclePath(vd Decl, members []Decl, pn *PackageNode) []Name {
	inSCC := map[Decl]bool{}
	for _, m := range members {
		inSCC[m] = true
	}
	visited := map[Decl]bool{}
	var path []Name
	var find func(d Decl) bool
	find = func(d Decl) bool {
		visited[d] = true
		for _, name := range sortedDeclDeps(d) {
			dep := resolveDeclDep(name, pn)
			if !inSCC[dep] {
				continue
			}
			path = append(path, name)
			if dep == vd || (!visited[dep] && find(dep)) {
				return true
			}
			path = path[:len(path)-1]
		}
		return false
	}
	find(vd)
	// The closing edge names vd the way the cycle refers to it; start there.
	return append([]Name{path[len(path)-1]}, path...)
}

// panicCircularDep panics with the dependency chain path, positioned at the
// declaration of its first name.
func panicCircularDep(pn *PackageNode, path []Name) {
	bld := strings.Builder{}
	if fn, sourceDecl, ok := pn.FileSet.GetDeclForSafe(path[0]); ok {
		fmt.Fprintf(&bld, "%s/%s:%s: ", pn.PkgPath, fn.FileName, (*sourceDecl).GetSpan().Pos.String())
	}
	bld.WriteString("circular dependency: ")
	bld.WriteString(Names(path).Join(" -> "))
	panic(bld.String())
}

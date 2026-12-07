package gnolang

import (
	"slices"
	"testing"
)

func keepNode(_ []Node, _ TransField, _ int, n Node, _ TransStage) (Node, TransCtrl) {
	return n, TRANS_CONTINUE
}

// selectorChain returns f(a, a, ...).x.x...x: a call with width arguments,
// wrapped in depth selectors.
func selectorChain(depth, width int) Expr {
	args := make([]any, width)
	for i := range args {
		args[i] = Nx("a")
	}
	var x Expr = Call(Nx("f"), args...)
	for range depth {
		x = Sel(x, "x")
	}
	return x
}

// The node stack grows with the depth of the tree, never once per child, so
// Transcribe allocates the same for 1000 arguments as for 100, at every depth.
func TestTranscribeAllocsIndependentOfWidth(t *testing.T) {
	allocs := func(depth, width int) float64 {
		x := selectorChain(depth, width)
		return testing.AllocsPerRun(5, func() { Transcribe(x, keepNode) })
	}
	for depth := 0; depth <= 600; depth++ {
		narrow, wide := allocs(depth, 100), allocs(depth, 1000)
		if wide != narrow {
			t.Fatalf("depth %d: %v allocations with 1000 arguments, %v with 100", depth, wide, narrow)
		}
	}
}

// Each callback receives the nodes above the one it is called for, root first,
// including after a sibling's subtree stopped early on TRANS_SKIP.
func TestTranscribeAncestors(t *testing.T) {
	for depth := range 150 {
		// f(g(b), a, a).x.x...x, where leaving b skips the rest of g.
		call := Call(Nx("f"), Call(Nx("g"), Nx("b")), Nx("a"), Nx("a"))
		want := []Node{call}
		var x Expr = call
		for range depth {
			x = Sel(x, "x")
			want = append(want, x)
		}
		ret := Return(x)
		root := Fn(nil, nil, Ss(ret))
		want = append(want, ret, root)
		slices.Reverse(want)

		seen := 0
		Transcribe(root, func(ns []Node, _ TransField, _ int, n Node, stage TransStage) (Node, TransCtrl) {
			nx, ok := n.(*NameExpr)
			switch {
			case !ok:
			case nx.Name == "b" && stage == TRANS_LEAVE:
				return n, TRANS_SKIP
			case nx.Name == "a":
				seen++
				if !slices.Equal(ns, want) {
					t.Fatalf("depth %d, stage %d: %d ancestors, want %d", depth, stage, len(ns), len(want))
				}
			}
			return n, TRANS_CONTINUE
		})
		if seen != 4 {
			t.Fatalf("depth %d: a visited %d times, want 4", depth, seen)
		}
	}
}

// A node a callback replaces on the way in is the one its children see above
// them, not the node it replaced.
func TestTranscribeAncestorsSeeReplacement(t *testing.T) {
	orig, repl := Call(Nx("f"), Nx("a")), Call(Nx("f"), Nx("a"))
	var parent Node
	Transcribe(orig, func(ns []Node, _ TransField, _ int, n Node, stage TransStage) (Node, TransCtrl) {
		if n == orig && stage == TRANS_ENTER {
			return repl, TRANS_CONTINUE
		}
		if nx, ok := n.(*NameExpr); ok && nx.Name == "a" {
			parent = ns[len(ns)-1]
		}
		return n, TRANS_CONTINUE
	})
	if parent != repl {
		t.Fatalf("a's parent is %p, want the replacement %p", parent, repl)
	}
}

// A node a callback replaces at TRANS_BLOCK is not pushed: its children still
// see the node TRANS_ENTER returned above them.
func TestTranscribeAncestorsSkipBlockReplacement(t *testing.T) {
	orig := &BlockStmt{Body: []Stmt{&ExprStmt{X: Nx("a")}}}
	repl := &BlockStmt{Body: []Stmt{&ExprStmt{X: Nx("a")}}}
	var parent Node
	Transcribe(orig, func(ns []Node, _ TransField, _ int, n Node, stage TransStage) (Node, TransCtrl) {
		if n == orig && stage == TRANS_BLOCK {
			return repl, TRANS_CONTINUE
		}
		if _, ok := n.(*ExprStmt); ok && stage == TRANS_ENTER {
			parent = ns[len(ns)-1]
		}
		return n, TRANS_CONTINUE
	})
	if parent != orig {
		t.Fatalf("the statement's parent is %p, want the node entered %p, not the TRANS_BLOCK replacement %p", parent, orig, repl)
	}
}

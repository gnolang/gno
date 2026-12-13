package main

// Tests that init-order analysis through interface dispatch is not performed.
// A = Getter(T{}).GetB() converts T{} to the Getter interface before calling
// GetB; at that point the static receiver type is *InterfaceType, not
// *DeclaredType, so the dependency on T.GetB (and transitively on B) cannot
// be inferred. A is therefore treated as having no deps and is initialized
// before B, so A = B (zero) = 0.
//
// Note: go/types orders A before B too, but a gc binary prints 42: gc
// emits a variable with a constant or literal initializer (B = 42) as static
// data, set before any initializer runs, in every build mode. That is code generation,
// not dependency analysis; the Go spec's stepwise order gives A = 0, which is
// what Gno does. See gnovm/adr/prxxxx_init_order_interface_calls.md.

type Getter interface {
	GetB() int
}

type T struct{}

func (T) GetB() int { return B }

var (
	A = Getter(T{}).GetB()
	B = 42
)

func main() { println(A) }

// Output:
// 0

package v3stdgw

// A standard library keeps its own state after init, as math/rand's globalRand.
type Rand struct{ n int }

func (r mut *Rand) Next() int { r.n++; return r.n }

var (
	global  = &Rand{}
	counter int
	hist    = []int{}
)

func Next() int { return global.Next() }

func Bump() int {
	counter++
	hist = append(hist, counter)
	return counter
}

func Seed(n int) { global = &Rand{n: n} }

func Hist() []int { return hist }

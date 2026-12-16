package gnolang

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// A realm's read-only stretch spans its re-entries through other code: a
// callback the realm passed down still writes the temporaries it made.
func TestR3_6495_NestedStretchCallback(t *testing.T) {
	e := newR2Env(t)
	e.deploy("gno.land/p/r3n/tab", "tab", `
type Table struct{ Rows []int }
func (t *Table) Append(x int) { t.Rows = append(t.Rows, x) }
`)
	e.deploy("gno.land/p/r3n/inner", "inner", `
func Walk(xs []int, cb func(int) bool) {
	for _, x := range xs {
		if cb(x) {
			return
		}
	}
}
`)
	e.deploy("gno.land/p/r3n/impl", "impl", `
import "gno.land/p/r3n/inner"
type L struct{ xs []int }
func New() *L { return &L{xs: []int{1, 2, 3}} }
func (l *L) Each(fn func(int) bool) { inner.Walk(l.xs, func(x int) bool { return fn(x) }) }
`)
	e.deploy("gno.land/p/r3n/api", "api", `
import "gno.land/p/r3n/impl"
type Lister interface{ Each(fn func(int) bool) }
func New() Lister { return impl.New() }
`)
	e.deploy("gno.land/r/r3n/helper", "helper", `
func Each(n int, f func(int)) { for i := 0; i < n; i++ { f(i) } }
func Apply(xs []int, f func([]int)) { f(xs) }
`)
	e.deploy("gno.land/r/r3n/app", "app", `
import (
	"gno.land/p/r3n/api"
	"gno.land/p/r3n/tab"
	"gno.land/r/r3n/helper"
)
type Acc struct{ N []int }
var l = api.New()
func Render() int {
	t := &tab.Table{}
	l.Each(func(x int) bool { t.Append(x); return false })
	return len(t.Rows)
}
func CollectPtr() int { a := &Acc{}; helper.Each(3, func(i int) { a.N = append(a.N, i) }); return len(a.N) }
func Fill() int { xs := make([]int, 3); helper.Apply(xs, func(s []int) { s[0] = 7 }); return xs[0] }
`)
	for fn, want := range map[string]int64{"Render": 3, "CollectPtr": 3, "Fill": 7} {
		p := e.drive([]string{"gno.land/r/r3n/app"},
			"if app."+fn+"() != "+strconv.FormatInt(want, 10)+" { panic(\"bad\") }")
		require.Nil(t, p, fn)
	}
}

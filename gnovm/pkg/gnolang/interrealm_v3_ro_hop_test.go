package gnolang

import (
	"testing"

	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/store/dbadapter"
	storetypes "github.com/gnolang/gno/tm2/pkg/store/types"
)

// Another realm's code entered without crossing runs under the same rules
// whether the caller is a 0.10 read-only body, a 0.10 writable body or 0.9.
func TestV3ReadOnlyBodyEntersOtherRealm(t *testing.T) {
	pkgs := []icbPkg{
		{"gno.land/r/demo/hop9", "0.9", `
func Poke(p *int) { *p = 9 }
`},
		{"gno.land/r/demo/hop10", "0.10", `
import "gno.land/r/demo/hop9"
type T struct{ F int }
func view() int { s := &T{F: 1}; hop9.Poke(&s.F); return s.F }
func ViewPoke(cur realm) int { return view() }
func WritePoke(cur realm) int { s := &T{F: 1}; hop9.Poke(&s.F); return s.F }
`},
		{"gno.land/r/demo/hopold", "0.9", `
import "gno.land/r/demo/hop9"
type T struct{ F int }
func view() int { s := &T{F: 1}; hop9.Poke(&s.F); return s.F }
func ViewPoke(cur realm) int { return view() }
`},
	}
	db := dbadapter.StoreConstructor(memdb.NewMemDB(), storetypes.StoreOptions{})
	st := NewStore(nil, db, db)
	for _, p := range pkgs {
		if e := cwDeploy(st, p); e != "" {
			t.Fatalf("deploy %s: %s", p.path, firstLine(e))
		}
	}
	const refused = "PANIC: gno.land/r/demo/hop9's code was entered without crossing and is read-only (call its crossing function): *(p<VPBlock(1,0)>)"
	cases := []struct{ path, fn, want string }{
		{"gno.land/r/demo/hopold", "ViewPoke", refused},
		{"gno.land/r/demo/hop10", "WritePoke", refused},
		{"gno.land/r/demo/hop10", "ViewPoke", refused},
	}
	for _, c := range cases {
		if got := cwCall(st, c.path, c.fn); got != c.want {
			t.Errorf("%s.%s = %q, want %q", c.path, c.fn, got, c.want)
		}
	}
}

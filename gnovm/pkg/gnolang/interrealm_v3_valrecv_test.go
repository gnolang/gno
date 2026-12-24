package gnolang

import (
	"strings"
	"testing"
)

// A value receiver whose struct holds a mut field carries write access, so
// its method runs like one with a mut receiver: writable when its own realm
// calls it, read-only when another realm reaches it.
func TestInterrealmV3ValueRecvMutField(t *testing.T) {
	const (
		rP = "gno.land/r/demo/vrm"
		eP = "gno.land/r/demo/vre"
	)
	own := func(body string) icbPkg {
		return icbPkg{rP, "0.10", `type T struct{ F int }
type Box struct{ P mut *T }
type PBox struct{ P mut *T }
type W interface{ mut Bump() }
var g = &T{}
func (b Box) Bump() { b.P.F++ }
func (b mut *PBox) bump() { b.P.F++ }
func Get(cur realm) W { return Box{P: g} }
func F() int { return g.F }
` + body}
	}
	cases := []struct {
		name string
		pkgs []icbPkg
		want string
	}{
		{"value receiver, own call", []icbPkg{own("func Do(cur realm) int { b := Box{P: g}; b.Bump(); return g.F }\n")}, "ok: (1 int)"},
		{"mut pointer receiver, own call", []icbPkg{own("func Do(cur realm) int { b := &PBox{P: g}; b.bump(); return g.F }\n")}, "ok: (1 int)"},
		{"exported value receiver with mut field deploys", []icbPkg{{rP, "0.10", "type T struct{ F int }\ntype Box struct{ P mut *T }\nfunc (b Box) Write(v int) { b.P.F = v }\n"}}, "ok: deployed"},
		{"crossing value receiver with mut field stays refused", []icbPkg{{rP, "0.10", "type T struct{ F int }\ntype Box struct{ P mut *T }\nfunc (b Box) Write(cur realm, v int) { b.P.F = v }\n"}}, "can have a mut receiver only when"},
		{"value receiver, other 0.10 realm refused at deploy", []icbPkg{own(""), {eP, "0.10", "import \"" + rP + "\"\nfunc Do(cur realm) int { vrm.Get(cross(cur)).Bump(); return vrm.F() }\n"}}, "cannot call mut method Bump on read-only"},
		{"value receiver, other 0.9 realm runs read-only", []icbPkg{own(""), {eP, "0.9", "import \"" + rP + "\"\nfunc Do(cur realm) int { vrm.Get(cross(cur)).Bump(); return vrm.F() }\n"}}, "was entered without crossing and is read-only"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := icbRun(tc.pkgs...); !strings.Contains(got, tc.want) {
				t.Errorf("got %q, want it to contain %q", got, tc.want)
			}
		})
	}
}

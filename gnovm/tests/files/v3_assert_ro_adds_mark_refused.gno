// PKGPATH: gno.land/p/demo/v3arm
// GNO: 0.10
package v3arm

type Box struct{ X int }

// A plain assertion may drop a mut mark (a read-only view) but never add
// one the value's type does not carry (D4).
func main() {
	var gSliceRO any = []*Box{&Box{X: 7}}
	_, ok1 := gSliceRO.([]mut *Box)
	_, ok2 := gSliceRO.([]*Box)
	var l any = []*Box{&Box{X: 7}}
	_, ok3 := l.([]mut *Box)
	var m mut any = []*Box{&Box{X: 7}}
	_, ok4 := m.([]mut *Box)
	_, ok5 := m.(mut []mut *Box)
	var n mut any = []mut *Box{&Box{X: 7}}
	_, ok6 := n.([]mut *Box)
	_, ok7 := n.(mut []mut *Box)
	_, ok8 := n.([]*Box)
	println(ok1, ok2, ok3, ok4, ok5, ok6, ok7, ok8)
}

// Output:
// false true false false false true true true

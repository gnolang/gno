// PKGPATH: gno.land/p/demo/v3mm
// GNO: 0.10
package v3mm

type MySlice []int

// mut MySlice is taken before the methods are declared; s.M10 must still
// resolve against the full method table.
func U(s mut MySlice) int { return s.M10() }

func (s MySlice) M1() int  { return 1 }
func (s MySlice) M2() int  { return 2 }
func (s MySlice) M3() int  { return 3 }
func (s MySlice) M4() int  { return 4 }
func (s MySlice) M5() int  { return 5 }
func (s MySlice) M6() int  { return 6 }
func (s MySlice) M7() int  { return 7 }
func (s MySlice) M8() int  { return 8 }
func (s MySlice) M9() int  { return 9 }
func (s MySlice) M10() int { return 10 }

func main() { println(U(MySlice{1})) }

// Output:
// 10

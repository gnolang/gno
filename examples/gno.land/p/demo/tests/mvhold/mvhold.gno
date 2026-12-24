// Package mvhold keeps method values and a function literal in package
// variables; a realm calls them by name without importing mvlib.
package mvhold

import "gno.land/p/demo/tests/mvlib"

var NilRecv = ((*mvlib.Ptr)(nil)).Set

var ValueRecv = mvlib.Val(0).Set

var ObjRecv = (&mvlib.Ptr{}).Set

var Lit = func(p *int) { *p = 888 }

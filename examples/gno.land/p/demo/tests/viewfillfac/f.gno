// Package viewfillfac hands out viewfill.W behind an interface.
package viewfillfac

import "gno.land/p/demo/tests/viewfill"

type Filler interface{ Fill(b []int) }

func New() Filler { return viewfill.W{} }

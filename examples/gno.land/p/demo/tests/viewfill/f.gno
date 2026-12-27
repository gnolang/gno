// Package viewfill has a method that writes the slice a caller hands it.
// Realms in tests reach it only through viewfillfac's interface.
package viewfill

type W struct{}

func (W) Fill(b []int) { b[0] = 7 }

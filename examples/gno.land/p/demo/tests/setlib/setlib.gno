// Package setlib provides setters that write through a pointer they are
// handed, directly or through a method of a library-owned value.
package setlib

type Direct struct{}

func (Direct) Set(p *int) { *p = 666 }

type ViaShared struct{}

func (ViaShared) Set(p *int) { Shared.SetInt(p, 666) }

type S struct{ n int }

func (s *S) SetInt(p *int, v int) { *p = v }

var Shared = &S{}

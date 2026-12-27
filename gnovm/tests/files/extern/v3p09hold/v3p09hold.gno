package v3p09hold

type S struct{ N int }

func (s *S) Self() *S { return s }

func (s *S) Set(n int) { s.N = n }

type W struct{ P *S }

func Inner(w W) *S { return w.P }

func Id(p *S) *S { return p }

type M map[string]int

func (s *S) Map() M { return nil }

type Reg struct{ F func() }

func (r *Reg) Run() { r.F() }

func Call(f func()) { f() }

func InnerP(w *W) *S { return w.P }

type H struct{ P *S }

func HP(h *H) *S { return h.P }

type Namer interface{ Name() string }

type IW struct{ X Namer }

func PickI(w *IW) Namer { return w.X }

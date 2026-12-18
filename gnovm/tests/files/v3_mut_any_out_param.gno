// PKGPATH: gno.land/p/demo/mao1
// GNO: 0.10
package mao1

type T struct{ f int }
type B struct{ v any }

func (b mut *B) Launder(x any) mut any { return x }
func leak(t *T)                        { b := &B{}; b.Launder(t).(mut *T).f = 9 }
func main()                            { t := &T{f: 1}; leak(t); println(t.f) }

// Error:
// gno.land/p/demo/mao1/v3_mut_any_out_param.gno:8:42-50: interrealm v3: cannot pass or assign read-only value of type interface {} where interface {} (mut) is required

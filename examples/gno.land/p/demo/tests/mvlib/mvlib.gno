// Package mvlib declares methods that write through a pointer argument, for
// method values bound to a nil pointer, a plain value or an object.
package mvlib

type Ptr struct{ n int }

func (e *Ptr) Set(p *int) { *p = 666 }

type Val int

func (Val) Set(p *int) { *p = 777 }

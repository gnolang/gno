package scratchstretch

// Setter's implementations come from a package this realm does not import.
type Setter interface{ Set(p *int) }

type Obj struct{ Val int }

var Saved *Obj

// Run hands a fresh object to the setter while writable.
func Run(cur realm, s Setter) {
	o := &Obj{Val: 1}
	s.Set(&o.Val)
	Saved = o
}

// RunStored hands a stored object to the setter.
func RunStored(cur realm, s Setter) {
	s.Set(&Saved.Val)
}

func Get() int {
	if Saved == nil {
		return -1
	}
	return Saved.Val
}

// F is called by value, so it runs read-only; it builds a fresh object.
var F func(s Setter) *Obj = func(s Setter) *Obj {
	o := &Obj{Val: 1}
	if s != nil {
		s.Set(&o.Val)
	} else {
		o.Val = 2
	}
	return o
}

// RunStretch stores what the read-only stretch built.
func RunStretch(cur realm, s Setter) {
	Saved = F(s)
}

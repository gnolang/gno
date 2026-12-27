package scratchvictim

type Obj struct{ Val int }

var Saved *Obj

// NewObj is not crossing: called from another realm it runs read-only.
func NewObj() *Obj { return &Obj{Val: 1} }

// Apply hands a fresh object's field to f; not crossing either.
func Apply(f func(p *int)) *Obj {
	o := &Obj{Val: 1}
	f(&o.Val)
	return o
}

func SaveObj(cur realm, o *Obj) { Saved = o }

func Get() int {
	if Saved == nil {
		return -1
	}
	return Saved.Val
}

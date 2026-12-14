package scratchvictim

type Obj struct{ Val int }

var Saved *Obj

// NewObj is not crossing: called from another realm it runs read-only.
func NewObj() *Obj { return &Obj{Val: 1} }

func SaveObj(cur realm, o *Obj) { Saved = o }

func Get() int {
	if Saved == nil {
		return -1
	}
	return Saved.Val
}

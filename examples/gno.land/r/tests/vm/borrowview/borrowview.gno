package borrowview

// Setter's implementations come from a package this realm does not import.
type Setter interface{ Set(p *int) }

var SavedIntPtr *int

// RunIface stores a heap item an untrusted setter was handed.
func RunIface(cur realm, s Setter) {
	x := 1
	p := &x
	s.Set(p)
	SavedIntPtr = p
}

func Get() int {
	if SavedIntPtr == nil {
		return -1
	}
	return *SavedIntPtr
}

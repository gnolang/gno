// PKGPATH: gno.land/p/demo/v3icb1
// GNO: 0.10
package v3icb1

type Tree interface {
	Each(cb scoped func(k string, v any) bool)
}

type list struct{ ks []string }

func (l *list) Each(cb scoped func(k string, v any) bool) {
	for i, k := range l.ks {
		if cb(k, i) {
			return
		}
	}
}

type Pager struct{ T Tree }

// Keys reads through a plain interface and collects into a local.
func (p *Pager) Keys() []string {
	var out []string
	p.T.Each(func(k string, v any) bool {
		out = append(out, k)
		return false
	})
	return out
}

func main() {
	p := &Pager{T: &list{ks: []string{"a", "b"}}}
	println(len(p.Keys()))
}

// Output:
// 2

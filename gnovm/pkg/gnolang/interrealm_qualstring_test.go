package gnolang

import "testing"

// A pooled writer used by qualTypeString must not print qualifiers afterwards.
func TestQualTypeStringDoesNotLeak(t *testing.T) {
	pt := &PointerType{Elt: IntType, isMut: true}
	if got := qualTypeString(pt); got != "mut *int" {
		t.Fatalf("qualTypeString = %q", got)
	}
	for i := 0; i < 8; i++ {
		if got := pt.String(); got != "*int" {
			t.Fatalf("String after qualTypeString = %q", got)
		}
	}
}

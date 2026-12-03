package rv1

import "testing"

func TestPositiveDirectAndImmediateLiteralWrite(cur realm, t *testing.T) {
	box.V = 1
	func() { Reset() }()
	if V() != 42 {
		t.Fatalf("expected V() == 42 after immediate literal Reset, got %d", V())
	}
	func(v int) { Peek().Set(v) }(5)
	if V() != 5 {
		t.Fatalf("expected V() == 5 after immediate literal Set, got %d", V())
	}
}

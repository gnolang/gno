package rvb2

import "testing"

func TestOwnCrossingGetMutWrites(cur realm, t *testing.T) {
	box.V = 1
	UpdateOwn(cross(cur), 999)
	if V() != 999 {
		t.Fatalf("expected own crossing GetMut write to set V=999, got %d", V())
	}
	UpdateOwn(cross(cur), 1)
}

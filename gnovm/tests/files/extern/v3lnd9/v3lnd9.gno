// Package v3lnd9 is gno 0.9 code, which the 0.10 checker does not read:
// it can hand any reference to SetMut, so only the run-time guard is left.
package v3lnd9

import "gno.land/p/nt/avl/v0"

func Put(t *avl.Tree, k string, v any) { t.SetMut(k, v) }

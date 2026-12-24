// PKGPATH: gno.land/r/demo/v3icb3
// GNO: 0.10
package v3icb3

// A realm value is a ticket, not a callback: it still needs a mut interface.
type Teller interface{ Send(n int, rlm realm) }

func Pay(cur realm, t Teller) { t.Send(1, cur) }

func main(cur realm) {}

// Error:
// gno.land/r/demo/v3icb3/v3_iface_cb_realm_param_refused.gno:8:1-49: gno 0.10: read-only interface method Send cannot take parameter rlm of type realm (mark the method mut, or use a mut interface)

// PKGPATH: gno.land/r/zzc/keepcurany
// GNO: 0.10
package keepcurany

var stash any

func main(cur realm) {
	stash = cur
}

// Error:
// gno.land/r/zzc/keepcurany/v3_keep_cur_any_refused.gno:8:2-7: interrealm v3 (R2/R4): scoped value of type .uverse.realm cannot escape its lexical call frame (assignment to heap, global, or outer variable)

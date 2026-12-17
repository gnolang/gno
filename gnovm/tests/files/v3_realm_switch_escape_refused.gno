// PKGPATH: gno.land/r/demo/v3rse
// GNO: 0.10
package v3rse

type I interface{ PkgPath() string }

func Do(cur realm) any {
	switch v := cur.(type) {
	case any:
		return v
	}
	return nil
}

func Do2(cur realm) I {
	switch v := cur.(type) {
	case I:
		return v
	}
	return nil
}

func main() {}

// Error:
// gno.land/r/demo/v3rse/v3_realm_switch_escape_refused.gno:9:7-10: interrealm v3 (R2/R4): scoped value of type .uverse.realm cannot escape its lexical call frame (type assertion to interface {})

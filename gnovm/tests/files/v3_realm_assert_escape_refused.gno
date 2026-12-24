// PKGPATH: gno.land/r/demo/v3rae
// GNO: 0.10
package v3rae

func Do(cur realm) any { return cur.(any) }

func main() {}

// Error:
// gno.land/r/demo/v3rae/v3_realm_assert_escape_refused.gno:5:33-42: gno 0.10: scoped value of type realm cannot escape its lexical call frame (type assertion to any)

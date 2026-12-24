// PKGPATH: gno.land/r/zrealm_s3u_rv3_2
// R2a-save rv3: the realm's own stored writer (R2a) writes a fresh entry; a copy of it by value is refused too
package zrealm_s3u_rv3_2

type Entry struct{ Owner string }

var W = func(e *Entry) { e.Owner = "stamped" }

var entries []Entry

func main(cur realm) {
	e := &Entry{Owner: "victim"}
	W(e)
	entries = append(entries, *e)
	println("owner:", entries[0].Owner)
}

// Error:
// gno.land/r/zrealm_s3u_rv3_2: an object written by read-only code would be stored (do the write in a crossing function of gno.land/r/zrealm_s3u_rv3_2, called with cross)

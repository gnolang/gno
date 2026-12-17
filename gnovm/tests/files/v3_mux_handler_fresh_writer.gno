// PKGPATH: gno.land/r/demo/v3muxfresh
// GNO: 0.10
package v3muxfresh

import "gno.land/p/nt/mux/v0"

type App struct{ prefix string }

func (a *App) item(res *mux.ResponseWriter, req *mux.Request) {
	res.Write(a.prefix + ":" + req.GetVar("id"))
}

func plain(res *mux.ResponseWriter, req *mux.Request) {
	res.Write("plain:" + req.GetVar("id"))
}

var (
	gApp    = &App{prefix: "item"}
	gRouter = mux.NewRouter()
)

func init() {
	gRouter.HandleFunc("item/{id}", gApp.item)
	gRouter.HandleFunc("plain/{id}", plain)
	gRouter.HandleErrFunc("lit/{id}", func(res *mux.ResponseWriter, req *mux.Request) error {
		res.Write("lit:" + req.GetVar("id"))
		return nil
	})
}

// A 0.9 library calls the realm's handlers by value; each writes the
// ResponseWriter the library made during this call, as in a 0.9 realm.
func main(cur realm) {
	println(gRouter.Render("item/42"))
	println(gRouter.Render("plain/7"))
	println(gRouter.Render("lit/9"))
}

// Output:
// item:42
// plain:7
// lit:9

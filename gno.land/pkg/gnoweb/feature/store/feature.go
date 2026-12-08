// Package store renders Explore, the app store realm (gno.land/adr/adr-004-gnoweb-store.md).
//
// The store is a realm like any other: gnoweb shows it at its own path, with
// its breadcrumb, tabs and omnibar. This package only replaces the markdown
// of its Content tab with a richer view built from the realm's typed reads,
// read with vm/qeval_json. Every field is untrusted; what a listing may show
// is decided here, from the operator's trust list, and so are the words and
// the floors of each shelf. With an indexer it also shows what is used. It
// never writes to the chain and keeps no state beyond a short-lived response
// cache.
package store

import (
	"context"
	"html/template"
	"log/slog"
)

// ClientAdapter is the subset of gnoweb.ClientAdapter the store consumes,
// declared locally because gnoweb imports this package.
type ClientAdapter interface {
	EvalJSON(ctx context.Context, pkgPath, expr string) ([]byte, error)
}

// Deps is a struct of interfaces so each field is independently mockable.
type Deps struct {
	Client ClientAdapter

	// RealmPath is the registry realm as a gnoweb path ("/r/gnoland/store/v0").
	RealmPath string

	// Domain prefixes on-chain package paths ("gno.land").
	Domain string

	// ChainID and Remote are the chain and node the store's snippets sign
	// for and broadcast to, as on the Actions page.
	ChainID string
	Remote  string

	// IPFSGateway is the origin of the IPFS path gateway that serves owner
	// images ("https://ipfs-gateway.example"), also in gnoweb's CSP img-src. Empty
	// shows the generated visuals only.
	IPFSGateway string

	// Trusted reports whether a package path, without domain and "/r/" or
	// "/p/" ("gnoland/blog"), is under the operator's trusted list. It is
	// the same predicate that drives the community-realm notice.
	Trusted func(pkg string) bool

	// Denied reports whether a package path or a namespace, in the same
	// form, is one the operator keeps out of Explore. Optional.
	Denied func(pkg string) bool

	// Usage returns the distinct callers of each realm over the last week,
	// by full package path ("gno.land/r/acme/swap"), as an indexer counted
	// them, or nil when it has nothing to say yet. It must not wait: Explore
	// asks on every page it draws. Nil without an indexer: Explore then
	// shows the chain's own signals only. The figures are off-chain data:
	// Explore shows them, says where they come from, and decides no tier
	// from them.
	Usage func(ctx context.Context) map[string]int

	Logger *slog.Logger
}

// Handler renders the store realm's views.
type Handler struct {
	deps      Deps
	cache     responses
	templates *template.Template
}

// New validates required deps and returns a Handler.
// Panics on a missing dependency; Logger falls back to slog.Default().
func New(deps Deps) *Handler {
	switch {
	case deps.Client == nil:
		panic("store.New: Client is required")
	case deps.Trusted == nil:
		panic("store.New: Trusted is required")
	case deps.RealmPath == "" || deps.Domain == "":
		panic("store.New: RealmPath and Domain are required")
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	return &Handler{deps: deps, cache: newResponses(deps.Logger), templates: newTemplates(deps)}
}

// RealmPath is the path the store owns; gnoweb links to it from the header.
func (h *Handler) RealmPath() string { return h.deps.RealmPath }

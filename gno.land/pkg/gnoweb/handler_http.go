package gnoweb

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"html/template"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gnolang/gno/gno.land/pkg/gnoweb/components"
	"github.com/gnolang/gno/gno.land/pkg/gnoweb/feature/chainmap"
	"github.com/gnolang/gno/gno.land/pkg/gnoweb/feature/omnisearch"
	"github.com/gnolang/gno/gno.land/pkg/gnoweb/feature/playground"
	"github.com/gnolang/gno/gno.land/pkg/gnoweb/feature/run"
	"github.com/gnolang/gno/gno.land/pkg/gnoweb/feature/state"
	"github.com/gnolang/gno/gno.land/pkg/gnoweb/feature/store"
	"github.com/gnolang/gno/gno.land/pkg/gnoweb/weburl"
	"github.com/gnolang/gno/gno.land/pkg/sdk/vm"
	"github.com/gnolang/gno/gnovm/pkg/doc"
	gno "github.com/gnolang/gno/gnovm/pkg/gnolang"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/std"
	"golang.org/x/sync/errgroup"
)

const ReadmeFileName = "README.md"

// defaultRequestTimeout bounds every GET when no explicit Timeout is
// configured, so r.Context() always carries a deadline (the page path
// can fan out to many RPC calls — an unbounded request is an unbounded-work vector).
const defaultRequestTimeout = 30 * time.Second

// maxUserLookupTimeout caps the r/sys/users lookup behind every /u/ page. The
// lookup runs before the listing and the home realm, on the same deadline, so
// a slow registry or a busy RPC pool left unbounded would spend all of it and
// fail the page. The budget covers the wait for an RPC slot as well.
const maxUserLookupTimeout = 2 * time.Second

// maxListedPaths caps a directory listing, which the list and the map both
// draw. qpaths has no cursor, so past it a listing can only say it stopped.
const maxListedPaths = 1_000

// StaticMetadata holds static configuration for a web handler.
type StaticMetadata struct {
	Domain            string
	CanonicalOrigin   string
	AssetsPath        string
	ChromaPath        string
	RemoteHelp        string
	ChainId           string
	Analytics         bool
	AnalyticsHostname string
	AssetsVersion     string
	Banner            components.BannerData
	RealmNotice       components.RealmNotice
}

// RedirectAnalytics builds the AnalyticsData for a redirect view. The redirect
// view is rendered outside IndexLayout, so the analytics fields must be
// populated explicitly rather than derived from HeadData.
func (s StaticMetadata) RedirectAnalytics() components.AnalyticsData {
	return components.AnalyticsData{
		Enabled:       s.Analytics,
		PageType:      "redirect",
		ChainId:       s.ChainId,
		AssetsPath:    s.AssetsPath,
		AssetsVersion: s.AssetsVersion,
		Hostname:      s.AnalyticsHostname,
		// Path is left empty: redirect targets are server-controlled constants,
		// and the client path-overwriter falls back to SA's default path for an
		// empty data-sa-path.
	}
}

type AliasKind int

const (
	GnowebPath AliasKind = iota
	StaticMarkdown
)

type AliasTarget struct {
	Value string
	Kind  AliasKind
	// Title and Description come from a static page's front matter, and are
	// empty for every other alias.
	Title       string
	Description string
}

// HTTPHandlerConfig configures an HTTPHandler.
type HTTPHandlerConfig struct {
	Meta          StaticMetadata
	ClientAdapter ClientAdapter
	Renderer      Renderer
	Aliases       map[string]AliasTarget
	// TrustedPaths — see AppConfig field of the same name.
	TrustedPaths []string
	// IndexCommunity — see AppConfig field of the same name.
	IndexCommunity CommunityIndex
	Timeout        time.Duration
	// NoIndex — see AppConfig field of the same name.
	NoIndex bool
	// StateRateLimitPerMinute caps per-IP requests against ?state* URLs.
	// 0 ⇒ defaultRateLimitPerMinute. Also used as the token-bucket
	// burst. ADR-003 §Resource bounds.
	StateRateLimitPerMinute int
	// StateRateLimitTrustedProxies — see AppConfig field of the same name.
	// Also gates X-Forwarded-Host in requestOrigin.
	StateRateLimitTrustedProxies []string
	// StoreRealm — see AppConfig field of the same name.
	StoreRealm string
	// StoreDeny — see AppConfig field of the same name.
	StoreDeny []string
	// IPFSGateway is the gateway origin serving the store's owner images
	// (RenderConfig.IPFSGateway); it must be in the CSP img-src. Empty shows
	// the generated visuals only.
	IPFSGateway string
	// Directory lists realm and package paths for the search feature.
	// Optional: callers that already have one — the router does, for
	// /search.json — pass it so both share a singleflight group. Nil builds
	// one here.
	Directory RealmDirectory
	// Indexer, when non-nil, enables the indexer-backed search qualifiers.
	// Leave it nil, never a typed nil pointer: the interface is what
	// feature/omnisearch tests to decide whether those qualifiers exist.
	Indexer omnisearch.Indexer
}

// defaultRateLimitPerMinute is the backstop applied when no explicit value is
// configured.
//
// A backstop, not the primary defence: deployments put gnoweb behind Traefik,
// whose web-ratelimit already caps 20 req/s per IP, and the edge is the only
// layer that sees the real client address. The previous 100/min was twelve
// times stricter while being address-blind, so behind a proxy one global
// bucket throttled everyone at a rate the edge would have allowed.
const defaultRateLimitPerMinute = 1200

// The /_/api/eval budget per client. An Actions page evaluates each of its
// zero-argument functions on load, so the burst covers a load and a reload
// of a realm with a dozen of them, with room left for typing.
const (
	evalRateLimitBurst     = 40
	evalRateLimitPerMinute = 60
)

// validate checks if the HTTPHandlerConfig is valid.
func (cfg *HTTPHandlerConfig) validate() error {
	if cfg.ClientAdapter == nil {
		return errors.New("no `ClientAdapter` configured")
	}
	if cfg.Renderer == nil {
		return errors.New("no `Renderer` configured")
	}
	if cfg.Aliases == nil {
		return errors.New("no `Aliases` configured")
	}
	if cfg.StoreRealm != "" {
		if u := (weburl.GnoURL{Path: cfg.StoreRealm}); !u.IsRealm() || u.IsDir() {
			return fmt.Errorf("invalid `StoreRealm` %q: want a realm path such as /r/gnoland/store/v0", cfg.StoreRealm)
		}
		if cfg.Meta.Domain == "" {
			return errors.New("a `StoreRealm` needs a `Meta.Domain`")
		}
	}
	deny, err := storeDenyEntries(cfg.StoreDeny, cfg.Meta.Domain)
	if err != nil {
		return err
	}
	cfg.StoreDeny = deny
	// NewRouter has already normalized it; this catches a direct caller's.
	gw, err := normalizeIPFSGateway(cfg.IPFSGateway, "", "")
	if err != nil {
		return fmt.Errorf("invalid `IPFSGateway`: %w", err) // not the value: it may carry a secret
	}
	cfg.IPFSGateway = gw
	return nil
}

// HTTPHandler processes HTTP requests for gnoweb.
type HTTPHandler struct {
	Logger   *slog.Logger
	Static   StaticMetadata
	Client   ClientAdapter
	Renderer Renderer
	Aliases  map[string]AliasTarget
	Timeout  time.Duration
	policy   pagePolicy

	// Features
	Playground *playground.Handler
	Run        *run.Handler
	// State is the feature/state handler that owns every ?state* URL.
	// Built in NewHTTPHandler so the wire-in dispatch hook is a single
	// method call (ADR-003 §Architecture).
	State *state.Handler
	// Store renders the Content tab of the store realm; nil without one.
	Store *store.Handler
	// Search is the feature/omnisearch handler that owns every $search URL.
	Search *omnisearch.Handler
	// ChainMap is the feature/chainmap handler: the map of a listing, and the
	// dependencies page with its importers.
	ChainMap *chainmap.Handler
	// TxResult answers /_/api/tx-result, the outcome of a transaction $help
	// watches for. Nil without an indexer, and $help then watches nothing.
	TxResult http.Handler
	// trustedProxies are the networks whose X-Forwarded-Host is believed.
	trustedProxies []*net.IPNet
	// pkgFiles caches the package files $download and playground copies read.
	pkgFiles packageFileCache
	// counterparts caches the project listings behind the breadcrumb switch.
	counterparts counterpartCache
	// overviewRenderBudget, when not zero, replaces defaultOverviewRenderBudget.
	// Only tests set it.
	overviewRenderBudget time.Duration
}

// NewHTTPHandler creates a new HTTPHandler.
func NewHTTPHandler(logger *slog.Logger, cfg *HTTPHandlerConfig) (*HTTPHandler, error) {
	// A copy: validate normalizes it, and the caller's may be shared.
	own := *cfg
	cfg = &own
	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("config validate error: %w", err)
	}

	for _, e := range cfg.TrustedPaths {
		if why := trustedPathProblem(e); why != "" {
			logger.Warn("trusted path entry will not match the package it names", "entry", e, "reason", why)
		}
	}

	h := &HTTPHandler{
		Client:   cfg.ClientAdapter,
		Static:   cfg.Meta,
		Renderer: cfg.Renderer,
		Aliases:  cfg.Aliases,
		Timeout:  cfg.Timeout,
		Logger:   logger,
		policy:   newPagePolicy(cfg.TrustedPaths, cfg.Aliases, cfg.IndexCommunity, cfg.NoIndex),
	}
	rate := cfg.StateRateLimitPerMinute
	if rate <= 0 {
		rate = defaultRateLimitPerMinute
	}
	trustedProxies, err := state.ParseTrustedProxies(cfg.StateRateLimitTrustedProxies)
	if err != nil {
		return nil, fmt.Errorf("invalid trusted proxies config: %w", err)
	}
	h.trustedProxies = trustedProxies
	h.Playground = playground.New(playground.Deps{
		Client:   &playgroundClientAdapter{cfg.ClientAdapter},
		Packages: playgroundPackages{h},
		Logger:   logger,
		Domain:   cfg.Meta.Domain,
		// Its own bucket: evals run caller-chosen code on the node, so
		// they get a tighter budget than page reads.
		Limiter: state.NewIPLimiter(state.RateLimitConfig{
			PerMinute:      evalRateLimitPerMinute,
			Burst:          evalRateLimitBurst,
			TrustedProxies: trustedProxies,
		}),
		Timeout: h.requestTimeout(),
	})
	h.Run = run.New(run.Deps{
		Domain:      cfg.Meta.Domain,
		Remote:      cfg.Meta.RemoteHelp,
		ChainId:     cfg.Meta.ChainId,
		Highlighter: &rendererSnippetHighlighter{renderer: cfg.Renderer},
	})
	h.State = state.New(state.Deps{
		Client:      cfg.ClientAdapter,
		Highlighter: &rendererSnippetHighlighter{renderer: cfg.Renderer},
		FileFetcher: &clientFileFetcher{client: cfg.ClientAdapter},
		Logger:      logger,
		RateLimit: state.RateLimitConfig{
			PerMinute:      rate,
			Burst:          rate,
			MaxIPs:         10_000,
			TrustedProxies: trustedProxies,
		},
	})
	h.ChainMap = chainmap.New(chainmapDeps(cfg, logger, trustedProxies))
	if cfg.StoreRealm != "" {
		deps := store.Deps{
			Client:      cfg.ClientAdapter,
			RealmPath:   cfg.StoreRealm,
			Domain:      cfg.Meta.Domain,
			ChainID:     cfg.Meta.ChainId,
			Remote:      cfg.Meta.RemoteHelp,
			IPFSGateway: cfg.IPFSGateway,
			Trusted:     h.policy.trusted.contains,
			Denied:      storeDenied(cfg.StoreDeny),
			Logger:      logger,
		}
		if h.ChainMap.HasIndexer() {
			deps.Usage = h.storeUsage
		}
		h.Store = store.New(deps)
	}
	directory := cfg.Directory
	if directory == nil {
		directory = newRPCRealmDirectory(cfg.ClientAdapter, cfg.Meta.Domain, searchMaxConcurrentQueries)
	}
	// A second bucket, not a shared one: a reader browsing state and one
	// typing in the omnibar must not spend each other's budget.
	h.Search = omnisearch.New(omnisearch.Deps{
		Client:    cfg.ClientAdapter,
		Directory: searchDirectory{dir: directory},
		Indexer:   cfg.Indexer,
		Domain:    cfg.Meta.Domain,
		Limiter: state.NewIPLimiter(state.RateLimitConfig{
			PerMinute:      rate,
			TrustedProxies: trustedProxies,
		}),
		Logger: logger,
	})
	if idx, ok := cfg.Indexer.(txResultIndexer); ok {
		// Its own bucket at the search rate: a watching page polls, and must
		// not spend the reader's search or page budget. txResultSlots, not
		// the rate, is what bounds the indexer's load.
		h.TxResult = handlerTxResult(cfg.ClientAdapter, idx, state.NewIPLimiter(state.RateLimitConfig{
			PerMinute:      rate,
			TrustedProxies: trustedProxies,
		}), logger)
	}
	return h, nil
}

// storeUsage hands Explore the week's distinct callers from the map's own
// aggregate: one indexer read, refreshed every five minutes at most, serves
// both, and Explore never waits for it.
func (h *HTTPHandler) storeUsage(ctx context.Context) map[string]int {
	return usageOf(h.ChainMap.Activity(ctx))
}

// usageOf is what Explore may show of an aggregate: nothing of one that left
// part of the week unread, whose counts are lower bounds and would rank apps
// wrongly.
func usageOf(a *chainmap.Activity) map[string]int {
	if a == nil || a.Partial {
		return nil
	}
	return a.Callers
}

// searchDirectory adapts RealmDirectory to the shape feature/omnisearch
// consumes. The feature cannot import gnoweb (cycle), so it cannot name
// PathsResult; the adapter lives here, mirroring clientFileFetcher.
type searchDirectory struct{ dir RealmDirectory }

func (d searchDirectory) Paths(ctx context.Context) ([]string, []string, bool, error) {
	res, err := d.dir.Paths(ctx)
	return res.Realms, res.Packages, res.Truncated, err
}

// clientFileFetcher adapts ClientAdapter to components.FileFetcher (the
// shape state.Deps consumes for frag=source). The state package cannot
// import gnoweb directly (cycle), so the adapter lives here.
type clientFileFetcher struct {
	client ClientAdapter
}

func (f *clientFileFetcher) Fetch(ctx context.Context, pkgPath, fileName string, height int64) ([]byte, error) {
	src, _, err := f.client.File(ctx, pkgPath, fileName, height)
	return src, err
}

// ServeHTTP handles HTTP requests and only allows GET requests.
func (h *HTTPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.Logger.Debug("receiving request", "method", r.Method, "path", r.URL.Path)

	switch r.Method {
	case http.MethodGet:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		// The same URL can return HTML or markdown depending on Accept.
		w.Header().Set("Vary", "Accept")
		h.Get(w, r)
	case http.MethodPost:
		h.Post(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// requestTimeout is the deadline every GET runs under.
func (h *HTTPHandler) requestTimeout() time.Duration {
	if h.Timeout <= 0 {
		return defaultRequestTimeout
	}
	return h.Timeout
}

// Get processes a GET HTTP request and renders the appropriate page.
func (h *HTTPHandler) Get(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	defer func() {
		h.Logger.Debug("request completed",
			"url", r.URL.String(),
			"elapsed", time.Since(start).String())
	}()

	ctx, cancel := context.WithTimeout(r.Context(), h.requestTimeout())
	defer cancel()
	r = r.WithContext(ctx)

	// Theme cookie is embedded in the HTML before CSS loads to prevent FOUC.
	theme := readWhitelistedCookie(r, "theme", "light", "dark")

	indexData := components.IndexData{
		HeadData: components.HeadData{
			AssetsPath:        h.Static.AssetsPath,
			ChromaPath:        h.Static.ChromaPath,
			ChainId:           h.Static.ChainId,
			Remote:            h.Static.RemoteHelp,
			AssetsVersion:     h.Static.AssetsVersion,
			AnalyticsHostname: h.Static.AnalyticsHostname,
			CSPNonce:          CSPNonceFromContext(r.Context()),
		},
		FooterData: components.FooterData{
			Analytics: components.AnalyticsData{
				Enabled: h.Static.Analytics,
			},
		},
		Theme:  theme,
		Banner: h.Static.Banner,
	}

	// Resolve GnowebPath aliases once, BEFORE parsing: every downstream
	// dispatch (state, source, package view) and the realm notice must see
	// the path that is rendered. Aliases do not chain.
	requested := *r.URL
	alias, aliased := h.Aliases[r.URL.Path]
	staticPage := aliased && alias.Kind == StaticMarkdown
	realmAlias := aliased && alias.Kind == GnowebPath
	if realmAlias {
		indexData.SearchBase = r.URL.Path
		r.URL.Path = alias.Value
	}

	// Parse the URL
	gnourl, err := weburl.ParseFromURL(r.URL)
	if err != nil {
		h.Logger.Warn("unable to parse url path", "path_length", len(r.URL.EscapedPath()), "error", err)

		// A `$state&json` request must get a JSON envelope even when the
		// URL fails to parse — honor the JSON-in/JSON-out contract instead
		// of returning an HTML body the client can't decode.
		if isFeatureJSONRequest(r.URL) {
			writeJSONErrorResponse(w, http.StatusNotFound, "invalid path")
			return
		}

		indexData.BodyView = components.StatusErrorComponent("invalid path")
		h.setHead(w, &indexData.HeadData, &servedPage{}, http.StatusNotFound)
		w.WriteHeader(http.StatusNotFound)
		if err := components.IndexLayout(indexData).Render(w); err != nil {
			h.Logger.Error("failed to render error view", "error", err)
		}
		return
	}
	// The state branch builds its header before prepareIndexBodyView does.
	gnourl.Origin = requestOrigin(r, h.trustedProxies)

	// A static page is named by its alias key, which may read as a file:
	// /license.md or /Terms would otherwise be a file under "/".
	classified := gnourl
	if staticPage {
		classified = &weburl.GnoURL{Path: requested.Path, Query: gnourl.Query, WebQuery: gnourl.WebQuery}
	}
	sp := h.classifyPage(w, classified)

	// The function list as JSON, for agents that want to know what to call.
	if gnourl.WebQuery.Has("help") && gnourl.WebQuery.Has("json") {
		h.ServeHelpJSON(r.Context(), gnourl, w)
		return
	}

	// Handle download request outside of component rendering flow.
	if gnourl.WebQuery.Has("download") {
		h.ServeSourceDownload(r.Context(), gnourl, w, r)
		return
	}

	// $play opens the package in the playground.
	if gnourl.WebQuery.Has("play") && (gnourl.IsRealm() || gnourl.IsPure()) && !gnourl.IsDir() {
		serveRedirect(w, r, playground.CopyURL(gnourl.Path, gnourl.File), h.Static)
		return
	}

	// Head metadata names the URL the client asked for, not the alias
	// target: /about and /r/gnoland/pages:p/about serve one page, and
	// /about is the address to publish.
	switch {
	case realmAlias:
		if u, err := weburl.ParseFromURL(&requested); err == nil {
			if u.IsFile() { // an alias key, as /license.md, is no file under "/"
				u.Path, u.File = path.Join(u.Path, u.File), ""
			}
			sp.url = u
		}
	case staticPage:
		// A static page renders the same bytes whatever the query says, so
		// /about?utm_source=x is /about and may still name itself.
		u := *classified
		u.Query = nil
		sp.url = &u
	}

	// State explorer (all ?state* URLs). The feature/state.Handler.Handle
	// internally dispatches:
	//   - ?state&json[&oid|&tid]  → JSON API path, writes body directly to w
	//   - ?state&frag=*           → htmx HTML fragment, writes body directly to w
	//   - ?state[&oid=X[&tid=Y]]  → HTML page path, returns *components.View
	//                                so IndexLayout wraps it in gnoweb chrome
	// ADR-003 §Architecture wire-in. Body-already-written paths return nil
	// View; page path returns a non-nil View for chrome composition.
	if gnourl.WebQuery.Has("state") {
		status, view := h.State.Handle(r.Context(), w, r, gnourl)
		if view == nil {
			// Direct-write path (json or fragment): body and headers
			// already on w; nothing else to render.
			return
		}
		// Page path: wrap the state body in IndexLayout chrome. Set
		// HeaderData here so the global header — breadcrumb +
		// Content/State/Source/Actions tabs — renders against this realm
		// instead of inheriting zero values and pointing the tabs at empty
		// URLs.
		indexData.Mode = components.ViewModeRealm
		h.setHeaderForRealm(&indexData, gnourl)
		// Looked up only once State.Handle returns a view: json, fragment
		// and rate-limited answers render no header, so they pay for none.
		indexData.HeaderData.Breadcrumb.Counterpart = h.startCounterpart(r.Context(), gnourl)()
		settleHeader(&indexData, status)
		indexData.BodyView = view
		h.setHead(w, &indexData.HeadData, &sp, status)
		w.WriteHeader(status)
		if err := components.IndexLayout(indexData).Render(w); err != nil {
			h.Logger.Error("failed to render state page", "error", err)
		}
		return
	}

	// Scoped search (all $search URLs). Mirrors the state wire-in: the
	// feature dispatches json vs page internally and returns a nil View when
	// it has already written the body.
	if ownsSearchURL(gnourl.WebQuery) {
		status, view := h.Search.Handle(r.Context(), w, r, gnourl)
		if view == nil {
			return
		}
		// Search answers on /u/ and chain-wide too, so the chrome follows
		// the URL rather than assuming a realm. Chain-wide results name no
		// package: realm tabs there would lead to State/Source/Actions
		// pages for "/" that do not exist.
		switch {
		case gnourl.IsPure():
			indexData.Mode = components.ViewModePackage
		case gnourl.IsUser():
			indexData.Mode = components.ViewModeUser
		case gnourl.IsRealm():
			indexData.Mode = components.ViewModeRealm
		default:
			indexData.Mode = components.ViewModeExplorer
		}
		h.setHeaderForRealm(&indexData, gnourl)
		// The `?q=` a no-JS search adds is the search's, not the realm's:
		// left in, the header input reads `/r/x?q=…` and Enter navigates
		// there. Clone: the map is shared with the request's GnoURL.
		if u := &indexData.HeaderData.RealmURL; u.Query.Has("q") {
			u.Query = maps.Clone(u.Query)
			u.Query.Del("q")
		}
		indexData.HeaderData.SearchQuery = omnisearch.QueryTerm(gnourl)
		// An unbounded URL space where each URL costs a path listing: not
		// something to invite crawlers into, and cheap to cache briefly.
		// finalRobots keeps a page that asked for less at noindex, nofollow.
		w.Header().Set("X-Robots-Tag", noIndexNoFollow.String())
		w.Header().Set("Cache-Control", "max-age=5")
		settleHeader(&indexData, status)
		indexData.BodyView = view
		h.setHead(w, &indexData.HeadData, &sp, status)
		w.WriteHeader(status)
		if err := components.IndexLayout(indexData).Render(w); err != nil {
			h.Logger.Error("failed to render search page", "error", err)
		}
		return
	}

	// Set the header mode based on the URL type and context
	switch {
	case r.RequestURI == "/": // is home path
		indexData.Mode = components.ViewModeHome
	case gnourl.IsPure():
		indexData.Mode = components.ViewModePackage
	case gnourl.IsUser():
		indexData.Mode = components.ViewModeUser
	case gnourl.IsPlayground():
		indexData.Mode = components.ViewModePlayground
	default:
		indexData.Mode = components.ViewModeRealm
	}

	// $deps costs an indexer scan per package: off the index and off the
	// crawl path, as $search is. finalRobots keeps it at that.
	if gnourl.WebQuery.Has("deps") {
		w.Header().Set("X-Robots-Tag", noIndexNoFollow.String())
	}

	sp.render.markdown = negotiatesMarkdown(r.Header.Get("Accept"))
	status, bodyView := h.prepareIndexBodyView(r, &indexData, &sp.render)
	if sp.render.redirect != "" {
		serveRedirect(w, r, sp.render.redirect, h.Static)
		return
	}
	settleHeader(&indexData, status)

	// The realm and static-markdown paths return a markdown view; serve its
	// raw source verbatim with a text/markdown Content-Type, bypassing the layout.
	if bodyView.Type == components.MarkdownViewType {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		// The body stays verbatim; the header carries the notice instead.
		if indexData.HeaderData.Notice.Enabled() {
			w.Header().Set(RealmNoticeHeader, "community")
		}
		// Render() output reaches the client unsanitized here, so pin the type:
		// without this a browser may sniff the body back into HTML and run it.
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(status)
		if err := bodyView.Render(w); err != nil {
			h.Logger.Error("failed to render markdown view", "error", err)
		}
		return
	}

	indexData.BodyView = bodyView
	h.setHead(w, &indexData.HeadData, &sp, status)

	// Render the final page with the rendered body
	w.WriteHeader(status)
	if err := components.IndexLayout(indexData).Render(w); err != nil {
		h.Logger.Error("failed to render index component", "error", err)
	}
}

// classifyPage classifies the page at u and sets what follows from its kind
// alone: the link policy and the robots policy. The community notice reads
// the same classification, in setHeaderForRealm. The
// X-Robots-Tag header is set here, before any branch writes, since the
// markdown, JSON and download responses have no head to carry a robots meta. A
// markdown alias serves bytes the operator wrote; a realm alias serves
// whatever its target renders, so u is the target and the alias keeps the
// target's kind.
func (h *HTTPHandler) classifyPage(w http.ResponseWriter, u *weburl.GnoURL) servedPage {
	sp := servedPage{url: u, target: u, kind: h.policy.kind(u)}
	sp.robots = h.policy.robots(sp.kind, u)
	sp.render.links = sp.kind.links()
	if sp.robots != indexFollow {
		w.Header().Set("X-Robots-Tag", sp.robots.String())
	}
	return sp
}

// finalRobots is what the page tells search engines once its status is
// known, and sets the X-Robots-Tag header to match. An error, a user page
// with nothing to show, or a state explorer page that asked for less, is
// noindex, nofollow whatever the policy granted.
func finalRobots(w http.ResponseWriter, sp *servedPage, status int) robots {
	r := sp.robots
	if status != http.StatusOK || sp.render.empty || w.Header().Get("X-Robots-Tag") == noIndexNoFollow.String() {
		r = noIndexNoFollow
	}
	if r != indexFollow {
		w.Header().Set("X-Robots-Tag", r.String())
	}
	return r
}

// maxPostFormBytes caps r.Body for the redirect form. The form carries
// short fields (path, height, file); 64 KiB leaves plenty of headroom.
const maxPostFormBytes = 64 * 1024

// Post processes a POST HTTP request.
func (h *HTTPHandler) Post(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	defer func() {
		h.Logger.Debug("request completed",
			"url", r.URL.String(),
			"elapsed", time.Since(start).String())
	}()

	r.Body = http.MaxBytesReader(w, r.Body, maxPostFormBytes)
	if err := r.ParseForm(); err != nil {
		h.Logger.Error("failed to parse form", "error", err)
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	// Parse the URL
	gnourl, err := weburl.ParseFromURL(r.URL)
	if err != nil {
		h.Logger.Warn("unable to parse url path", "path_length", len(r.URL.EscapedPath()), "error", err)
		http.Error(w, "invalid path", http.StatusNotFound)
		return
	}

	// Extract path from hidden form field if present.
	// The value is HTML-escaped in the form and URL-encoded when building the redirect.
	if gnoPath := r.PostForm.Get("__gno_path"); gnoPath != "" {
		gnourl.Args = gnoPath
		// Remove from form data so it's not included in query params
		r.PostForm.Del("__gno_path")
	}

	// Use remaining form data as query
	gnourl.Query = r.PostForm

	// Build redirect URL using EncodeFormURL.
	// url.PathEscape encodes slashes and delimiter characters; the args remain part of
	// the path (e.g. /r/realm:args), not a URL scheme.
	sanitizedRedirectURL := gnourl.EncodeFormURL()

	// Defense-in-depth: validate redirect URL to prevent open redirects,
	// This can happen when path is "/" and file is "evil.domain" -> "//evil.domain"
	if strings.HasPrefix(sanitizedRedirectURL, "//") {
		h.Logger.Warn("blocked unsafe redirect", "url", sanitizedRedirectURL)
		http.Error(w, "invalid redirect", http.StatusBadRequest)
		return
	}

	// Redirect to the new URL
	http.Redirect(w, r, sanitizedRedirectURL, http.StatusSeeOther)
}

// prepareIndexBodyView prepares the data and main view for the index page.
// An HTML page that renders a document records what it says about itself in
// pr.lead; a markdown response has no head, so it leaves it empty.
func (h *HTTPHandler) prepareIndexBodyView(r *http.Request, indexData *components.IndexData, pr *pageRender) (int, *components.View) {
	ctx := r.Context()

	// Get already resolved GnowebPath aliases; only StaticMarkdown is left.
	aliasTarget, aliasExists := h.Aliases[r.URL.Path]

	gnourl, err := weburl.ParseFromURL(r.URL)
	if err != nil {
		h.Logger.Warn("invalid gno url path", "path_length", len(r.URL.EscapedPath()), "error", err)
		return http.StatusNotFound, components.StatusErrorComponent("invalid path")
	}
	gnourl.Origin = requestOrigin(r, h.trustedProxies)

	h.setHeaderForRealm(indexData, gnourl)

	// Only a deployment that can list importers serves $deps; without an
	// indexer the overview's graph is all there is, and $deps falls through
	// to the package like any web query gnoweb does not know. The header's
	// tabs then follow the page that renders.
	servesDeps := gnourl.WebQuery.Has("deps") && h.ChainMap.HasIndexer() && (gnourl.IsRealm() || gnourl.IsPure())
	if gnourl.WebQuery.Has("deps") && !servesDeps {
		u := &indexData.HeaderData.RealmURL
		u.WebQuery = maps.Clone(u.WebQuery)
		u.WebQuery.Del("deps")
	}

	switch {
	case aliasExists && aliasTarget.Kind == StaticMarkdown:
		if pr.markdown {
			return http.StatusOK, components.MarkdownView([]byte(aliasTarget.Value))
		}
		indexData.HeaderData.Static = true
		return h.GetMarkdownView(gnourl, aliasTarget, pr)
	case servesDeps:
		return h.GetDepsView(r, gnourl)
	case isPackageURL(gnourl):
		// A markdown answer has no header, so it skips the counterpart lookup.
		if pr.markdown {
			return h.GetPackageView(ctx, gnourl, indexData, pr)
		}
		counterpart := h.startCounterpart(ctx, gnourl)
		status, view := h.GetPackageView(ctx, gnourl, indexData, pr)
		if pr.redirect == "" { // a redirect renders no header to wait for
			indexData.HeaderData.Breadcrumb.Counterpart = counterpart()
		}
		return status, view
	case gnourl.IsPlayground():
		return h.Playground.GetPlaygroundView(ctx, gnourl)
	default:
		h.Logger.Debug("invalid path: path is neither a pure package or a realm")
		return http.StatusBadRequest, components.StatusErrorComponent("invalid path")
	}
}

// GetMarkdownView handles rendering of markdown files.
func (h *HTTPHandler) GetMarkdownView(gnourl *weburl.GnoURL, alias AliasTarget, pr *pageRender) (int, *components.View) {
	var content bytes.Buffer

	// Use Goldmark for Markdown parsing
	meta, err := h.Renderer.RenderRealm(&content, gnourl, []byte(alias.Value), h.renderContext(pr))
	if err != nil {
		h.Logger.Error("unable to render markdown file", "error", err, "path", gnourl.EncodeURL())
		return GetClientErrorStatusView(gnourl, err, 0)
	}
	// A page the operator ships may name itself; anything else is read off
	// what the page displays.
	pr.lead = pageLead{
		title:       cmp.Or(alias.Title, meta.Title),
		description: cmp.Or(alias.Description, meta.Description),
	}

	return http.StatusOK, components.RealmView(components.RealmData{
		TocItems:         &components.RealmTOCData{Items: meta.Toc.Items},
		ComponentContent: components.NewReaderComponent(&content),
	})
}

// GetPackageView handles package pages, including help, source, directory, and user views.
func (h *HTTPHandler) GetPackageView(ctx context.Context, gnourl *weburl.GnoURL, indexData *components.IndexData, pr *pageRender) (int, *components.View) {
	// Handle Map page: the listing below the path, drawn rather than listed.
	if gnourl.WebQuery.Has("map") {
		return h.GetMapView(ctx, gnourl, indexData)
	}

	// Handle Help page
	if gnourl.WebQuery.Has("help") {
		return h.GetHelpView(ctx, gnourl)
	}

	// Handle Run page: a script against an existing realm or package, or
	// one of its files. A listing, a user, a missing file, a path with no
	// package, or a $source page renders as if $run were not there, its
	// header tabs included.
	if gnourl.WebQuery.Has("run") && !gnourl.WebQuery.Has("source") &&
		(gnourl.IsRealm() || gnourl.IsPure()) && !gnourl.IsDir() {
		jdoc, err := h.Client.Doc(ctx, gnourl.Path, 0)
		if err == nil && gnourl.IsFile() {
			var files []string
			files, err = h.Client.ListFiles(ctx, gnourl.Path, 0)
			if err == nil && !slices.Contains(files, gnourl.File) {
				err = ErrClientFileNotFound
			}
		}
		switch {
		case err == nil:
			return h.Run.GetRunView(gnourl, jdoc.Funcs)
		case !errors.Is(err, ErrClientPackageNotFound) && !errors.Is(err, ErrClientFileNotFound):
			h.Logger.Error("unable to fetch the package to run", "error", err)
			return GetClientErrorStatusView(gnourl, err, 0)
		}
	}
	if gnourl.WebQuery.Has("run") {
		u := &indexData.HeaderData.RealmURL
		// Clone: the map is shared with the request's GnoURL.
		u.WebQuery = maps.Clone(u.WebQuery)
		u.WebQuery.Del("run")
	}

	// Handle Source page: with a file -> source code view; without -> package overview.
	if gnourl.WebQuery.Has("source") || gnourl.IsFile() {
		if gnourl.IsFile() || gnourl.WebQuery.Get("file") != "" {
			return h.GetSourceView(ctx, gnourl, pr)
		}
		return h.GetOverviewView(ctx, gnourl, pr)
	}

	// Handle Source page
	if gnourl.IsDir() || gnourl.IsPure() {
		return h.GetDirectoryView(ctx, gnourl, indexData, pr)
	}

	// Handle User page
	if gnourl.IsUser() {
		return h.GetUserView(ctx, gnourl, pr)
	}

	// The store realm's own front pages get a richer view; every other path,
	// tab and render argument keeps the realm's markdown.
	if h.Store != nil && !pr.markdown {
		if view, meta := h.Store.View(ctx, gnourl); view != nil {
			// Category labels are the realm's own words: only a store realm
			// gnoweb vouches for puts them in the head.
			pr.lead = pageLead{title: meta.Title, description: meta.Description, fixed: h.policy.kind(gnourl) != pageCommunity}
			return meta.Status, view
		}
	}

	// Ultimately get realm view
	if pr.markdown {
		return h.GetMarkdownRealmView(ctx, gnourl, indexData, pr)
	}
	return h.GetRealmView(ctx, gnourl, indexData, pr)
}

// fetchRealm fetches a realm's raw Render() output. On success it returns the
// bytes with ok=true and the status/fallback unset. When the realm cannot be
// rendered it returns ok=false with the HTML fallback view and status to send as-is.
func (h *HTTPHandler) fetchRealm(ctx context.Context, gnourl *weburl.GnoURL, indexData *components.IndexData, pr *pageRender) ([]byte, int, *components.View, bool) {
	raw, err := h.Client.Realm(ctx, gnourl.Path, gnourl.EncodeArgs())
	switch {
	case err == nil:
		return raw, 0, nil, true
	case errors.Is(err, ErrClientRenderNotDeclared):
		// No Render() declared: fall back to directory view (which will show README.md if present)
		pr.argsIgnored = true
		status, view := h.GetDirectoryView(ctx, gnourl, indexData, pr)
		return nil, status, view, false
	case errors.Is(err, ErrClientPackageNotFound):
		// No realm exists here, try to display underlying paths
		pr.argsIgnored, pr.listing = true, true
		status, view := h.GetPathsListView(ctx, gnourl, indexData)
		return nil, status, view, false
	default:
		h.Logger.Error("unable to fetch realm", "error", err, "path", gnourl.EncodeURL())
		status, view := GetClientErrorStatusView(gnourl, err, 0)
		return nil, status, view, false
	}
}

// GetRealmView renders a realm page as HTML, or returns an error/status if not available.
func (h *HTTPHandler) GetRealmView(ctx context.Context, gnourl *weburl.GnoURL, indexData *components.IndexData, pr *pageRender) (int, *components.View) {
	raw, status, fallback, ok := h.fetchRealm(ctx, gnourl, indexData, pr)
	if !ok {
		return status, fallback
	}

	var content bytes.Buffer
	meta, err := h.Renderer.RenderRealm(&content, gnourl, raw, h.renderContext(pr))
	if err != nil {
		h.Logger.Error("unable to render realm", "error", err, "path", gnourl.EncodeURL())
		return GetClientErrorStatusView(gnourl, err, 0)
	}
	pr.lead = pageLead{title: meta.Title, description: meta.Description}

	return http.StatusOK, components.RealmView(components.RealmData{
		TocItems: &components.RealmTOCData{
			Items: meta.Toc.Items,
		},
		// NOTE: `RenderRealm` should ensure that HTML content is
		// sanitized before rendering
		ComponentContent: components.NewReaderComponent(&content),
	})
}

// GetMarkdownRealmView serves a realm's raw Render() output as text/markdown. It
// falls back to the directory, paths-list, or error view when the realm cannot be fetched.
func (h *HTTPHandler) GetMarkdownRealmView(ctx context.Context, gnourl *weburl.GnoURL, indexData *components.IndexData, pr *pageRender) (int, *components.View) {
	raw, status, fallback, ok := h.fetchRealm(ctx, gnourl, indexData, pr)
	if !ok {
		return status, fallback
	}
	return http.StatusOK, components.MarkdownView(raw)
}

// MaxUserContributions caps how many contributions /u/<user> renders per
// namespace; a resolved user lists two.
// Each entry costs a weburl parse and a sort comparison;
// an unbounded cap turns a single GET into a 10k-iteration amplifier.
// It equals the node's own qpaths default, the cap this page always got
// before ListPaths forwarded its limit: lower would drop the tail of a large
// namespace and count what is left as the total.
// Exported so external tests assert against the documented cap.
// TODO: paginate via ?page= when a contributor exceeds this cap.
const MaxUserContributions = 1000

// buildContributions returns the sorted list of contributions (packages and
// realms) deployed under any of the given namespaces.
func (h *HTTPHandler) buildContributions(ctx context.Context, namespaces ...string) ([]components.UserContribution, int, error) {
	var paths []string
	for _, ns := range namespaces {
		nsPaths, err := h.Client.ListPaths(ctx, "@"+ns, MaxUserContributions)
		if err != nil {
			h.Logger.Error("unable to query contributions", "user", ns, "error", err)
			return nil, 0, fmt.Errorf("unable to query contributions for user %q: %w", ns, err)
		}
		paths = append(paths, nsPaths...)
	}

	contribs := make([]components.UserContribution, 0, len(paths))
	realmCount := 0
	for _, raw := range paths {
		// An empty listing is a single blank line, not a malformed path.
		if raw == "" {
			continue
		}

		trimmed := strings.TrimPrefix(raw, h.Static.Domain)
		u, err := weburl.Parse(trimmed)
		if err != nil {
			h.Logger.Warn("bad contribution URL", "path", raw, "error", err)
			continue
		}
		ctype := components.UserContributionTypePackage
		if u.IsRealm() {
			ctype = components.UserContributionTypeRealm
			realmCount++
		}
		contribs = append(contribs, components.UserContribution{
			Title: components.PackageName(raw),
			URL:   raw,
			Type:  components.UserContributionType(ctype),
			// TODO: size, description, date...
		})
	}

	sort.Slice(contribs, func(i, j int) bool {
		if contribs[i].Title != contribs[j].Title {
			return contribs[i].Title < contribs[j].Title
		}
		return contribs[i].URL < contribs[j].URL
	})
	return slices.Clip(contribs), realmCount, nil
}

// reUsername is the shape r/sys/users accepts: it mirrors gnolang, so gnoweb
// reads the same source rather than a copy that could drift out of it.
var reUsername = gno.Re_name.Compile()

// maxUsernameLen mirrors maxNameLen in r/sys/users, which caps a name in
// bytes on top of the shape reUsername checks.
const maxUsernameLen = 64

// UserRegistryPath is the realm that maps gno.land names to addresses, and the
// only source gnoweb has for either side of the pair.
const UserRegistryPath = "/r/sys/users"

// userIdentity is the pair behind a /u/ path segment. Each field is empty when
// the registry could not confirm it, so a chain that does not deploy the
// registry yields the zero value and every caller falls back to the segment.
type userIdentity struct {
	Name    string // the user's current registered name
	Address string // the bech32 address that name belongs to
	// Registration is whether the registry answered at all: an empty Name
	// is the same for "nobody holds it" and "no answer".
	Registration components.UserRegistration
}

// reUserData reads the pair out of the value repr vm/qeval prints for a
// *UserData:
//
//	(&(struct{("g1…" .uverse.address),("alice" string),(false bool)} gno.land/r/sys/users.UserData) *gno.land/r/sys/users.UserData)
//
// The realm exports no string-returning resolver, and .Name() on the returned
// pointer panics when it is nil, so one qeval plus this match is the cheapest
// lookup that cannot fault. Matching on each field's type tag means a field
// added before or after the pair does not shift the result (one inserted
// between them, or swapping them, would), and an unrecognized shape is an
// error rather than a silent "no user".
var reUserData = regexp.MustCompile(`\("(g1[a-z0-9]+)" \.uverse\.address\),\("([a-z0-9_-]*)" string\)`)

// resolveUser asks r/sys/users which name and address stand behind a /u/
// segment, accepting either form as input. ResolveAny answers both questions
// the page has in a single qeval: whether the user exists at all, which gates
// the page, and the other half of the pair, which the page prints.
//
// A chain without the registry answers the zero value and no error, which is
// the gnodev case; a chain that could not be asked returns an error, since a
// 404 published on a timeout deletes a real user's page for as long as a
// crawler remembers it.
func (h *HTTPHandler) resolveUser(ctx context.Context, input string) (userIdentity, error) {
	// An address is its own answer for half the pair, registry or not: it is
	// already the address, and it is a namespace by construction.
	identity := userIdentity{}
	if isGnoAddress(input) {
		identity.Address = input
	}

	// A quarter of the request budget at most, so a hung registry leaves the
	// rest of the page the time it needs; a timeout here is an ordinary
	// lookup error.
	lookupCtx, cancel := context.WithTimeout(ctx, min(h.requestTimeout()/4, maxUserLookupTimeout))
	defer cancel()
	res, err := h.Client.Eval(lookupCtx, UserRegistryPath, fmt.Sprintf("ResolveAny(%q)", input))
	switch {
	case errors.Is(err, ErrClientPackageNotFound):
		h.Logger.Debug("no user registry on this chain", "error", err)
		return identity, nil
	case err != nil:
		return identity, err
	}

	// ResolveAny returns (*UserData, bool); the pointer is the first line, and
	// it is the only one that carries the pair.
	line, _, _ := bytes.Cut(bytes.TrimSpace(res), []byte("\n"))
	if bytes.HasPrefix(line, []byte("(nil ")) {
		identity.Registration = components.UserRegistrationNone
		return identity, nil
	}

	match := reUserData.FindSubmatch(line)
	if match == nil {
		// Reading an unknown shape as "no user" would 404 every registered
		// user at once, and in silence.
		return identity, fmt.Errorf("%w: unexpected ResolveAny result %q", ErrClientResponse, line)
	}
	// An address resolves to itself or not at all; a registry naming another
	// one would have the page print two different addresses as one user.
	if identity.Address != "" && string(match[1]) != identity.Address {
		return identity, fmt.Errorf("%w: ResolveAny(%q) answered for %q", ErrClientResponse, input, match[1])
	}
	return userIdentity{
		Name:         string(match[2]),
		Address:      string(match[1]),
		Registration: components.UserRegistrationRegistered,
	}, nil
}

// isAliasTarget reports whether one of this gnoweb's own aliases points at
// path. The operator published it on purpose, so the gate below must not 404 a
// URL gnoweb itself advertises: "/docs" maps to "/u/docs", and `docs` is
// neither a registered user nor a namespace holding a package.
func (h *HTTPHandler) isAliasTarget(path string) bool {
	for _, target := range h.Aliases {
		if target.Kind == GnowebPath && target.Value == path {
			return true
		}
	}
	return false
}

// isGnoAddress reports whether s is a gno bech32 address, which is a namespace
// by construction.
func isGnoAddress(s string) bool {
	_, err := crypto.AddressFromBech32(s)
	return err == nil
}

// CreateUsernameFromBech32 creates a shortened version of the username if it's a valid bech32 address.
func CreateUsernameFromBech32(username string) string {
	if !isGnoAddress(username) {
		return username
	}

	return username[:4] + "..." + username[len(username)-4:]
}

// GetUserView returns the user profile view for a given GnoURL. The segment
// may be either half of the pair: /u/<name> and /u/<address> serve the same
// page, and each prints the other half. A page is served only for an address,
// a namespace holding packages, a current name r/sys/users resolves to itself,
// or a path this gnoweb's own aliases publish; anything else would be a
// fabricated profile.
func (h *HTTPHandler) GetUserView(ctx context.Context, gnourl *weburl.GnoURL, pr *pageRender) (int, *components.View) {
	segment := gnourl.Username()

	isAddress := isGnoAddress(segment)
	if !isAddress && (len(segment) > maxUsernameLen || !reUsername.Matches(segment)) {
		return http.StatusNotFound, components.StatusUserNotFoundComponent("")
	}

	// A failed lookup is only fatal where the gate needs it, below: an address
	// or a namespace holding packages is served without the registry.
	identity, resolveErr := h.resolveUser(ctx, segment)
	if resolveErr != nil {
		h.Logger.Warn("unable to resolve user", "user", segment, "error", resolveErr)
	}

	// A resolved user may deploy under both halves of the pair, since
	// r/sys/names lets any address deploy under its own address namespace, so
	// /u/<name> and /u/<address> both list both. The name comes first: its
	// home realm is tried first and it is what the page is titled by. An old alias
	// resolves to the current name, not to itself, so it keeps its own
	// segment and still shows what the old name holds.
	namespaces := []string{segment}
	if identity.Name != "" && (segment == identity.Name || segment == identity.Address) {
		namespaces = []string{identity.Name, identity.Address}
	}

	contribs, realmCount, err := h.buildContributions(ctx, namespaces...)
	if err != nil {
		h.Logger.Error("unable to build contributions", "error", err)
		return GetClientErrorStatusView(gnourl, err, 0)
	}

	// Only the current name of a live user counts, which is the rule
	// r/sys/names applies before authorizing a deploy: unknown, deleted and
	// renamed-away names do not.
	isCurrentName := identity.Name != "" && identity.Name == segment
	if !isAddress && !isCurrentName && len(contribs) == 0 && !h.isAliasTarget(gnourl.Path) {
		if resolveErr != nil {
			return GetClientErrorStatusView(gnourl, resolveErr, 0)
		}
		return http.StatusNotFound, components.StatusUserNotFoundComponent(segment)
	}

	var content bytes.Buffer

	// Render the first home realm the pair has; the link under the avatar
	// points at the same one.
	namespace := namespaces[0]
	for _, ns := range namespaces {
		raw, err := h.Client.Realm(ctx, "/r/"+ns+"/home", "")
		if err != nil {
			h.Logger.Debug("unable to fetch user realm", "username", ns, "error", err)
			continue
		}
		namespace = ns
		if _, err := h.Renderer.RenderRealm(&content, gnourl, raw, h.renderContext(pr)); err != nil {
			h.Logger.Debug("unable to render user realm", "username", ns, "error", err)
		}
		break
	}

	// Nothing rendered and nothing published: the page shows only the name
	// the link typed, so it is not worth an index entry.
	pr.empty = content.Len() == 0 && len(contribs) == 0

	// Compute package counts
	pkgCount := len(contribs)
	pureCount := pkgCount - realmCount

	// The page is titled by the name; an address with no name behind it has
	// none, and the view titles it by the address instead.
	// TODO: get a display name from r/profile.
	username := namespaces[0]
	if username == identity.Address {
		username = ""
	}

	// An old name resolves to the current one, which the page points at.
	var currentName string
	if username != "" && identity.Name != "" && identity.Name != username {
		currentName = identity.Name
	}

	data := components.UserData{
		Username:      username,
		Namespace:     namespace,
		HomeLabel:     CreateUsernameFromBech32(namespace),
		Address:       identity.Address,
		CurrentName:   currentName,
		Registration:  identity.Registration,
		Contributions: contribs,
		PackageCount:  pkgCount,
		RealmCount:    realmCount,
		PureCount:     pureCount,
		Content:       components.NewReaderComponent(&content),
		// TODO: add bio, pic, links, teams, etc.
	}

	return http.StatusOK, components.UserView(data)
}

// callableFuncs returns the exported non-method funcs of a package, without
// their leading "cur realm" param: the signature still shows it, but no one
// passes it.
func callableFuncs(jdoc *doc.JSONDocumentation) []*doc.JSONFunc {
	fsigs := []*doc.JSONFunc{}
	for _, fun := range jdoc.Funcs {
		if !(fun.Type == "" && token.IsExported(fun.Name)) {
			continue
		}
		if len(fun.Params) >= 1 && fun.Params[0].Type == "realm" {
			fun.Params = fun.Params[1:]
		}
		fsigs = append(fsigs, fun)
	}
	return fsigs
}

// ServeHelpJSON serves the callable functions of a package as JSON.
func (h *HTTPHandler) ServeHelpJSON(ctx context.Context, gnourl *weburl.GnoURL, w http.ResponseWriter) {
	jdoc, err := h.Client.Doc(ctx, gnourl.Path, 0)
	if err != nil {
		status, msg := clientErrorMessage(err, 0)
		writeJSONErrorResponse(w, status, msg)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_ = json.NewEncoder(w).Encode(struct {
		PkgPath   string          `json:"pkg_path"`
		ChainID   string          `json:"chain_id"`
		Remote    string          `json:"remote"`
		Functions []*doc.JSONFunc `json:"functions"`
	}{path.Join(h.Static.Domain, gnourl.Path), h.Static.ChainId, h.Static.RemoteHelp, callableFuncs(jdoc)})
}

func (h *HTTPHandler) GetHelpView(ctx context.Context, gnourl *weburl.GnoURL) (int, *components.View) {
	jdoc, err := h.Client.Doc(ctx, gnourl.Path, 0)
	if err != nil {
		h.Logger.Error("unable to fetch qdoc", "error", err)
		return GetClientErrorStatusView(gnourl, err, 0)
	}

	docs := newPageDocRenderer(h.Renderer, gnourl.Path, 0, time.Time{})
	// renderDoc renders a markdown documentation string to a Component, with
	// the bytes it charged to the page. Returns nil for empty input; renderer
	// errors degrade to escaped text.
	renderDoc := func(src string) (components.Component, int) {
		if strings.TrimSpace(src) == "" {
			return nil, 0
		}
		var buf bytes.Buffer
		if err := docs.RenderDocumentation(&buf, []byte(src)); err != nil {
			h.Logger.Warn("render doc failed — falling back to escaped plain text",
				"error", err)
			return components.NewReaderComponent(bytes.NewBufferString(template.HTMLEscapeString(src))), 0
		}
		return components.NewReaderComponent(&buf), buf.Len()
	}

	// The package doc shows first, so it renders first against the page budget.
	pkgDoc, _ := renderDoc(jdoc.PackageDoc)
	fsigs := callableFuncs(jdoc)

	// Get selected function
	selArgs := make(map[string]string)
	selFn := gnourl.WebQuery.Get("func")
	selSend := gnourl.WebQuery.Get(".send")
	// The send value is printed into the gnokey command the page offers to
	// copy, so only a coin list gnokey would parse is kept, in canonical form:
	// ParseCoins accepts whitespace, newlines included, that the copy button
	// would otherwise split the command on.
	if coins, err := std.ParseCoins(selSend); err != nil {
		selSend = ""
	} else {
		selSend = coins.String()
	}
	if selFn != "" {
		for _, fn := range fsigs {
			if selFn != fn.Name {
				continue
			}

			for _, param := range fn.Params {
				selArgs[param.Name] = gnourl.WebQuery.Get(param.Name)
			}

			fsigs = []*doc.JSONFunc{fn}
			break
		}
	}
	truncated := len(fsigs) > components.MaxHelpFunctions
	if truncated {
		fsigs = fsigs[:components.MaxHelpFunctions]
	}

	data := components.HelpData{
		SelectedFunc: selFn,
		SelectedArgs: selArgs,
		SelectedSend: selSend,
		RealmName:    components.PackageName(gnourl.Path),
		// TODO: get chain domain and use that.
		ChainId:   h.Static.ChainId,
		PkgPath:   path.Join(h.Static.Domain, gnourl.Path),
		Remote:    h.Static.RemoteHelp,
		Doc:       pkgDoc,
		Domain:    h.Static.Domain,
		Origin:    gnourl.Origin,
		Community: h.showRealmNotice(gnourl),
		TxResult:  h.TxResult != nil,
	}

	// Each function's card is charged to the page, its doc comment once and
	// its line in the table of contents with it: the list stops at the first
	// card past what is left.
	data.Functions = make([]components.HelpFunction, 0, len(fsigs))
	for _, fn := range fsigs {
		docComp, docLen := renderDoc(fn.Doc)
		hf := components.HelpFunction{JSONFunc: fn, DocComponent: docComp}
		var tocItem, card bytes.Buffer
		err := components.RenderHelpTocItem(&tocItem, hf)
		fits := err == nil
		if fits {
			fits, err = renderPart(docs, &card, docLen, tocItem.Len(), func(w io.Writer) error {
				return components.RenderHelpCard(w, data, hf)
			})
		}
		if err != nil {
			h.Logger.Error("unable to render help card", "func", fn.Name, "error", err)
			return http.StatusInternalServerError, components.StatusErrorComponent("rendering error")
		}
		if !fits {
			truncated = true
			break
		}
		hf.Card = components.NewReaderComponent(&card)
		// The card holds the doc's HTML, so the drained doc buffer can go.
		hf.DocComponent = nil
		data.Functions = append(data.Functions, hf)
	}
	data.Truncated = truncated

	return http.StatusOK, components.HelpView(data)
}

// renderReadme renders the README.md file and returns the component, the raw
// content and the size of its HTML.
func (h *HTTPHandler) renderReadme(ctx context.Context, gnourl *weburl.GnoURL, pkgPath string, pr *pageRender) (components.Component, []byte, int) {
	file, _, err := h.Client.File(ctx, pkgPath, ReadmeFileName, 0)
	if err != nil {
		h.Logger.Warn("fetch README.md", "path", pkgPath, "error", err)
		return nil, nil, 0
	}

	rctx := h.renderContext(pr)
	rctx.File = ReadmeFileName
	var buf bytes.Buffer
	if _, err := h.Renderer.RenderRealm(&buf, gnourl, file, rctx); err != nil {
		h.Logger.Error("render README.md", "error", err)
		return nil, nil, 0
	}
	return components.NewReaderComponent(&buf), file, buf.Len()
}

func (h *HTTPHandler) GetSourceView(ctx context.Context, gnourl *weburl.GnoURL, pr *pageRender) (int, *components.View) {
	pkgPath := gnourl.Path
	height := gnourl.Height()

	files, err := h.Client.ListFiles(ctx, pkgPath, height)
	if err != nil {
		// This one returns the error view directly rather than funnelling
		// through GetPathsListView, so it needs its own check.
		if errors.Is(err, ErrClientPackageNotFound) {
			if view := h.pendingApprovalView(ctx, gnourl); view != nil {
				return http.StatusNotFound, view
			}
		}
		h.Logger.Warn("unable to list sources file", "path", gnourl.Path, "error", err)
		return GetClientErrorStatusView(gnourl, err, height)
	}

	if len(files) == 0 {
		h.Logger.Debug("no files available", "path", gnourl.Path)
		return http.StatusOK, components.StatusErrorComponent("no files available")
	}

	// GetSourceView is only reached with an explicit file (see GetPackageView):
	// a no-file $source routes to the overview, which owns the file-preference
	// landing behaviour. Resolve the file from the path (preferred) or ?file=.
	fileName := gnourl.WebQuery.Get("file")
	if gnourl.IsFile() {
		fileName = gnourl.File
	}

	// Standard file rendering
	var (
		fileSource components.Component
		fileLines  int
		sizeKB     float64
	)

	// Check whether the file is a markdown file
	switch fileName {
	case ReadmeFileName:
		// Try to render README.md with markdown processing
		readmeComp, raw, _ := h.renderReadme(ctx, gnourl, pkgPath, pr)
		if readmeComp != nil && raw != nil {
			fileSource = readmeComp
			fileLines = bytes.Count(raw, []byte("\n")) + 1
			sizeKB = float64(len(raw)) / 1024.0
			break
		}
		// Fall through to default case if markdown rendering fails
		fallthrough

	default:
		// Fetch raw source file
		file, meta, err := h.Client.File(ctx, pkgPath, fileName, 0)
		if err != nil {
			h.Logger.Warn("unable to get source file", "file", fileName, "error", err)
			return GetClientErrorStatusView(gnourl, err, 0)
		}

		var buff bytes.Buffer
		if err := h.Renderer.RenderSource(&buff, path.Join(pkgPath, fileName), file); err != nil {
			h.Logger.Error("unable to render source file", "file", fileName, "error", err)
			return http.StatusInternalServerError, components.StatusErrorComponent("rendering error")
		}

		fileSource = components.NewReaderComponent(&buff)
		sizeKB = meta.SizeKB
		fileLines = meta.Lines
	}

	fileSizeStr := fmt.Sprintf("%.2f Kb", sizeKB)

	var fileEdit string
	if playground.InCopy(fileName) {
		fileEdit = playground.CopyURL(gnourl.Path, fileName)
	}

	return http.StatusOK, components.SourceView(components.SourceData{
		PkgPath:      gnourl.Path,
		Files:        files,
		FileName:     fileName,
		FileCounter:  len(files),
		FileLines:    fileLines,
		FileSize:     fileSizeStr,
		FileDownload: gnourl.Path + "$download&file=" + fileName,
		FileEdit:     fileEdit,
		FileSource:   fileSource,
	})
}

func (h *HTTPHandler) GetPathsListView(ctx context.Context, gnourl *weburl.GnoURL, indexData *components.IndexData) (int, *components.View) {
	paths, truncated := h.listPaths(ctx, gnourl)
	return h.renderListing(ctx, gnourl, indexData, paths, truncated, nil)
}

// GetDirectoryView renders the files of a package: the Content tab of a pure
// package or of a realm without Render. A realm with Render already has a
// Content tab, so its trailing-slash address is sent to the files of its
// overview. A path with no package lists the paths under it.
func (h *HTTPHandler) GetDirectoryView(ctx context.Context, gnourl *weburl.GnoURL, indexData *components.IndexData, pr *pageRender) (int, *components.View) {
	pkgPath := strings.TrimSuffix(gnourl.Path, "/")
	height := gnourl.Height()

	files, err := h.Client.ListFiles(ctx, pkgPath, height)
	if err != nil {
		if !errors.Is(err, ErrClientPackageNotFound) {
			h.Logger.Error("unable to list sources file", "path", pkgPath, "error", err)
			return GetClientErrorStatusView(gnourl, err, height)
		}
		pr.listing = true
		return h.GetPathsListView(ctx, gnourl, indexData)
	}

	if len(files) == 0 {
		h.Logger.Debug("no files available", "path", pkgPath)
		return http.StatusOK, components.StatusErrorComponent("no files available")
	}

	// Asked once a package is known to live here, so a listing costs no doc
	// read; the README is read beside it, as the file list names one.
	var (
		jdoc   *doc.JSONDocumentation
		readme components.Component
		g      errgroup.Group
	)
	g.Go(func() error {
		jdoc = h.docOrNil(ctx, pkgPath, height)
		return nil
	})
	if slices.Contains(files, ReadmeFileName) {
		g.Go(func() error {
			// A render panic leaves the page without its README: net/http's
			// recovery does not reach this goroutine.
			defer func() {
				if p := recover(); p != nil {
					h.Logger.Error("render README.md", "path", pkgPath, "panic", p)
				}
			}()

			readme, _, _ = h.renderReadme(ctx, gnourl, pkgPath, pr)
			return nil
		})
	}
	g.Wait()

	if gnourl.IsRealm() && gnourl.IsDir() && components.DeclaresRender(jdoc) {
		// Only the height carries over: the realm's query is its Render's.
		to := weburl.GnoURL{Path: pkgPath, WebQuery: url.Values{"source": {""}}}
		pr.redirect = to.WithHeight(height).EncodeWebURL() + "#files"
		return http.StatusFound, components.RedirectView(components.RedirectData{To: pr.redirect})
	}

	if gnourl.IsPure() {
		indexData.Mode = components.ViewModePackage
	}

	return http.StatusOK, components.DirectoryView(pkgPath, files, jdoc, indexData.Mode, readme)
}

// rendererSnippetHighlighter adapts HTMLRenderer to SnippetHighlighter —
// wraps chroma-backed RenderSource into a template.HTML producer.
type rendererSnippetHighlighter struct {
	renderer Renderer
}

func (h *rendererSnippetHighlighter) Render(fileName string, source []byte) (template.HTML, error) {
	var buf bytes.Buffer
	if err := h.renderer.RenderSource(&buf, fileName, source); err != nil {
		return "", err
	}
	return template.HTML(buf.String()), nil //nolint:gosec
}

// ServeSourceDownload handles downloading a source file as plain text.
func (h *HTTPHandler) ServeSourceDownload(ctx context.Context, gnourl *weburl.GnoURL, w http.ResponseWriter, r *http.Request) {
	pkgPath := gnourl.Path

	var fileName string
	if gnourl.IsFile() { // check path file from path first
		fileName = gnourl.File
	} else if file := gnourl.WebQuery.Get("file"); file != "" {
		fileName = file
	}

	if fileName == "" {
		h.servePackageText(ctx, gnourl, w)
		return
	}

	// Get source file
	source, _, err := h.Client.File(ctx, pkgPath, fileName, 0)
	if err != nil {
		status, msg := clientErrorMessage(err, 0)
		if status == http.StatusNotFound {
			h.Logger.Warn("unable to get source file", "file", fileName, "error", err)
		} else {
			h.Logger.Error("unable to get source file", "file", fileName, "error", err)
		}
		http.Error(w, msg, status)
		return
	}

	// Send raw file as attachment for download (without HTML formating)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", fileName))
	w.WriteHeader(http.StatusOK)
	w.Write(source) // write raw file
}

// readWhitelistedCookie returns the cookie's value when it matches one
// of `allowed`; otherwise the empty string. Defends downstream code
// against arbitrary cookie payloads.
func readWhitelistedCookie(r *http.Request, name string, allowed ...string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	if slices.Contains(allowed, c.Value) {
		return c.Value
	}
	return ""
}

// requestOrigin returns scheme+host. X-Forwarded-Host is honored only from a
// trusted proxy: the origin reaches shareable links and AI prompts, and a
// cache in front of gnoweb does not key on that header. X-Forwarded-Proto
// is always honored: at worst a spoofed one downgrades links to http on the
// same host, while gating it would give every TLS-terminated deployment
// without -trusted-proxies http links.
// Empty when no host is known; callers fall back to path-relative URLs.
func requestOrigin(r *http.Request, trusted []*net.IPNet) string {
	host := r.Host
	if forwarded := r.Header.Get("X-Forwarded-Host"); forwarded != "" && state.FromTrustedProxy(r, trusted) {
		first, _, _ := strings.Cut(forwarded, ",")
		if h := strings.TrimSpace(first); h != "" {
			host = h
		}
	}
	if host == "" {
		return ""
	}

	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if proto := r.Header.Get("X-Forwarded-Proto"); proto == "http" || proto == "https" {
		scheme = proto
	}

	return scheme + "://" + host
}

// ownsSearchURL reports whether feature/omnisearch owns these webargs.
//
// `search` alone is not enough: feature/state owns `$state&search=`, which
// carries both keys. Stating it as a rule keeps the two disjoint by
// definition rather than by the order their dispatch blocks sit in.
func ownsSearchURL(wq url.Values) bool {
	return wq.Has("search") && !wq.Has("state")
}

// isFeatureJSONRequest reports whether u addresses a JSON-serving feature
// (`$state&json` or `$search&json`), parsed straight from the raw URL so it
// works even when weburl.ParseFromURL fails.
// The webargs segment lives after `$` in the path; gnoweb's JSON state API
// is keyed on the `state` + `json` web flags being present there.
func isFeatureJSONRequest(u *url.URL) bool {
	_, webargs, found := strings.Cut(u.EscapedPath(), "$")
	if !found {
		return false
	}
	q, err := url.ParseQuery(webargs)
	if err != nil {
		return false
	}
	return q.Has("json") && (q.Has("state") || q.Has("search"))
}

// writeJSONErrorResponse emits the `{"error":"…"}` envelope used by the
// state JSON API, mirroring feature/state.writeJSONError so a JSON client
// always gets a JSON body even on the gnoweb-side parse-failure path.
func writeJSONErrorResponse(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	body, _ := json.Marshal(v)
	_, _ = w.Write(body)
}

// clientErrorMessage classifies a client error into (status, friendly msg).
// height > 0 short-circuits non-NotFound errors to "block height N is not
// available" — the chain rejects out-of-range heights with a generic RPC
// error that would otherwise surface as a confusing 500, while the height
// is the actual cause and the user controls it via the URL. NotFound wins
// regardless of height (a wrong path is wrong at any block).
func clientErrorMessage(err error, height int64) (int, string) {
	if err == nil {
		return http.StatusOK, ""
	}
	if errors.Is(err, ErrClientPackageNotFound) || errors.Is(err, ErrClientFileNotFound) || errors.Is(err, ErrClientObjectNotFound) {
		return http.StatusNotFound, err.Error()
	}
	if height > 0 {
		return http.StatusBadRequest, fmt.Sprintf("block height %d is not available", height)
	}
	switch {
	case errors.Is(err, ErrClientTimeout):
		return http.StatusRequestTimeout, err.Error()
	case errors.Is(err, ErrClientBadRequest):
		return http.StatusBadRequest, "bad request"
	case errors.Is(err, ErrClientResponseTooLarge):
		return http.StatusBadGateway, "upstream response too large"
	default:
		// ErrClientResponse + unknown errors. Hide internals.
		return http.StatusInternalServerError, "internal error"
	}
}

// GetClientErrorStatusView wraps clientErrorMessage into a renderable View.
// `height` is the optional ?height=N pin from the URL — pass 0 when the
// caller does not propagate it to the chain query.
// pendingApprovalView returns the "not yet enabled" view when the path holds a
// package awaiting an approver, and nil otherwise.
//
// A parked package is invisible to every query that reads the live key space,
// so callers reach this having already concluded "not found". Under the "inert"
// policy that conclusion is wrong for a package its creator has paid to submit,
// and vm/qpkgmeta_json is the only query that can tell the two apart.
//
// A failed lookup falls back to the not-found view rather than surfacing an
// error: an older node has no such query, and a page that renders is better
// than one that breaks because a nicety is unavailable.
func (h *HTTPHandler) pendingApprovalView(ctx context.Context, gnourl *weburl.GnoURL) *components.View {
	// Trim as GetDirectoryView does: the directory view arrives with the
	// trailing slash still on, and a package path never carries one.
	meta, err := h.Client.PackageMeta(ctx, strings.TrimSuffix(gnourl.Path, "/"))
	if err != nil {
		h.Logger.Debug("package meta unavailable", "path", gnourl.Path, "error", err)
		return nil
	}
	if meta.Status != vm.PackageStatusInert {
		return nil
	}
	return components.StatusPendingApprovalComponent(meta.Reason)
}

func GetClientErrorStatusView(_ *weburl.GnoURL, err error, height int64) (int, *components.View) {
	status, msg := clientErrorMessage(err, height)
	if msg == "" {
		return status, nil
	}
	return status, components.StatusErrorComponent(msg)
}

// titleWithDomain puts the domain last, where a tab strip and a search result
// both cut, unless the title already names it.
func (h *HTTPHandler) titleWithDomain(page string) string {
	switch {
	case page == "":
		return h.Static.Domain
	case h.Static.Domain == "", strings.Contains(strings.ToLower(page), strings.ToLower(h.Static.Domain)):
		return page
	default:
		return page + " - " + h.Static.Domain
	}
}

// canonicalURL addresses the page under the configured domain, through the
// encoder gnoweb's own links use, so the canonical matches the URL a crawler
// followed. The request host is deliberately unused: X-Forwarded-Host is
// caller-supplied, so a canonical built from it sends crawlers wherever the
// caller asked. The query is dropped: anyone can append one to any page, and
// keeping it would publish one page under as many URLs as there are queries.
//
// An indexed page carries no $ key but source and file (see robots), and
// they are written in the order gnoweb's own links use: $source&file=<name>.
func (h *HTTPHandler) canonicalURL(gnourl *weburl.GnoURL) string {
	if h.Static.CanonicalOrigin == "" {
		return ""
	}
	u := *gnourl
	// Args reach only a realm's Render. A source view, a file, a directory,
	// a user page and a pure package show the same bytes whatever args a
	// link adds, and a package lists the same files with or without a
	// trailing slash. An operator's alias key, as /news:latest, keeps its
	// args: they are part of the key.
	if gnourl.WebQuery.Has("source") || u.IsFile() || u.IsDir() || u.IsUser() || u.IsPure() {
		u.Args = ""
	}
	if pkg, ok := packagePath(&u); ok && u.IsPure() {
		u.Path = "/p/" + pkg
	}
	// An alias's target, asked for by its own path, is the alias's page:
	// /r/gnoland/home is /, so both name /. It is looked up once args are
	// dropped, so /u/docs:x names /docs as /u/docs does.
	if alias, ok := h.policy.aliasFor(&u); ok {
		return h.Static.CanonicalOrigin + alias
	}
	// A file is its source view: /r/x/a.gno is /r/x$source&file=a.gno.
	var file string
	if gnourl.WebQuery.Has("source") {
		file = gnourl.WebQuery.Get("file")
	}
	if u.IsFile() && isPackageURL(&u) {
		file, u.File = u.File, ""
	}
	u.Query, u.WebQuery = nil, nil
	canonical := h.Static.CanonicalOrigin + u.EncodeWebURL()
	if gnourl.WebQuery.Has("source") || file != "" {
		canonical += "$source"
		if file != "" {
			canonical += "&file=" + url.QueryEscape(file)
		}
	}
	return canonical
}

// errorDescription is the summary of every error page: it says nothing of
// the URL, which whoever wrote the link chose.
const errorDescription = "This page is not available."

// setHead settles the <head> once the body is rendered and its status known,
// and is its only writer. An error page gets a fixed title and summary, and
// no canonical, og:url or card: the head is built from the URL, and a
// mistyped one must not publish itself or its words. Otherwise the
// document's lead reaches the head only if mayRepeat allows, and the title
// comes from the path alone: arguments and query are typed by whoever wrote
// the link, on any realm, trusted or not.
func (h *HTTPHandler) setHead(w http.ResponseWriter, head *components.HeadData, sp *servedPage, status int) {
	// A listing is classified as the directory it lists, as /r/nym/ is: a
	// package at /r/nym is a page of its own, the listing there is not.
	if sp.render.listing {
		dir := *sp.target
		dir.Path = strings.TrimSuffix(dir.Path, "/") + "/"
		sp.robots = h.policy.robots(sp.kind, &dir)
	}
	r := finalRobots(w, sp, status)
	head.Robots = r.String()
	if status != http.StatusOK {
		head.Title = h.titleWithDomain(errorTitle(status))
		head.Description = errorDescription
		return
	}

	lead := sp.render.lead
	if !lead.fixed && !sp.kind.mayRepeat(sp.url) {
		lead = pageLead{}
	}
	if lead.title == "" {
		lead.title = pathTitle(sp.url, h.Static.Domain)
	}
	head.Title = h.titleWithDomain(lead.title)
	card := sp.kind.card(sp.target, h.Static.Domain)
	head.Description = cmp.Or(lead.description, card.description)
	head.SiteName = h.Static.Domain

	// A page kept out of the index names no canonical, but keeps its card:
	// link previews ignore robots, and an empty card looks broken.
	// No Render ran, so the args showed nothing: the page is the bare path.
	// An alias key keeps its args, which are the operator's.
	named := sp.url
	if sp.render.argsIgnored && sp.url == sp.target {
		u := *sp.url
		u.Args = ""
		named = &u
	}
	canonical := h.canonicalURL(named)
	head.URL = canonical
	if r == indexFollow {
		head.Canonical = canonical
	}
	// A crawler fetches og:image as given, with no page to resolve it
	// against, so it needs the same declared origin as the canonical.
	// The version makes a preview cache fetch a redrawn card.
	if h.Static.CanonicalOrigin != "" {
		head.Image = h.Static.CanonicalOrigin + path.Join("/", h.Static.AssetsPath, card.image)
		if h.Static.AssetsVersion != "" {
			head.Image += "?v=" + url.QueryEscape(h.Static.AssetsVersion)
		}
		head.ImageAlt = card.imageAlt
	}
}

// errorTitle names an error page by its status alone.
func errorTitle(status int) string {
	switch status {
	case http.StatusNotFound:
		return "Page not found"
	case http.StatusBadRequest:
		return "Invalid path"
	default:
		return http.StatusText(status)
	}
}

// setHeaderForRealm seeds IndexData.HeaderData from the parsed realm URL.
// Shared by the state-page wire-in and the generic prepareIndexBodyView path
// so the global header (breadcrumb + Content/State/Source/Actions tabs)
// always renders against the same realm, realm notice included. Mode must be set on indexData
// before calling.
func (h *HTTPHandler) setHeaderForRealm(indexData *components.IndexData, gnourl *weburl.GnoURL) {
	indexData.HeaderData = components.HeaderData{
		Breadcrumb: generateBreadcrumbPaths(gnourl, h.Static.Domain),
		RealmURL:   *gnourl,
		ChainId:    h.Static.ChainId,
		Remote:     h.Static.RemoteHelp,
		Mode:       indexData.Mode,
		Origin:     gnourl.Origin,
	}
	if h.Store != nil {
		indexData.HeaderData.StoreURL = h.Store.RealmPath()
	}
	// A copy shows its package's tabs, and the notice that package's own
	// pages show: the code is a community package's all the same.
	noticed := gnourl
	if gnourl.IsPlayground() {
		if u := playground.ParseFrom(h.Static.Domain, gnourl.Query.Get("from")); u != nil {
			indexData.HeaderData.CopyOf = u
			noticed = u
		}
	}
	if h.showRealmNotice(noticed) {
		indexData.HeaderData.Notice = h.Static.RealmNotice
	}
}

// settleHeader sets what only the page's outcome tells. PackagePath names the
// package a page shows, and an error page's header stops vouching for the
// request. The Ask AI menu is dropped, as its prompts would send the assistant
// to views that do not exist: the menu is built from HeaderData.Origin at
// render time, and nothing else in the header reads it. The file web-query
// value is dropped too, so a name the package does not hold is not echoed
// back through the Source tab, which otherwise carries the open file, and so
// are a playground copy's tabs, for a package that could not be copied.
func settleHeader(indexData *components.IndexData, status int) {
	if status == http.StatusOK {
		// Only the page's status and mode tell a package from a listing or a
		// 404 at the same URL, and an alias keeps its search chain-wide.
		u := &indexData.HeaderData.RealmURL
		if indexData.Mode != components.ViewModeExplorer && indexData.SearchBase == "" && (u.IsRealm() || u.IsPure()) {
			indexData.HeaderData.PackagePath = u.Path
		}
		return
	}
	indexData.HeaderData.Origin = ""
	indexData.HeaderData.CopyOf = nil
	indexData.HeaderData.Error = true
	if u := &indexData.HeaderData.RealmURL; u.WebQuery.Has("file") {
		// Clone: the map is shared with the request's GnoURL.
		u.WebQuery = maps.Clone(u.WebQuery)
		u.WebQuery.Del("file")
	}
}

// MaxHeaderBytes caps a request's line and headers, to which net/http adds
// 4 KiB; gnoweb and gnodev serve with it. Each breadcrumb link repeats the URL
// before it, so a URL of L bytes writes up to 16 copies of it: 64 KiB made a
// 5.4 MB breadcrumb. 16 KiB still holds the longest playground share link,
// 8,000 characters. It does not bound a request body.
const MaxHeaderBytes = 16 << 10

// maxBreadcrumbParts bounds the links in each breadcrumb row. Every link
// carries the segments before it, so the row grows with the square of its
// segment count; the last link holds whatever is left.
const maxBreadcrumbParts = 16

func generateBreadcrumbPaths(url *weburl.GnoURL, domain string) components.BreadcrumbData {
	// The playground shows the package it was opened from (?from=), or its
	// own path and shared code, then its pill. The z compression flag
	// means nothing to a reader: it is no field, but goes along with the
	// code when the breadcrumb is submitted, which would otherwise reopen
	// the compressed bytes as text.
	if url.IsPlayground() {
		// "_" has no page of its own: both segments lead to the playground.
		data := components.BreadcrumbData{Parts: []components.BreadcrumbPart{
			{Name: "_", URL: "/_/play"},
			{Name: "play", URL: "/_/play"},
		}, Queries: breadcrumbQueries(url.Query, "code")}
		if url.Query.Has("code") && url.Query.Has("z") {
			data.Hidden = []components.QueryParam{{Key: "z"}}
		}
		if from := playground.ParseFrom(domain, url.Query.Get("from")); from != nil {
			data = generateBreadcrumbPaths(from, domain)
		}
		data.View = components.BreadcrumbPart{Name: "playground", URL: "/_/play"}
		return data
	}

	// One linked part per path segment, up to maxBreadcrumbParts; the first one ("r", "p", "u") links to
	// its listing, hence the trailing slash.
	var data components.BreadcrumbData
	split := strings.Split(url.Path, "/")
	for i, name := range split {
		if name == "" {
			continue
		}

		end := i + 1
		if len(data.Parts) == maxBreadcrumbParts-1 {
			end = len(split)
			name = strings.TrimRight(strings.Join(split[i:end], "/"), "/")
		}
		u := strings.TrimRight(strings.Join(split[:end], "/"), "/")
		if len(data.Parts) == 0 {
			u += "/"
		}
		data.Parts = append(data.Parts, components.BreadcrumbPart{Name: name, URL: u})
		if end == len(split) {
			break
		}
	}

	if url.IsRealm() || url.IsPure() {
		data.Namespace = url.Namespace()
	}

	// Add args
	if url.Args != "" {
		argSplit := strings.Split(url.Args, "/")
		nonEmptyArgs := slices.DeleteFunc(argSplit, func(a string) bool {
			return a == ""
		})

		for i := range min(len(nonEmptyArgs), maxBreadcrumbParts) {
			end := i + 1
			if i == maxBreadcrumbParts-1 {
				end = len(nonEmptyArgs)
			}
			data.ArgParts = append(data.ArgParts, components.BreadcrumbPart{
				Name: strings.Join(nonEmptyArgs[i:end], "/"),
				URL:  url.Path + ":" + strings.Join(nonEmptyArgs[:end], "/"),
			})
		}
	}

	data.Queries = breadcrumbQueries(url.Query)

	return data
}

// breadcrumbQueries lists the query's parameters in key order, so the
// breadcrumb reads the same on every load; with keys, only those.
func breadcrumbQueries(query url.Values, keys ...string) []components.QueryParam {
	if len(keys) == 0 {
		keys = slices.Sorted(maps.Keys(query))
	}
	var params []components.QueryParam
	for _, key := range keys {
		for _, v := range query[key] {
			params = append(params, components.QueryParam{Key: key, Value: v})
		}
	}
	return params
}

var _ playground.ClientAdapter = (*playgroundClientAdapter)(nil)

// playgroundClientAdapter adapts ClientAdapter for the playground feature,
// which cannot import gnoweb (cycle).
type playgroundClientAdapter struct {
	client ClientAdapter
}

// Eval keeps the chain's answer about the expression and hides why the node
// could not be reached: pages answer the same errors with a generic message.
func (a *playgroundClientAdapter) Eval(ctx context.Context, pkgPath, expr string) ([]byte, error) {
	res, err := a.client.PublicEval(ctx, pkgPath, expr)
	switch {
	case err == nil:
		return res, nil
	case errors.Is(err, ErrClientTimeout), errors.Is(err, context.DeadlineExceeded):
		return nil, fmt.Errorf("%w: %w", playground.ErrEvalTimeout, err)
	case errors.Is(err, ErrClientBadRequest), errors.Is(err, context.Canceled):
		return nil, fmt.Errorf("%w: %w", playground.ErrEvalUnavailable, err)
	case errors.Is(err, ErrClientResponse):
		// The reader sees the node's own words, as gnokey prints them,
		// without gnoweb's internal prefix.
		return nil, errors.New(strings.TrimPrefix(err.Error(), ErrClientResponse.Error()+": "))
	default:
		return nil, err
	}
}

var _ playground.PackageFetcher = playgroundPackages{}

// playgroundPackages hands a playground copy the files it opens, its errors
// turned into the playground's.
type playgroundPackages struct{ h *HTTPHandler }

func (p playgroundPackages) PackageFiles(ctx context.Context, pkgPath string) ([]playground.File, error) {
	files, err := p.h.packageFiles(ctx, pkgPath, copyRead)
	switch {
	case err == nil:
	case errors.Is(err, ErrClientPackageNotFound):
		return nil, fmt.Errorf("%w: %w", playground.ErrPackageNotFound, err)
	case errors.Is(err, errPackageTooLarge):
		return nil, fmt.Errorf("%w: %w", playground.ErrPackageTooLarge, err)
	case errors.Is(err, ErrClientTimeout), errors.Is(err, context.DeadlineExceeded):
		return nil, fmt.Errorf("%w: %w", playground.ErrPackageTimeout, err)
	default:
		return nil, err
	}
	out := make([]playground.File, len(files))
	for i, f := range files {
		out[i] = playground.File{Name: f.name, Content: string(f.source)}
	}
	return out, nil
}

// subpackageCardsWait caps how long an overview waits for its Directories
// cards, below a listing's own wait: they are not what the page is for.
const subpackageCardsWait = 500 * time.Millisecond

// defaultOverviewRenderBudget bounds the time an overview spends rendering its
// symbols' signatures and doc comments, after the README, all of them together:
// go/doc copies a promoted method's doc onto every embedding type.
const defaultOverviewRenderBudget = time.Second

// GetOverviewView renders the package overview landing page at /r/<pkg>$source.
// It fans out ListFiles, Doc, README and ListPaths in parallel, then builds
// a pure OverviewData that the template renders.
func (h *HTTPHandler) GetOverviewView(ctx context.Context, gnourl *weburl.GnoURL, pr *pageRender) (int, *components.View) {
	pkgPath := gnourl.Path
	height := gnourl.Height()

	var (
		files       []string
		sources     map[string][]byte
		jdoc        *doc.JSONDocumentation
		readme      components.Component
		subpackages []components.PackageCard
	)
	var readmeLen int

	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() (err error) {
		if files, err = h.Client.ListFiles(gctx, pkgPath, height); err != nil {
			return err
		}
		// Fetch gnomod.toml + LICENSE as soon as the file list is known so they
		// download in parallel with the Doc/README/paths queries below.
		sources = h.fetchMetaFiles(gctx, pkgPath, files, height)
		return nil
	})
	g.Go(func() error {
		jdoc = h.docOrNil(gctx, pkgPath, height)
		return nil
	})
	g.Go(func() error {
		// A missing or unrenderable README must not fail the whole overview;
		// the error is intentionally dropped so the page degrades to no README.
		// A render panic too: net/http's recovery does not reach this goroutine.
		defer func() {
			if p := recover(); p != nil {
				h.Logger.Error("render README.md", "path", pkgPath, "panic", p)
			}
		}()

		readme, _, readmeLen = h.renderReadme(gctx, gnourl, pkgPath, pr)
		return nil
	})
	g.Go(func() error {
		prefix := path.Join(h.Static.Domain, pkgPath) + "/"
		// Match GetPathsListView's cap so a package with many descendants
		// doesn't silently drop direct children from the Subpackages section.
		paths, err := h.Client.ListPaths(gctx, prefix, maxListedPaths)
		if err != nil {
			return nil
		}
		// Store returns domain-qualified paths (e.g. "gno.land/r/demo/foo/bar");
		// cards work on domain-relative ones.
		rel := make([]string, len(paths))
		for i, p := range paths {
			rel[i] = strings.TrimPrefix(p, h.Static.Domain)
		}
		// The cards sit at the bottom of the page: they get a short wait, and
		// one not ready by then fills in for the next reader.
		cctx, cancel := context.WithTimeout(gctx, subpackageCardsWait)
		defer cancel()
		subpackages = h.ChainMap.Cards(cctx, components.ChildPackages(pkgPath, rel))
		return nil
	})

	if err := g.Wait(); err != nil {
		if errors.Is(err, ErrClientPackageNotFound) {
			if view := h.pendingApprovalView(ctx, gnourl); view != nil {
				return http.StatusNotFound, view
			}
		}
		return GetClientErrorStatusView(gnourl, err, height)
	}

	in := components.OverviewInput{
		URL:         gnourl,
		Files:       files,
		Doc:         jdoc,
		Sources:     sources,
		Readme:      readme,
		Domain:      h.Static.Domain,
		DocRenderer: newPageDocRenderer(h.Renderer, pkgPath, readmeLen, time.Now().Add(cmp.Or(h.overviewRenderBudget, defaultOverviewRenderBudget))),
		DepsURL:     h.ChainMap.DepsURL(pkgPath),
		Subpackages: subpackages,
	}
	data := components.BuildOverview(in)
	return http.StatusOK, components.OverviewView(data)
}

// docOrNil reads the package's doc, or nil when it cannot be read: a page
// then lists the files without what they declare, and says so. A request
// already given up is no failure worth a log line.
func (h *HTTPHandler) docOrNil(ctx context.Context, pkgPath string, height int64) *doc.JSONDocumentation {
	jdoc, err := h.Client.Doc(ctx, pkgPath, height)
	if err != nil {
		if ctx.Err() == nil {
			h.Logger.Warn("qdoc failed, symbols left out", "path", pkgPath, "error", err)
		}
		return nil
	}
	return jdoc
}

// fetchMetaFiles downloads gnomod.toml and any LICENSE file for the package.
// deriveInfo needs gnomod.toml; deriveLicense needs the LICENSE body to
// identify the license kind. Imports are supplied by vm/qdoc, so no .gno
// source is fetched here. Per-file errors are silent (best-effort).
func (h *HTTPHandler) fetchMetaFiles(ctx context.Context, pkgPath string, files []string, height int64) map[string][]byte {
	targets := filterMetaFiles(files)
	if len(targets) == 0 {
		return nil
	}

	var mu sync.Mutex
	results := make(map[string][]byte, len(targets))

	var wg sync.WaitGroup
	for _, f := range targets {
		wg.Add(1)
		go func(file string) {
			defer wg.Done()
			content, _, err := h.Client.File(ctx, pkgPath, file, height)
			if err != nil {
				return
			}
			mu.Lock()
			results[file] = content
			mu.Unlock()
		}(f)
	}
	wg.Wait()
	return results
}

// filterMetaFiles returns the metadata files the overview fetches: gnomod.toml
// and any LICENSE file.
func filterMetaFiles(files []string) []string {
	out := make([]string, 0, 2)
	for _, f := range files {
		if f == "gnomod.toml" || components.ClassifyFile(f).IsLicense {
			out = append(out, f)
		}
	}
	return out
}

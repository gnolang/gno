package markdown

import (
	"github.com/gnolang/gno/gno.land/pkg/gnoweb/components"
	"github.com/gnolang/gno/gno.land/pkg/gnoweb/weburl"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/yuin/goldmark/parser"
)

var (
	gUrlContextKey           = parser.NewContextKey()
	gChainIdContextKey       = parser.NewContextKey()
	gRemoteContextKey        = parser.NewContextKey()
	gGasContextKey           = parser.NewContextKey()
	gDomainContextKey        = parser.NewContextKey()
	gIPFSGatewayContextKey   = parser.NewContextKey()
	gForeignOriginContextKey = parser.NewContextKey()
	gLinkPolicyContextKey    = parser.NewContextKey()
)

type GnoContext struct {
	GnoURL  *weburl.GnoURL
	ChainId string
	Remote  string
	// Gas prices the command calling fn in pkgPath; it is called only by a
	// page that shows one. nil prices it at components.FallbackGasPrice.
	Gas    func(pkgPath, fn string) components.TxGas
	Domain string
	// IPFSGateway is the gateway origin (e.g. "https://ipfs.filebase.io")
	// that ipfs:// URLs and URLs on the gateways in ipfsRewrittenGateways are
	// rewritten to. Empty disables the rewrite.
	IPFSGateway string
	// Links says which links search engines may follow; see LinkPolicy.
	Links LinkPolicy
}

// NewGnoParserContext creates a new parser context with GnoURL
func NewGnoParserContext(mdctx GnoContext) parser.Context {
	ctx := parser.NewContext(parser.WithIDs(newLinearIDs()))
	ctx.Set(gUrlContextKey, mdctx.GnoURL)
	ctx.Set(gChainIdContextKey, mdctx.ChainId)
	ctx.Set(gRemoteContextKey, mdctx.Remote)
	ctx.Set(gGasContextKey, mdctx.Gas)
	ctx.Set(gDomainContextKey, mdctx.Domain)
	ctx.Set(gIPFSGatewayContextKey, mdctx.IPFSGateway)
	ctx.Set(gLinkPolicyContextKey, mdctx.Links)
	return WithReferenceBudget(ctx)
}

// MaxReferenceBytesPerConvert caps the destination and title bytes that
// resolved reference links carry in one Convert. Under gnoweb's 1 MiB input
// cap, only a definition used more than once can reach it; past it,
// `[text][label]` stays plain text.
const MaxReferenceBytesPerConvert = 1 << 20

type referenceBudget struct {
	left int
}

// referenceBudgetKey holds the *referenceBudget shared by every parser
// context of one Convert call.
var referenceBudgetKey = parser.NewContextKey()

// getReferenceBudget returns the reference budget of pc, creating it on
// first use.
func getReferenceBudget(pc parser.Context) *referenceBudget {
	b, _ := pc.Get(referenceBudgetKey).(*referenceBudget)
	if b == nil {
		b = &referenceBudget{left: MaxReferenceBytesPerConvert}
		pc.Set(referenceBudgetKey, b)
	}
	return b
}

// referenceBudgetContext resolves link references against the budget of
// its context.
type referenceBudgetContext struct {
	parser.Context
}

// WithReferenceBudget returns pc with every reference lookup charged to
// MaxReferenceBytesPerConvert.
func WithReferenceBudget(pc parser.Context) parser.Context {
	return referenceBudgetContext{pc}
}

func (c referenceBudgetContext) Reference(label string) (parser.Reference, bool) {
	ref, ok := c.Context.Reference(label)
	if !ok {
		return nil, false
	}
	b := getReferenceBudget(c.Context)
	n := len(ref.Destination()) + len(ref.Title())
	if n > b.left {
		return nil, false
	}
	b.left -= n
	return ref, true
}

// getGnoContext reconstructs the GnoContext set by NewGnoParserContext.
// Used to carry the render context across the <gno-foreign> inner-
// instance boundary so links/extensions inside a sandbox get the same
// (URL-aware, dangerous-URL-guarded) treatment as top-level content. Gas is
// left out: only forms read it, and a sandbox loads none.
func getGnoContext(ctx parser.Context) GnoContext {
	url, _ := getUrlFromContext(ctx)
	chainId, _ := getChainIdFromContext(ctx)
	remote, _ := getRemoteFromContext(ctx)
	domain, _ := getDomainFromContext(ctx)
	gateway, _ := getIPFSGatewayFromContext(ctx)
	return GnoContext{
		GnoURL: url, ChainId: chainId, Remote: remote, Domain: domain,
		IPFSGateway: gateway, Links: getLinkPolicyFromContext(ctx),
	}
}

// getUrlFromContext retrieves the GnoURL from the parser context
func getUrlFromContext(ctx parser.Context) (url *weburl.GnoURL, ok bool) {
	if url, ok = ctx.Get(gUrlContextKey).(*weburl.GnoURL); url == nil {
		return nil, false
	}

	return
}

// getChainIdFromContext retrieves the ChainId from the parser context
func getChainIdFromContext(ctx parser.Context) (chainId string, ok bool) {
	if chainId, ok = ctx.Get(gChainIdContextKey).(string); !ok {
		return "", false
	}
	return
}

// getRemoteFromContext retrieves the Remote from the parser context
func getRemoteFromContext(ctx parser.Context) (remote string, ok bool) {
	if remote, ok = ctx.Get(gRemoteContextKey).(string); !ok {
		return "", false
	}
	return
}

// getGasFromContext prices the command calling fn in pkgPath with the
// context's gas lookup, or at components.FallbackGasPrice when the context
// carries none.
func getGasFromContext(ctx parser.Context, pkgPath, fn string) components.TxGas {
	if gas, _ := ctx.Get(gGasContextKey).(func(string, string) components.TxGas); gas != nil {
		return gas(pkgPath, fn)
	}
	return components.NewTxGas(std.GasPrice{}, components.GasUse{})
}

// getDomainFromContext retrieves the Domain from the parser context
func getDomainFromContext(ctx parser.Context) (domain string, ok bool) {
	if domain, ok = ctx.Get(gDomainContextKey).(string); !ok {
		return "", false
	}
	return
}

// getIPFSGatewayFromContext retrieves the IPFSGateway from the parser context
func getIPFSGatewayFromContext(ctx parser.Context) (gateway string, ok bool) {
	if gateway, ok = ctx.Get(gIPFSGatewayContextKey).(string); !ok {
		return "", false
	}
	return
}

// getLinkPolicyFromContext retrieves the LinkPolicy from the parser context. A context
// that carries none gets the zero value, which follows no link.
func getLinkPolicyFromContext(ctx parser.Context) LinkPolicy {
	p, _ := ctx.Get(gLinkPolicyContextKey).(LinkPolicy)
	return p
}

// markForeignOrigin flags ctx as the parser context of a <gno-foreign>
// sandbox INNER instance. It is set only by the foreign renderer (see
// ext_foreign.go renderForeign), never by NewGnoParserContext — the
// public GnoContext carries no notion of trust, and a top-level page
// must never be treated as foreign.
//
// Links parsed under a flagged context render as untrusted user-
// generated content: rel="noopener nofollow ugc" and no first-party
// tx/internal trust icons (see linkTransformer.Transform and
// getLinkIcons), so sandboxed foreign markdown cannot wear the host
// realm's link chrome.
func markForeignOrigin(ctx parser.Context) {
	ctx.Set(gForeignOriginContextKey, true)
}

// isForeignOrigin reports whether ctx was flagged by markForeignOrigin.
func isForeignOrigin(ctx parser.Context) bool {
	v, _ := ctx.Get(gForeignOriginContextKey).(bool)
	return v
}

package store

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gnolang/gno/gno.land/pkg/sdk/vm/utils"
	gno "github.com/gnolang/gno/gnovm/pkg/gnolang"
	"github.com/gnolang/gno/tm2/pkg/amino"
)

const (
	// fetchTimeout bounds one realm query, independent of its caller.
	fetchTimeout = 4 * time.Second

	// maxPayload refuses an oversized answer before decoding it.
	maxPayload = 2 << 20

	// viewPkg prefixes the type of every struct the realm's reads return.
	viewPkg = "gno.land/p/gnoland/store/view/v1."
)

// The paged reads, by their name in the realm: a category, or a list the
// front page opens onto.
const (
	pagedCategory = "Category"
	pagedList     = "List"
)

var (
	errNotFound = errors.New("store: not found")
	errTooLarge = errors.New("store: response too large")
)

// The response types below are those of the realm's reads
// (gno.land/p/gnoland/store/view/v1), field for field in the same order:
// vm/qeval_json sends a struct's fields by position. Fields the realm adds
// after them are ignored; unexported fields are gnoweb's own.

// category is one of the realm's categories. Count is every visible app in
// it, the number its pages hold; Confirmed, those listed by their own realm
// or confirmed since, the number it is shown with. The realm files the
// others, claims no one has confirmed, after them.
type category struct {
	Key       string
	Label     string
	Count     int
	Confirmed int
}

// shelf is a section of the front page or the build lens, in the realm's
// order. The realm names it by its key and fills it; how it reads and what
// it asks of an app are gnoweb's (shelfDef).
type shelf struct {
	Key   string
	Slugs []string
	More  []listRef // the paged lists behind the shelf

	shelfDef // by Key, set by validShelves: no word of a shelf is the realm's
}

// shelfDef is what gnoweb says of a shelf, and the floors it shows it from.
// The realm's own floors are permanent for its path; these are a gnoweb
// release away from rising with the chain, like the thresholds of earned
// reputation (ADR-004 §2, §5).
type shelfDef struct {
	Title  string
	Note   string
	Empty  string // what a pinned shelf says when it holds no app
	Pinned bool   // always drawn, from its own head
	// ownHead draws a shelf from its own head like a pinned one, though
	// only when it is long enough: a ranking shows its true top, even of
	// apps shown above.
	ownHead bool
	// minRanked and minWeek are the ranked stars, in all and over the last
	// week, an app needs to be on the shelf.
	minRanked, minWeek int
}

// Launch floors, the realm's own: raising one needs no transaction.
const (
	topStars      = 3
	trendingStars = 2
)

// homeShelfDefs and buildShelfDefs are the shelves this gnoweb draws, by the
// realm's key. A shelf it does not know is left out.
var (
	homeShelfDefs = map[string]shelfDef{
		"new": {Title: "New", Pinned: true, Empty: "No new app yet. List yours from a registered namespace: it opens here."},
		"top": {
			Title: "Top", Note: "Ranked by stars from accounts with a registered name.", Pinned: true, minRanked: topStars,
			Empty: "No app has " + strconv.Itoa(topStars) + " stars from named accounts yet. Found one you like? Star it: that's how apps get here.",
		},
		"trending":   {Title: "Trending this week", minWeek: trendingStars},
		"updated":    {Title: "Recently updated"},
		"rediscover": {Title: "Rediscover", Note: "Older apps, a new set every day."},
		"core":       {Title: "gno.land essentials", Note: "Built by the core team. Good first stops.", Pinned: true, Empty: "No core app is listed."},
	}
	buildShelfDefs = map[string]shelfDef{
		"new":     {Title: "New to build with"},
		"updated": {Title: "Recently updated"},
		"starred": {Title: "Most starred"},
	}
)

// listRef names a list of the store front ("top", "latest", "trending",
// "updated") and counts it.
type listRef struct {
	Key   string
	Count int
}

// Title is gnoweb's own title of the list (lists).
func (l listRef) Title() string {
	name, _ := namedList(l.Key)
	return name.title
}

// pulse counts store activity over the last 7 and 30 days.
type pulse struct {
	Listed7d  int
	Stars7d   int
	Listed30d int
	Stars30d  int
}

// builder aggregates a namespace's listings.
type builder struct {
	Namespace string
	Listings  int
	Stars     int
}

type homeResponse struct {
	Height int64
	Time   int64 // unix seconds
	// MovedTo is the store GovDAO named as this one's successor, a realm
	// path on this chain, if any; the web path once validated.
	MovedTo    string
	Pulse      pulse
	Categories []category
	Shelves    []shelf
	Pick       string // the app GovDAO picked, if any
	Listings   []listing
}

type buildResponse struct {
	MovedTo     string // as homeResponse's
	Shelves     []shelf
	TopBuilders []builder
	NewBuilders []builder
	Listings    []listing
}

// pageResponse is one page of a category or of a list: the realm echoes
// which one in its own field.
type pageResponse struct {
	Category category
	List     listRef
	Page     int
	Pages    int
	Listings []listing
}

// decode evaluates expr, a call of one of the realm's reads, through
// vm/qeval_json, and copies its results into dst, one each. A failure is
// logged here, once per load (the cache keeps failures briefly), not once
// per reader; a panic, by the cache.
func (h *Handler) decode(ctx context.Context, expr string, dst ...any) (err error) {
	defer func() { h.logFailure(expr, err) }()
	body, err := h.deps.Client.EvalJSON(ctx, h.deps.RealmPath, expr)
	if err != nil {
		return err
	}
	if len(body) > maxPayload {
		return errTooLarge
	}
	var res utils.EvalResponse
	if err := amino.UnmarshalJSON(body, &res); err != nil {
		return fmt.Errorf("store: decode %s: %w", expr, err)
	}
	if len(res.Results) != len(dst) {
		return fmt.Errorf("store: %s answered %d values", expr, len(res.Results))
	}
	for i, d := range dst {
		if err := fromTyped(&res.Results[i], reflect.ValueOf(d).Elem()); err != nil {
			return fmt.Errorf("store: decode %s: %w", expr, err)
		}
	}
	return nil
}

// kinds are the gno types the realm sends the Go kinds of the responses as.
var kinds = map[reflect.Kind]gno.Type{
	reflect.String: gno.StringType,
	reflect.Int:    gno.IntType,
	reflect.Int64:  gno.Int64Type,
	reflect.Bool:   gno.BoolType,
}

// fromTyped copies tv, a value as vm/qeval_json sends it, into dst: a
// struct of view/v1 field by field in order, skipping dst's unexported
// fields; a slice element by element; a string, an int or a bool as itself.
// A value of another shape, or a struct of another package, is refused
// rather than misread.
func fromTyped(tv *gno.TypedValue, dst reflect.Value) error {
	switch dst.Kind() {
	case reflect.Struct:
		sv, ok := tv.V.(*gno.StructValue)
		if rt, named := tv.T.(gno.RefType); !ok || !named || !strings.HasPrefix(string(rt.ID), viewPkg) {
			return fmt.Errorf("want a view/v1 struct for %s", dst.Type())
		}
		i := 0
		for f := range dst.NumField() {
			if !dst.Type().Field(f).IsExported() {
				continue
			}
			if i == len(sv.Fields) {
				break
			}
			if err := fromTyped(&sv.Fields[i], dst.Field(f)); err != nil {
				return err
			}
			i++
		}
		return nil
	case reflect.Slice:
		if tv.V == nil {
			return nil
		}
		sv, ok := tv.V.(*gno.SliceValue)
		if !ok {
			return fmt.Errorf("want a slice for %s", dst.Type())
		}
		av, ok := sv.Base.(*gno.ArrayValue)
		if !ok || sv.Offset < 0 || sv.Length < 0 || sv.Offset > len(av.List)-sv.Length {
			return fmt.Errorf("bad slice for %s", dst.Type())
		}
		dst.Set(reflect.MakeSlice(dst.Type(), sv.Length, sv.Length))
		for i := range sv.Length {
			if err := fromTyped(&av.List[sv.Offset+i], dst.Index(i)); err != nil {
				return err
			}
		}
		return nil
	}
	if want, ok := kinds[dst.Kind()]; !ok || tv.T != want {
		return fmt.Errorf("want %v for %s", want, dst.Type())
	}
	switch dst.Kind() {
	case reflect.String:
		s, _ := tv.V.(gno.StringValue)
		dst.SetString(string(s))
	case reflect.Bool:
		dst.SetBool(tv.N[0] != 0)
	default:
		dst.SetInt(int64(binary.LittleEndian.Uint64(tv.N[:])))
	}
	return nil
}

// logFailure logs a failed realm query; a missing entry is not a failure.
func (h *Handler) logFailure(expr string, err error) {
	if err != nil && !errors.Is(err, errNotFound) {
		h.deps.Logger.Warn("store: realm query failed", "expr", expr, "error", err)
	}
}

// The reads below cache the decoded and sanitised response, so
// a cache hit costs neither an RPC nor a decode.

func (h *Handler) home(ctx context.Context) (*homeResponse, error) {
	return h.cache.home.Get(ctx, "home", func(ctx context.Context) (*homeResponse, error) {
		var res homeResponse
		if err := h.decode(ctx, "Home()", &res); err != nil {
			return nil, err
		}
		res.Time = max(res.Time, 0) // drives the Spotlight's window
		res.MovedTo = h.realmWebPath(res.MovedTo)
		res.Categories = slices.DeleteFunc(res.Categories, func(c category) bool { return !validCategory(c) })
		res.Listings = h.sanitize(res.Listings)
		res.Shelves = validShelves(res.Shelves, homeShelfDefs)
		applyFloors(res.Shelves, indexListings(res.Listings))
		return &res, nil
	})
}

func (h *Handler) build(ctx context.Context) (*buildResponse, error) {
	return h.cache.build.Get(ctx, "build", func(ctx context.Context) (*buildResponse, error) {
		var res buildResponse
		if err := h.decode(ctx, "Build()", &res); err != nil {
			return nil, err
		}
		res.MovedTo = h.realmWebPath(res.MovedTo)
		res.Shelves = validShelves(res.Shelves, buildShelfDefs)
		res.Listings = h.sanitize(res.Listings)
		res.TopBuilders = h.validBuilders(res.TopBuilders)
		res.NewBuilders = h.validBuilders(res.NewBuilders)
		return &res, nil
	})
}

// paged loads one page of a category or of a list, refusing an answer for
// another key or page.
func (h *Handler) paged(ctx context.Context, kind, key string, page int) (*pageResponse, error) {
	expr := pagedExpr(kind, key, page)
	return h.cache.pages.Get(ctx, expr, func(ctx context.Context) (*pageResponse, error) {
		var res pageResponse
		var found bool
		if err := h.decode(ctx, expr, &res, &found); err != nil {
			return nil, err
		}
		if !found {
			return nil, errNotFound
		}
		echoed := res.List.Key
		if kind == pagedCategory {
			echoed = res.Category.Key
		}
		if echoed != key || res.Page != page || res.Pages < page {
			err := fmt.Errorf("store: %s answered %s/%d of %d", expr, echoed, res.Page, res.Pages)
			h.logFailure(expr, err)
			return nil, err
		}
		res.Listings = h.sanitize(res.Listings)
		if kind == pagedList && key == trendingKey {
			// The list behind Trending, held to the shelf's floor.
			res.Listings = slices.DeleteFunc(res.Listings, func(l listing) bool { return l.Week < trendingStars })
		}
		return &res, nil
	})
}

// pagedExpr is the call of the realm's read kind for page of key. The key
// is quoted as a Gno string literal, so no key, valid or not, can be read as
// anything but one argument.
func pagedExpr(kind, key string, page int) string {
	return kind + "(" + strconv.Quote(key) + ", " + strconv.Itoa(page) + ")"
}

// The validators below keep what the templates may show from the realm's
// non-listing fields, dropping anything malformed: the realm is untrusted.

// validCategory keeps a category with a key the store's paths can carry, a
// displayable name and counts that hold together.
func validCategory(c category) bool {
	return reKey.MatchString(c.Key) && c.Label != "" && displayable(c.Label, maxTitleRunes) &&
		c.Confirmed >= 0 && c.Confirmed <= c.Count
}

// validShelves keeps the shelves defs knows, with what gnoweb says of each,
// and drops from them any bad list reference, which then just does not show.
func validShelves(in []shelf, defs map[string]shelfDef) []shelf {
	out := in[:0]
	for _, s := range in {
		def, ok := defs[s.Key]
		if !ok {
			continue
		}
		s.shelfDef = def
		s.More = slices.DeleteFunc(s.More, func(l listRef) bool { return !isList(l.Key) || l.Count < 0 })
		out = append(out, s)
	}
	return out
}

// applyFloors drops from each shelf the apps below gnoweb's floors for it
// (shelfDef), by each listing's own counts.
func applyFloors(shelves []shelf, bySlug map[string]*listing) {
	for i := range shelves {
		s := &shelves[i]
		if s.minRanked == 0 && s.minWeek == 0 {
			continue
		}
		s.Slugs = slices.DeleteFunc(s.Slugs, func(slug string) bool {
			l := bySlug[slug]
			return l == nil || l.Ranked < s.minRanked || l.Week < s.minWeek
		})
	}
}

// validBuilders drops malformed rows, and the namespaces the operator
// denies.
func (h *Handler) validBuilders(in []builder) []builder {
	return slices.DeleteFunc(in, func(b builder) bool {
		return !reNamespace.MatchString(b.Namespace) || b.Listings < 0 || b.Stars < 0 || h.denied(b.Namespace)
	})
}

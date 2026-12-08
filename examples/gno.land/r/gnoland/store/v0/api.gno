package store

import (
	"chain/runtime"

	"gno.land/p/gnoland/store/view/v1"
)

// The reads gnoweb's Explore draws from, one per page, as values a client
// reads with vm/qeval_json. Each returns a copy, bounded by the store
// front's fixed shelf sizes and by pages of pageSize.

// Home returns the store front: the pulse, the taxonomy, every shelf, the
// app GovDAO picked, and each listing they name.
func Home() view.Home {
	now := blockTime()
	shelves, refs := viewShelves(homeShelves(now))
	var pick string
	if l := picked(now); l != nil {
		pick = l.Slug
		refs = append(refs, l)
	}
	cats := make([]view.Category, len(categories))
	for i, c := range categories {
		cats[i] = viewCategory(c)
	}
	return view.Home{
		Height:     runtime.ChainHeight(),
		Time:       now,
		MovedTo:    successor,
		Pulse:      viewPulse(now / epochLength),
		Categories: cats,
		Shelves:    shelves,
		Pick:       pick,
		Listings:   viewListings(refs, now),
	}
}

// Build returns the build lens: its shelves, the builders and each listing
// the shelves name.
func Build() view.Build {
	now := blockTime()
	shelves, refs := viewShelves(buildShelves(now))
	top, fresh := topBuilders()
	return view.Build{
		MovedTo:     successor,
		Shelves:     shelves,
		TopBuilders: viewBuilders(top),
		NewBuilders: viewBuilders(fresh),
		Listings:    viewListings(refs, now),
	}
}

// Category returns page n, from 1, of a category's apps, or false if there
// is no such category or page.
func Category(key string, n int) (view.Page, bool) {
	c, ok := findCategory(key)
	if !ok {
		return view.Page{}, false
	}
	return viewPage(view.Page{Category: viewCategory(c)}, list{Index: categoryMembers(key)}, n, blockTime())
}

// List returns page n, from 1, of a list of the store front ("top",
// "latest", "trending" or "updated"), or false if there is no such list or
// page.
func List(key string, n int) (view.Page, bool) {
	now := blockTime()
	l, ok := findList(key, now)
	if !ok {
		return view.Page{}, false
	}
	return viewPage(view.Page{List: viewList(l)}, l, n, now)
}

// viewPage fills p with page n of l.
func viewPage(p view.Page, l list, n int, now int64) (view.Page, bool) {
	if n < 1 {
		return view.Page{}, false
	}
	members, pages := l.page(n)
	if n > pages {
		return view.Page{}, false
	}
	p.Page, p.Pages, p.Listings = n, pages, viewListings(members, now)
	return p, true
}

func viewPulse(epoch int64) view.Pulse {
	return view.Pulse{
		Listed7d:  pulseListed.sum(epoch, 7),
		Stars7d:   pulseStars.sum(epoch, 7),
		Listed30d: pulseListed.sum(epoch, 30),
		Stars30d:  pulseStars.sum(epoch, 30),
	}
}

func viewCategory(c category) view.Category {
	return view.Category{Key: c.Key, Label: c.Label, Count: appCount(c.Key), Confirmed: confirmedCount(c.Key)}
}

func viewList(l list) view.List {
	return view.List{Key: l.Key, Count: l.count()}
}

// viewShelves returns shelves as their slugs, and the listings they name.
func viewShelves(shelves []shelf) ([]view.Shelf, []*listing) {
	out := make([]view.Shelf, len(shelves))
	var refs []*listing
	for i, s := range shelves {
		slugs := make([]string, len(s.Items))
		for k, l := range s.Items {
			slugs[k] = l.Slug
		}
		out[i] = view.Shelf{Key: s.Key, Slugs: slugs}
		if s.More.Key != "" {
			out[i].More = []view.List{viewList(s.More)}
		}
		refs = append(refs, s.Items...)
	}
	return out, refs
}

func viewBuilders(rows []*builder) []view.Builder {
	out := make([]view.Builder, len(rows))
	for i, b := range rows {
		out[i] = view.Builder{Namespace: b.Namespace, Listings: b.Listings, Stars: b.Stars}
	}
	return out
}

// viewListings returns each of ls once, in first-seen order. Visible
// listings have unique slugs.
func viewListings(ls []*listing, now int64) []view.Listing {
	out := make([]view.Listing, 0, len(ls))
	seen := map[string]bool{}
	for _, l := range ls {
		if !seen[l.Slug] {
			seen[l.Slug] = true
			out = append(out, l.export(now))
		}
	}
	return out
}

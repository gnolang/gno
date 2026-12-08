package store

import "gno.land/p/gnoland/store/view/v1"

// Typed reads, for other realms and for clients (vm/qeval_json). They are
// the way out of this version, which can never be redeployed: a store that
// replaces it pages through Listings and StarsOf to take over what this one
// holds. Every read returns copies, and readPage rows at most.

const readPage = 100

// export returns l as readers see it at time now, a copy.
func (l *listing) export(now int64) view.Listing {
	r, pending := l.effective(now)
	return view.Listing{
		Slug: l.Slug, Kind: l.Kind, Path: l.Path, Title: l.Title, Tagline: l.Tagline,
		Category: l.Category, Palette: l.Palette,
		Stars: l.starCount(), Ranked: l.rankedCount(), Stars7d: l.stars7d(now),
		Core: l.core, Confirmed: l.Confirmed, Icon: r.Icon, Cover: r.Cover,
		Created: l.Created, Updated: l.Updated, FifthRanked: l.fifthRanked(),
		Pending: pending, Hidden: l.hidden,
	}
}

// rows bounds a read's limit to [0, readPage].
func rows(limit int) int {
	switch {
	case limit < 0:
		return 0
	case limit > readPage:
		return readPage
	}
	return limit
}

// ListingCount is the number of listings, hidden ones included.
func ListingCount() int {
	return byPath.Size()
}

// Listings returns at most limit listings from offset, ordered by path,
// hidden ones included.
func Listings(offset, limit int) []view.Listing {
	var out []view.Listing
	now := blockTime()
	byPath.IterateByOffset(offset, rows(limit), func(_ string, v any) bool {
		out = append(out, v.(*listing).export(now))
		return false
	})
	return out
}

// ListingOf returns the listing of path, hidden or not.
func ListingOf(path string) (view.Listing, bool) {
	l := lookup(&byPath, path)
	if l == nil {
		return view.Listing{}, false
	}
	return l.export(blockTime()), true
}

// StarsOf returns at most limit stars of path's listing from offset,
// ordered by address.
func StarsOf(path string, offset, limit int) []view.StarRecord {
	l := lookup(&byPath, path)
	if l == nil || l.book == nil {
		return nil
	}
	var out []view.StarRecord
	l.book.all.IterateByOffset(offset, rows(limit), func(addr string, _ any) bool {
		s := l.starOf(addr)
		out = append(out, view.StarRecord{Address: address(addr), At: s.At, Ranked: s.Ranked})
		return false
	})
	return out
}

// Successor is the realm path of the store GovDAO named to replace this
// one, or "".
func Successor() string {
	return successor
}

// Paused reports whether GovDAO paused new listings and listing updates.
func Paused() bool {
	return paused
}

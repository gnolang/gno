// Package view declares the values the store realm r/gnoland/store/v0
// returns from its reads, to other realms and to clients, which read them
// with vm/qeval_json. That query encodes a struct's fields by position, so
// a field is only ever appended, never moved or removed.
package view

// Home is the store front.
type Home struct {
	Height     int64  // block height
	Time       int64  // block time, unix seconds
	MovedTo    string // realm path of the store GovDAO named to replace this one, or ""
	Pulse      Pulse
	Categories []Category // the whole taxonomy, in order
	Shelves    []Shelf
	Pick       string    // slug of the app GovDAO picked, or ""
	Listings   []Listing // every listing Shelves and Pick name, once
}

// Build is the build lens: services and packages, and who makes them.
type Build struct {
	MovedTo     string // as Home's
	Shelves     []Shelf
	TopBuilders []Builder // most ranked stars, then most listings
	NewBuilders []Builder // started listing most recently
	Listings    []Listing // every listing Shelves name, once
}

// Page is one page of a category or of a list, named by Category or List.
type Page struct {
	Category Category
	List     List
	Page     int // from 1
	Pages    int
	Listings []Listing
}

// Pulse counts the listings that joined the shelves and the stars given
// over the last 7 and 30 days.
type Pulse struct {
	Listed7d  int
	Stars7d   int
	Listed30d int
	Stars30d  int
}

// Category is one of the taxonomy's. Count is its visible apps, the number
// its pages hold; Confirmed, those listed by their own realm or confirmed
// since, which its pages put first.
type Category struct {
	Key       string
	Label     string
	Count     int
	Confirmed int
}

// Shelf is a section of the store front or the build lens, named by Key.
// It carries no words: a client names it.
type Shelf struct {
	Key   string
	Slugs []string
	More  []List // the lists behind it
}

// List is a paged list of the store front: "top", "latest", "trending" or
// "updated".
type List struct {
	Key   string
	Count int
}

// Builder is a namespace and its visible, confirmed listings.
type Builder struct {
	Namespace string
	Listings  int
	Stars     int // their ranked stars
}

// Listing is an app, a service or a package as the store holds it. Times
// are block times, in unix seconds.
type Listing struct {
	Slug      string
	Kind      string // app, service or package
	Path      string
	Title     string
	Tagline   string
	Category  string
	Palette   int
	Stars     int  // every star
	Ranked    int  // the stars that rank it
	Stars7d   int  // ranked stars of the last 7 days
	Core      bool // listed by the store's seed
	Confirmed bool // listed by its own realm or the seed, or by 3 ranked stars
	Icon      string
	Cover     string
	Created   int64
	Updated   int64
	// FifthRanked is when its 5th-oldest ranked star was given, or 0.
	FifthRanked int64
	Pending     bool // an icon or cover change waits for its publication delay
	Hidden      bool // hidden by GovDAO: no shelf, list or page holds it
}

// StarRecord is one star of a listing.
type StarRecord struct {
	Address address
	At      int64
	Ranked  bool
}

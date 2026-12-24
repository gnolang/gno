// Package forgezero backs the filetests on zero values of a realm's types
// made outside it.
package forgezero

// Cap has only unexported fields: its zero value is made only here.
type Cap struct{ level int }

type (
	List []Cap
	Dict map[string]Cap
)

var counter int

var (
	L    = List{{level: 42}}
	dict = Dict{}
)

// Execute runs as this realm on the receiver it is given.
func (c Cap) Execute(cur realm) int {
	counter++
	return c.level
}

func (c Cap) Level() int  { return c.level }
func (c Cap) ToPtr() *Cap { return &c }

func GetL() List { return L }
func Count() int { return counter }

// Level reads this realm's map; a missed key yields a zero Cap made here.
func Level(k string) int { return dict[k].Level() }

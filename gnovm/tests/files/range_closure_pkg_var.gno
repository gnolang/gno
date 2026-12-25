package main

type (
	Key  [1]int
	Tags []string
)

func (Key) Name() string  { return "Key" }
func (Tags) Name() string { return "Tags" }

var (
	key  Key
	tags Tags
)

func set(p *Tags, v Tags) { *p = v }

// A range inside a function literal converts its key and value to the types of
// the package variables it writes, as one outside does.
func main() {
	func() {
		for key, tags = range map[[1]int][]string{{1}: {"a"}} {
			println(key.Name(), tags.Name())
		}
	}()
	// A write through a pointer keeps the type the range stored.
	set(&tags, Tags{"b"})
	println(tags.Name(), tags[0])
}

// Output:
// Key Tags
// Tags b

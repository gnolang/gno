package v3piwrap9

import "filetests/extern/v3pibox"

// gno 0.9 code converts without checking mut marks.
func Wrap(b *v3pibox.Box) v3pibox.Bumper { return b }

func Bump(b *v3pibox.Box) {
	var x v3pibox.Bumper = b
	x.Bump()
}

package v3pilib

import (
	"filetests/extern/v3pibox"
	"filetests/extern/v3piwrap9"
)

// Process takes a read-only box: it cannot write it.
func Process(b *v3pibox.Box) { v3piwrap9.Wrap(b).Bump() }

// Process9 hands the read-only box to gno 0.9 code that calls Bump.
func Process9(b *v3pibox.Box) { v3piwrap9.Bump(b) }


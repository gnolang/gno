//go:build !unix

package client

import (
	"errors"
	"io/fs"
)

// File ownership is not available here, so every FIFO is refused.
func checkPrivateFIFO(_ string, fi fs.FileInfo) error {
	if fi.Mode()&fs.ModeNamedPipe != 0 {
		return errors.New("refusing to write to a FIFO without ownership information")
	}
	return nil
}

// File ownership is not available here, so no file is written in place.
func canWriteInPlace(fs.FileInfo) bool { return false }

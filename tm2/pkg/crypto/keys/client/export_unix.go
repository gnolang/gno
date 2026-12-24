//go:build unix

package client

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
)

// checkPrivateFIFO refuses a FIFO another user owns or can read. An anonymous
// pipe reached through a descriptor path is accepted from any owner: the
// invoker handed it over, as with `sudo gnokey export ... | gpg`, and no other
// user can plant one.
func checkPrivateFIFO(path string, fi fs.FileInfo) error {
	if fi.Mode()&fs.ModeNamedPipe == 0 {
		return nil
	}
	if isDescriptorPath(path) && isAnonymousPipe(fi) {
		return nil
	}
	if uid, ok := privateOwner(fi); !ok || uid != os.Geteuid() {
		return errors.New("refusing to write to a FIFO another user owns or can read; create it with mkfifo -m 600, since chmod does not detach earlier readers")
	}
	return nil
}

// isAnonymousPipe reports whether fi is a pipe without a filesystem name.
// Anonymous pipes share one device, which a named FIFO never reports, so fi is
// compared with a pipe made here.
func isAnonymousPipe(fi fs.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	r, w, err := os.Pipe()
	if err != nil {
		return false
	}
	defer r.Close()
	defer w.Close()
	own, err := w.Stat()
	if err != nil {
		return false
	}
	ownSt, ok := own.Sys().(*syscall.Stat_t)
	return ok && st.Dev == ownSt.Dev
}

// canWriteInPlace also lets root write another owner's file, which root only
// reaches when the directory entry cannot be replaced, as for a file
// bind-mounted into a container.
func canWriteInPlace(fi fs.FileInfo) bool {
	uid, ok := privateOwner(fi)
	euid := os.Geteuid()
	return ok && (uid == euid || euid == 0)
}

// privateOwner returns the owner of fi if no other user can read it.
func privateOwner(fi fs.FileInfo) (int, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || fi.Mode().Perm()&0o044 != 0 {
		return 0, false
	}
	return int(st.Uid), true
}

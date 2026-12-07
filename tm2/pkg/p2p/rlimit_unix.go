//go:build unix

package p2p

import "syscall"

// softNoFileLimit returns the process's soft limit on open descriptors, and
// whether it could be read
func softNoFileLimit() (uint64, bool) {
	var rl syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rl); err != nil {
		return 0, false
	}

	return uint64(rl.Cur), true //nolint:unconvert // Cur is an int64 on freebsd
}

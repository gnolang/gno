//go:build !unix

package p2p

// softNoFileLimit reports no descriptor limit where the platform has none to read
func softNoFileLimit() (uint64, bool) {
	return 0, false
}

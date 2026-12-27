//go:build unix

package main

import (
	"os"
	"syscall"
)

// sparse reports a file with clearly less data on disk than its size, which is
// what a torrent still downloading looks like. Only a hint: a compressing file
// system can look the same, so it is shown as a warning and nothing is blocked.
func sparse(st os.FileInfo) bool {
	s, ok := st.Sys().(*syscall.Stat_t)
	return ok && int64(s.Blocks)*512 < st.Size()/100*97
}

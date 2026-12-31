//go:build linux || darwin

package source

import (
	"os"
	"syscall"
)

func journalFileID(st os.FileInfo) (uint64, uint64) {
	if x, ok := st.Sys().(*syscall.Stat_t); ok {
		return uint64(x.Dev), uint64(x.Ino)
	}
	return 0, 0
}

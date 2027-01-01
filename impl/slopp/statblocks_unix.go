//go:build unix

package slopp

import (
	"os"
	"syscall"
)

// statBlocks is the number of 512-byte blocks allocated (st_blocks).
func statBlocks(fi os.FileInfo) float64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return float64(st.Blocks)
	}
	return 0
}

//go:build !unix

package slopp

import "os"

func statBlocks(fi os.FileInfo) float64 { return 0 }

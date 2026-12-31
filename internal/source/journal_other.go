//go:build !linux && !darwin

package source

import "os"

// Preserve the complete reader when stable file identity is not available.
func journalFileID(os.FileInfo) (uint64, uint64) { return 0, 0 }

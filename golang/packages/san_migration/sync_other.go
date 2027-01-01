//go:build !windows && !linux

// Copied from golang/packages/san_btree/sync_other.go (san_migration does not import san_btree:
// its helpers are unexported). Keep the two in step.

package san_migration

import "os"

// dataSync makes f's written bytes durable (fsync; F_FULLFSYNC on macOS
// through os.File.Sync).
func dataSync(f *os.File, full bool) (fallback bool, err error) { return false, f.Sync() }

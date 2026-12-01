//go:build !windows

package san_awake

import "time"

// awakeTime is Go's monotonic clock, which stops while the computer
// sleeps here.
func awakeTime() time.Duration { return goAwakeTime() }

//go:build !linux

package server

import "time"

// birthTime: not read on this system (the listing uses the last change).
func birthTime(string) (time.Time, bool) { return time.Time{}, false }

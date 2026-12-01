package server

import (
	"time"

	"golang.org/x/sys/unix"
)

// birthTime is when the file came to be on this disk (statx btime), where
// the filesystem keeps it.
func birthTime(abs string) (time.Time, bool) {
	var st unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, abs, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_BTIME, &st); err != nil || st.Mask&unix.STATX_BTIME == 0 {
		return time.Time{}, false
	}
	return time.Unix(st.Btime.Sec, int64(st.Btime.Nsec)), true
}

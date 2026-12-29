package adapter

import (
	"fmt"
	"golang.org/x/sys/unix"
)

func directoryIdentity(path string) (string, error) {
	var info unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, path, 0, unix.STATX_INO|unix.STATX_BTIME, &info); err != nil {
		return "", err
	}
	if info.Mask&(unix.STATX_INO|unix.STATX_BTIME) != (unix.STATX_INO | unix.STATX_BTIME) {
		return "", unix.ENOTSUP
	}
	return fmt.Sprint(info.Dev_major, info.Dev_minor, info.Ino, info.Btime), nil
}

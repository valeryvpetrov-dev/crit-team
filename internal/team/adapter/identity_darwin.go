package adapter

import (
	"fmt"
	"golang.org/x/sys/unix"
)

func directoryIdentity(path string) (string, error) {
	var info unix.Stat_t
	if err := unix.Stat(path, &info); err != nil {
		return "", err
	}
	return fmt.Sprint(info.Dev, info.Ino, info.Btim), nil
}

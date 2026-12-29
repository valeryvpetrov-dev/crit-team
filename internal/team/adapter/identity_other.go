//go:build !linux && !darwin

package adapter

import "errors"

func directoryIdentity(string) (string, error) {
	return "", errors.New("cannot establish directory identity")
}

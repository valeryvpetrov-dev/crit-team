//go:build !linux

package adapter

import (
	"context"
	"os/exec"
)

func linuxSandboxCommand(_ context.Context, _, _ string, _, _ []string) (*exec.Cmd, func(), error) {
	return nil, nil, errSandboxUnavailable
}

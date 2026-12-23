package adapter

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/tomasz-tomczyk/crit/internal/session"
	"github.com/tomasz-tomczyk/crit/internal/userdirs"
)

func (s LocalStore) inboxAddressPath() string {
	return filepath.Join(userdirs.StateDir(s.Home), "team-inbox-port")
}

func (s LocalStore) RegisterInbox(port int) (func(), error) {
	path := s.inboxAddressPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	value := strconv.Itoa(port)
	if err := session.AtomicWriteFile(path, []byte(value), 0o600); err != nil {
		return nil, fmt.Errorf("recording Inbox address: %w", err)
	}
	return func() {
		if current, err := os.ReadFile(path); err == nil && string(current) == value {
			_ = os.Remove(path)
		}
	}, nil
}

func (s LocalStore) InboxPort(fallback int) int {
	value, err := os.ReadFile(s.inboxAddressPath())
	if err == nil {
		if port, err := strconv.Atoi(string(value)); err == nil && port > 0 && port <= 65535 {
			return port
		}
	}
	return fallback
}

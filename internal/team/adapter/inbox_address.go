package adapter

import (
	"crypto/subtle"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/tomasz-tomczyk/crit/internal/session"
	"github.com/tomasz-tomczyk/crit/internal/userdirs"
)

func (s LocalStore) inboxAddressPath() string {
	return filepath.Join(userdirs.StateDir(s.Home), "team-inbox-port")
}

func (s LocalStore) RegisterInbox(port int, frameKey string) (func(), error) {
	path := s.inboxAddressPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	value := strconv.Itoa(port)
	if frameKey != "" {
		value += "\n" + frameKey
	}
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
		if port, err := strconv.Atoi(strings.SplitN(string(value), "\n", 2)[0]); err == nil && port > 0 && port <= 65535 {
			return port
		}
	}
	return fallback
}

// FramePort trusts only the opt-in Inbox for this profile and this launch.
// The frame ticket grants no access to the queue or to a review.
func (s LocalStore) FramePort(key string) int {
	if len(key) != 43 || s.Home == "" {
		return 0
	}
	raw, err := os.ReadFile(s.inboxAddressPath())
	if err != nil {
		return 0
	}
	address, secret, ok := strings.Cut(string(raw), "\n")
	port, err := strconv.ParseUint(address, 10, 16)
	if !ok || err != nil || port < 1024 || subtle.ConstantTimeCompare([]byte(key), []byte(secret)) != 1 {
		return 0
	}
	return int(port)
}

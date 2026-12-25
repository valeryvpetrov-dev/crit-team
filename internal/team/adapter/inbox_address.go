package adapter

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/tomasz-tomczyk/crit/internal/daemon"
	"github.com/tomasz-tomczyk/crit/internal/session"
	"github.com/tomasz-tomczyk/crit/internal/userdirs"
)

func (s LocalStore) inboxAddressPath() string {
	return filepath.Join(userdirs.StateDir(s.Home), "team-inbox-port")
}

func (s LocalStore) framePath(key string) string {
	return fmt.Sprintf("%s-%x", s.inboxAddressPath(), sha256.Sum256([]byte(key)))
}

func (s LocalStore) RegisterInbox(port int, frameKey string) (func(), error) {
	path := s.inboxAddressPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	value := strconv.Itoa(port)
	// Older daemons expect a plain decimal return port. Independent frame
	// registrations also allow multiple embedded Inboxes on different ports.
	var lease *os.File
	closeLease := func() {
		if lease != nil {
			_ = lease.Close()
			_ = os.Remove(lease.Name())
		}
	}
	if frameKey != "" {
		if !validFrameKey(frameKey) {
			return nil, fmt.Errorf("invalid frame key")
		}
		var err error
		lease, err = os.OpenFile(s.framePath(frameKey), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
		if err != nil {
			return nil, err
		}
		// Reserve the first byte for the mandatory Windows lock. Unix
		// locks are advisory. Both are released even if Inbox is killed.
		if _, err = lease.WriteString(":" + value); err == nil {
			err = daemon.FlockExclusive(lease)
		}
		if err != nil {
			closeLease()
			return nil, err
		}
	}
	if err := session.AtomicWriteFile(path, []byte(value), 0o600); err != nil {
		closeLease()
		return nil, fmt.Errorf("recording Inbox address: %w", err)
	}
	return func() {
		closeLease()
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

func validFrameKey(key string) bool {
	if len(key) != 43 {
		return false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(key)
	return err == nil && len(decoded) == 32
}

// FramePort trusts only the opt-in Inbox for this profile and this launch.
// The frame ticket grants no access to the queue or to a review.
func (s LocalStore) FramePort(key string) int {
	if !validFrameKey(key) || s.Home == "" {
		return 0
	}
	lease, err := os.Open(s.framePath(key))
	if err != nil {
		return 0
	}
	defer lease.Close()
	if !daemon.HasExclusiveLock(lease) {
		return 0
	}
	raw, err := io.ReadAll(io.NewSectionReader(lease, 1, 6))
	if err != nil {
		return 0
	}
	port, err := strconv.ParseUint(string(raw), 10, 16)
	if err != nil || port < 1024 {
		return 0
	}
	return int(port)
}

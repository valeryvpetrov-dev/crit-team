package adapter

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tomasz-tomczyk/crit/internal/daemon"
	"github.com/tomasz-tomczyk/crit/internal/session"
	"github.com/tomasz-tomczyk/crit/internal/team"
	"github.com/tomasz-tomczyk/crit/internal/teamaccess"
	"github.com/tomasz-tomczyk/crit/internal/userdirs"
)

func (a GitReview) openDocument(ctx context.Context, target team.Target) (string, error) {
	if !filepath.IsAbs(target.Document) {
		return "", errors.New("document plugin requires a local absolute path")
	}
	switch strings.ToLower(filepath.Ext(target.Document)) {
	case ".md", ".markdown", ".txt":
	default:
		return "", errors.New("unsupported document format")
	}
	input, err := os.Open(target.Document)
	if err != nil {
		return "", errors.New("document is unavailable")
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("review needs a regular document")
	}
	const limit = 8 << 20
	data, err := io.ReadAll(io.LimitReader(input, limit+1))
	hash := sha256.Sum256(data)
	if err != nil || len(data) > limit || !utf8.Valid(data) || hex.EncodeToString(hash[:]) != target.Head {
		return "", errors.New("document changed; refresh Inbox")
	}

	id := sha256.Sum256([]byte(target.Document + "\x00" + target.Head + "\x00" + target.Track + "\x00" + fmt.Sprint(target.Protected)))
	cwd := filepath.Join(userdirs.StateDir(a.Home), "team-snapshots", hex.EncodeToString(id[:16]))
	if err := os.MkdirAll(cwd, 0o700); err != nil {
		return "", err
	}
	name := filepath.Base(target.Document)
	if err := session.AtomicWriteFile(filepath.Join(cwd, name), data, 0o600); err != nil {
		return "", err
	}
	if err := writeSnapshot(cwd, Snapshot{Title: target.Label, Project: target.Project, GroupLabel: target.GroupLabel, Plugin: target.Plugin, SourceID: target.SourceID, Own: target.Own, Head: target.Head,
		Protected: target.Protected}); err != nil {
		return "", err
	}
	key := daemon.SessionKey(cwd, "", []string{"team", target.Head, name})
	access, err := snapshotAccess(a.Home, cwd, key, target.Protected)
	if err != nil {
		return "", err
	}
	entry, err := daemon.StartDaemonInDir(key, []string{"--host", "127.0.0.1", "--no-open", "--session-key", key, "--", name}, cwd)
	if err != nil {
		return "", errors.New("could not start the document review")
	}
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	client = teamaccess.Client(client, cwd, entry.Port)
	url := entry.ConnURL()
	if err := waitReady(ctx, client, url+"/api/team/card", nil); err != nil {
		return "", err
	}
	return access.BrowserURL(url, "/#document"), nil
}

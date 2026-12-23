package adapter

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/tomasz-tomczyk/crit/internal/daemon"
	"github.com/tomasz-tomczyk/crit/internal/userdirs"
)

var (
	snapshotName = regexp.MustCompile(`^[a-f0-9]{32}$`)
	receiptName  = regexp.MustCompile(`^[a-f0-9]{32}-[1-9][0-9]*\.json$`)
)

type Retention struct {
	Receipts  int  `json:"receipts"`
	Snapshots int  `json:"snapshots"`
	Applied   bool `json:"applied"`
}

func (s LocalStore) lockReviewStorage() (func(), error) {
	root := userdirs.StateDir(s.Home)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(root, "team-storage.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := daemon.FlockExclusive(lock); err != nil {
		lock.Close()
		return nil, err
	}
	return func() {
		_ = daemon.Funlock(lock)
		_ = lock.Close()
	}, nil
}

// Prune lists or removes only expired Team-owned snapshots and receipts.
// Opening a snapshot holds the same lock until its daemon is registered.
func (s LocalStore) Prune(before time.Time, apply bool) (Retention, error) {
	unlock, err := s.lockReviewStorage()
	if err != nil {
		return Retention{}, err
	}
	defer unlock()
	sessions := map[string]bool{}
	dirs := map[string]bool{}
	for _, active := range daemon.LiveSessions(s.Home) {
		sessions[active.Key] = true
		dirs[canonical(active.Entry.CWD)] = true
	}
	root := userdirs.StateDir(s.Home)
	report := Retention{Applied: apply}
	snapshots := filepath.Join(root, "team-snapshots")
	entries, err := managedDirectory(snapshots)
	if err != nil {
		return report, err
	}
	for _, entry := range entries {
		path := filepath.Join(snapshots, entry.Name())
		info, err := entry.Info()
		if err != nil || !entry.IsDir() || !snapshotName.MatchString(entry.Name()) ||
			!info.ModTime().Before(before) || dirs[canonical(path)] {
			continue
		}
		if apply {
			if err := os.RemoveAll(path); err != nil {
				return report, err
			}
		}
		report.Snapshots++
	}
	finish := filepath.Join(root, "team-finish")
	entries, err = managedDirectory(finish)
	if err != nil {
		return report, err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !daemon.ValidSessionKey(entry.Name()) || sessions[entry.Name()] {
			continue
		}
		dir := filepath.Join(finish, entry.Name())
		records, err := managedDirectory(dir)
		if err != nil {
			return report, err
		}
		for _, record := range records {
			info, err := record.Info()
			if err != nil || !info.Mode().IsRegular() || !receiptName.MatchString(record.Name()) ||
				!info.ModTime().Before(before) {
				continue
			}
			if apply {
				if err := os.Remove(filepath.Join(dir, record.Name())); err != nil {
					return report, err
				}
			}
			report.Receipts++
		}
	}
	return report, nil
}

func managedDirectory(path string) ([]os.DirEntry, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("Team data path is not a directory")
	}
	return os.ReadDir(path)
}

func canonical(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}

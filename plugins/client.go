package plugins

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// An agent launcher may pin a private browser client for its own sessions.
// Never discover files in the review workspace or expose a local directory.
// The launcher, like an installed executable plugin, must be trusted.
type clientAssets struct {
	*zip.Reader
	fallback fs.FS
}

func (c clientAssets) Open(name string) (fs.File, error) {
	if f, err := c.Reader.Open(name); err == nil {
		return f, nil
	}
	return c.fallback.Open(name)
}

func AgentClient(base fs.FS, path, digest string) (fs.FS, error) {
	if !filepath.IsAbs(path) || len(digest) != 64 {
		return nil, fmt.Errorf("expected a pinned absolute client archive")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 16<<20 {
		return nil, fmt.Errorf("invalid client archive")
	}
	b, err := os.ReadFile(path)
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(b)) != digest {
		return nil, fmt.Errorf("client archive changed")
	}
	client, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, fmt.Errorf("invalid client zip")
	}
	seen := map[string]bool{}
	for _, f := range client.File {
		if !fs.ValidPath(f.Name) || strings.ContainsAny(f.Name, "/\\") || !f.Mode().IsRegular() ||
			seen[f.Name] || f.UncompressedSize64 > 8<<20 || !(f.Name == "index.html" || strings.HasSuffix(f.Name, ".js") || strings.HasSuffix(f.Name, ".css")) {
			return nil, fmt.Errorf("invalid browser client asset")
		}
		seen[f.Name] = true
	}
	return clientAssets{client, base}, nil
}

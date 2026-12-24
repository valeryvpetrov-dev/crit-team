package plugins

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestPinnedClient(t *testing.T) {
	dir := t.TempDir()
	base := fstest.MapFS{"style.css": {Data: []byte("base")}}
	for _, name := range []string{"app.js", "../app.js", "tokens.txt", "private/data.js"} {
		var buf bytes.Buffer
		z := zip.NewWriter(&buf)
		file, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = file.Write([]byte("extension"))
		if err = z.Close(); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "client.zip")
		if err = os.WriteFile(path, buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		digest := fmt.Sprintf("%x", sha256.Sum256(buf.Bytes()))
		merged, err := AgentClient(base, path, digest)
		if name != "app.js" {
			if err == nil {
				t.Fatal("unexpected asset accepted", name)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		for key, want := range map[string]string{"app.js": "extension", "style.css": "base"} {
			got, err := fs.ReadFile(merged, key)
			if err != nil || string(got) != want {
				t.Fatal(key, err)
			}
		}
		if _, err := AgentClient(base, path, fmt.Sprintf("%064d", 0)); err == nil {
			t.Fatal("invalid digest accepted")
		}
	}
}

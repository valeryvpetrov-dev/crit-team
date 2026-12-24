package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestTeamAgentSetup(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	for _, bad := range [][]string{nil, {"other"}, {"codex", "--force"}, {"claude", "--remove", "--check"}} {
		if agentSetup(bad) == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
	for _, tc := range []struct{ agent, root string }{{"codex", ".agents"}, {"claude", ".claude"}, {"claude", "custom profile"}} {
		root := filepath.Join(home, tc.root)
		if tc.root == "custom profile" {
			t.Setenv("CLAUDE_CONFIG_DIR", root)
		}
		dir := filepath.Join(root, "skills", "crit-team")
		file := filepath.Join(dir, "SKILL.md")
		must := func(args ...string) {
			t.Helper()
			if err := agentSetup(append([]string{tc.agent}, args...)); err != nil {
				t.Fatal(err)
			}
		}
		reject := func(args ...string) {
			t.Helper()
			if agentSetup(append([]string{tc.agent}, args...)) == nil {
				t.Fatalf("unexpected success %s %v", tc.agent, args)
			}
		}
		read := func() []byte {
			t.Helper()
			b, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			return b
		}
		reject("--check")
		must()
		must()
		must("--check")
		if !bytes.Equal(read(), managedSkill(teamSkill)) {
			t.Fatal("unexpected installed content")
		}
		if err := os.WriteFile(file, managedSkill([]byte("previous")), 0600); err != nil {
			t.Fatal(err)
		}
		reject("--check")
		must()
		must("--check")
		must("--remove")
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "notes"), []byte("mine"), 0600); err != nil {
			t.Fatal(err)
		}
		reject()
		edited := append([]byte("mine"), managedSkill(teamSkill)...)
		if err := os.WriteFile(file, edited, 0600); err != nil {
			t.Fatal(err)
		}
		reject()
		reject("--remove")
		reject("--check")
		if !bytes.Equal(read(), edited) {
			t.Fatal("overwrote a user edit")
		}
	}
}

func TestAgentSetupRejectsSymlink(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	target := t.TempDir()
	if err := os.Symlink(target, filepath.Join(home, ".agents")); err != nil {
		t.Skip(err)
	}
	if agentSetup([]string{"codex"}) == nil {
		t.Fatal("followed symlink")
	}
	if entries, err := os.ReadDir(target); err != nil || len(entries) != 0 {
		t.Fatal("modified link target")
	}
}

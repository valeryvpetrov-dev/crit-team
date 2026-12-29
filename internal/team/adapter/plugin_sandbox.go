package adapter

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

const linuxScratch = "/scratch"

var errSandboxUnavailable = errors.New("plugin isolation unavailable: a working sandbox-exec (macOS) or bubblewrap (Linux) is required")

// Isolated requires OS-enforced isolation for every invocation of this command.
func (c Command) Isolated() Command {
	c.isolated = true
	return c
}

// SandboxAvailable checks whether the host can start the isolation backend.
func SandboxAvailable() bool {
	return sandboxAvailable(context.Background())
}

func sandboxAvailable(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	work, err := os.MkdirTemp("", "crit-isolation-probe-")
	if err != nil {
		return false
	}
	defer os.RemoveAll(work)
	program := "/usr/bin/true"
	cmd, cleanup, err := sandboxCommand(ctx, program, nil, nil, work)
	if err != nil {
		return false
	}
	defer cleanup()
	return cmd.Run() == nil
}

func sandboxCommand(ctx context.Context, program string, args, extraFiles []string, work string) (*exec.Cmd, func(), error) {
	resolved, err := filepath.EvalSymlinks(program)
	if err != nil || !regularFile(resolved) {
		return nil, nil, errors.New("isolated plugin requires an existing absolute executable")
	}
	files := slices.Clone(extraFiles)
	for _, arg := range args {
		if filepath.IsAbs(arg) && regularFile(arg) {
			files = append(files, filepath.Clean(arg))
		}
	}
	var cmd *exec.Cmd
	cleanup := func() {}
	switch runtime.GOOS {
	case "darwin":
		if !regularFile("/usr/bin/sandbox-exec") {
			return nil, nil, errSandboxUnavailable
		}
		// Apple's /usr/bin/python3 is a developer tool launcher. Use the actual
		// system interpreter so the profile needs no developer-tool configuration.
		if resolved == "/usr/bin/python3" {
			for _, prefix := range macDeveloperRoots {
				if path, err := filepath.EvalSymlinks(prefix + "/usr/bin/python3"); err == nil && regularFile(path) {
					resolved = path
					break
				}
			}
		}
		work, err = filepath.EvalSymlinks(work)
		if err != nil {
			return nil, nil, errors.New("could not resolve isolated plugin workspace")
		}
		cmd = exec.CommandContext(ctx, "/usr/bin/sandbox-exec", append([]string{"-p", macProfile(resolved, work, files), resolved}, args...)...)
		cmd.Dir = work
	case "linux":
		work = linuxScratch
		cmd, cleanup, err = linuxSandboxCommand(ctx, program, resolved, files, args)
		if err != nil {
			return nil, nil, err
		}
	default:
		return nil, nil, errSandboxUnavailable
	}
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "HOME=" + work, "TMPDIR=" + work, "TMP=" + work, "TEMP=" + work, "PWD=" + work}
	return cmd, cleanup, nil
}

func regularFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

var macDeveloperRoots = []string{"/Library/Developer/CommandLineTools", "/Applications/Xcode.app/Contents/Developer"}

func macProfile(program, work string, files []string) string {
	var policy strings.Builder
	policy.WriteString(`(version 1)
(deny default)
(deny network*)
(allow process-fork)
(allow signal (target self))
(allow sysctl-read)
(allow file-read* (literal "/") (subpath "/usr/lib") (subpath "/System/Library")
  (literal "/dev/null") (literal "/dev/urandom") (literal "/dev/random"))
(allow file-write* (literal "/dev/null"))
`)
	fmt.Fprintf(&policy, "(allow file-read* file-write* (subpath %s))\n", strconv.Quote(work))
	fmt.Fprintf(&policy, "(allow process-exec (literal %s) (subpath \"/usr/bin\") (subpath \"/bin\"))\n", strconv.Quote(program))
	policy.WriteString("(allow file-read* (subpath \"/usr/bin\") (subpath \"/bin\"))\n")
	for _, path := range append(files, program) {
		resolved, err := filepath.EvalSymlinks(path)
		if err == nil {
			fmt.Fprintf(&policy, "(allow file-read* (literal %s))\n", strconv.Quote(resolved))
		}
		for _, p := range []string{path, resolved} {
			for p = filepath.Dir(p); p != "."; p = filepath.Dir(p) {
				fmt.Fprintf(&policy, "(allow file-read-metadata (literal %s))\n", strconv.Quote(p))
				if p == "/" {
					break
				}
			}
		}
	}
	for _, root := range macDeveloperRoots {
		framework := root + "/Library/Frameworks/Python3.framework"
		if strings.HasPrefix(program, framework+"/") {
			fmt.Fprintf(&policy, "(allow file-read* (subpath %s))\n", strconv.Quote(framework))
			pythonApp := filepath.Join(filepath.Dir(filepath.Dir(program)), "Resources/Python.app/Contents/MacOS/Python")
			fmt.Fprintf(&policy, "(allow process-exec (literal %s))\n", strconv.Quote(pythonApp))
		}
	}
	// Homebrew Python loads its libraries from inside its own versioned keg.
	for _, cellar := range []string{"/opt/homebrew/Cellar/", "/usr/local/Cellar/"} {
		formula, ok := strings.CutPrefix(program, cellar)
		if !ok || !strings.HasPrefix(formula, "python@") {
			continue
		}
		parts := strings.SplitN(formula, "/", 3)
		if len(parts) == 3 {
			fmt.Fprintf(&policy, "(allow file-read* (subpath %s))\n", strconv.Quote(cellar+parts[0]+"/"+parts[1]))
		}
	}
	return policy.String()
}

// The packaged Python runner loads its sibling handler and receives a state
// directory. Recognize this layout so isolated calls use disposable state.
func isolatedRunner(args []string, scratch string, bundled bool) ([]string, []string) {
	script := slices.IndexFunc(args, func(arg string) bool {
		return filepath.IsAbs(arg) && filepath.Base(arg) == "runner.py"
	})
	if script < 0 || script+1 >= len(args) {
		return args, nil
	}
	state := args[script+1]
	handler := filepath.Join(filepath.Dir(args[script]), "plugin.py")
	if !filepath.IsAbs(state) || !regularFile(handler) ||
		(!bundled && filepath.Clean(state) != filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(args[script]))), "data")) {
		return args, nil
	}
	isolated := slices.Clone(args)
	isolated[script+1] = scratch
	return isolated, []string{handler}
}

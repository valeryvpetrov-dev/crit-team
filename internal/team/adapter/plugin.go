package adapter

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/tomasz-tomczyk/crit/internal/team"
	"github.com/tomasz-tomczyk/crit/internal/teamaccess"
	"github.com/tomasz-tomczyk/crit/plugins"
)

const maxMessage = 8 << 20

type Command struct {
	policyRoot, policyName string
	bundled, state         string
	isolated               bool
	QueueHints             bool     `json:"queue_hints,omitempty"`
	IncludeScope           bool     `json:"include_scope,omitempty"`
	Program                string   `json:"program"`
	Args                   []string `json:"args,omitempty"`
	Operations             []string `json:"operations"`
	TimeoutSeconds         int      `json:"timeout_seconds,omitempty"`
	Environment            []string `json:"environment,omitempty"`
}

func (c Command) validate() error {
	if !filepath.IsAbs(c.Program) || len(c.Operations) == 0 || c.TimeoutSeconds < 0 || c.TimeoutSeconds > 120 {
		return errors.New("plugin requires an absolute program, operations, and a timeout of at most 120 seconds")
	}
	for _, op := range c.Operations {
		if !team.ValidOperation(op) {
			return fmt.Errorf("unknown plugin operation %q", op)
		}
	}
	return nil
}

func (c Command) Call(ctx context.Context, operation string, input, output any) error {
	if !slices.Contains(c.Operations, operation) {
		return errors.New("plugin does not provide this operation")
	}
	// Source commands can outlive a settings change in a running Inbox.
	// Resolve isolation again for every call, including calls from a retained queue.
	if c.policyName != "" {
		policy, err := readPrivacy(c.policyRoot)
		if err != nil {
			return err
		}
		if policy.Isolate[c.policyName] {
			c = c.Isolated()
		}
	}
	timeout := c.TimeoutSeconds
	if timeout == 0 {
		timeout = 15
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()

	data, err := json.Marshal(input)
	if err != nil || len(data) > maxMessage {
		return errors.New("could not encode plugin input")
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return err
	}
	request := team.Request{Version: team.ProtocolVersion, ID: hex.EncodeToString(id[:]), Operation: operation, Data: data}
	wire, err := json.Marshal(request)
	if err != nil {
		return err
	}

	if c.bundled != "" {
		dir, err := os.MkdirTemp("", "crit-provider-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		if err = plugins.Materialize(c.bundled, dir); err != nil {
			return err
		}
		if !c.isolated {
			if err = os.MkdirAll(c.state, 0700); err != nil {
				return err
			}
		}
		c.Args = []string{"-I", "-B", "-X", "utf8", filepath.Join(dir, "runner.py"), c.state}
	}
	var cmd *exec.Cmd
	if c.isolated {
		if !sandboxAvailable(ctx) {
			return errSandboxUnavailable
		}
		work, err := os.MkdirTemp("", "crit-isolated-plugin-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(work)
		scratch := work
		if runtime.GOOS == "linux" {
			scratch = linuxScratch
		}
		args, files := isolatedRunner(c.Args, scratch, c.bundled != "")
		var cleanup func()
		program := c.Program
		// Packaged Python handlers use only the standard library. Run them
		// with the system interpreter rather than exposing user site packages.
		if len(files) > 0 && (c.bundled != "" || (strings.HasPrefix(filepath.Base(program), "python3") && len(args) > 3 && args[0] == "-I" && args[1] == "-X" && args[2] == "utf8")) {
			program = "/usr/bin/python3"
		}
		cmd, cleanup, err = sandboxCommand(ctx, program, args, files, work)
		if err != nil {
			return err
		}
		defer cleanup()
	} else {
		cmd = exec.CommandContext(ctx, c.Program, c.Args...)
		cmd.Env = []string{}
		for _, key := range append([]string{"PATH", "HOME", "USERPROFILE", "SYSTEMROOT", "TMPDIR", "TEMP", "LANG"}, c.Environment...) {
			if key == "FORGEJO_TOKEN" {
				// Validate the installed bytes at invocation, including commands
				// retained by a running Inbox. Declarations alone grant nothing.
				if (c.policyName == "forgejo" || c.policyName == "review-delivery") && c.permissions().Origin == "bundled" {
					cmd.Env = teamaccess.WithForgeCredential(cmd.Env)
				}
				continue
			}
			if value, ok := os.LookupEnv(key); ok {
				cmd.Env = append(cmd.Env, key+"="+value)
			}
		}
	}
	if operation == "guide.transform" && (!c.isolated || runtime.GOOS == "darwin") {
		cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	}
	cmd.WaitDelay = time.Second
	cmd.Stdin = bytes.NewReader(wire)
	var stdout cappedBuffer
	cmd.Stdout = &stdout
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		switch {
		case ctx.Err() != nil:
			return fmt.Errorf("plugin interrupted: %w", ctx.Err())
		case stdout.exceeded:
			return errors.New("plugin response exceeded 8 MiB")
		case c.isolated:
			return errors.New("isolated plugin process failed: check its sandbox and runtime requirements")
		default:
			return errors.New("plugin process failed")
		}
	}
	var response team.Response
	if err := json.Unmarshal(stdout.buffer.Bytes(), &response); err != nil {
		return errors.New("plugin did not return valid JSON")
	}
	if response.Version != team.ProtocolVersion || response.ID != request.ID {
		return errors.New("plugin response version or request ID does not match")
	}
	if response.Error != nil {
		code := response.Error.Code
		if !team.ValidID(code) {
			code = "unknown"
		}
		return fmt.Errorf("plugin returned %s", code)
	}
	if len(response.Data) == 0 || json.Unmarshal(response.Data, output) != nil {
		return errors.New("plugin response has an invalid data field")
	}
	return nil
}

type cappedBuffer struct {
	buffer   bytes.Buffer
	exceeded bool
}

func (w *cappedBuffer) Write(p []byte) (int, error) {
	if len(p) > maxMessage-w.buffer.Len() {
		w.exceeded = true
		return 0, errors.New("plugin output limit")
	}
	return w.buffer.Write(p)
}

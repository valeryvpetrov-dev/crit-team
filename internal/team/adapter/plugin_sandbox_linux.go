package adapter

import (
	"context"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

func linuxSandboxCommand(ctx context.Context, program, resolved string, files, args []string) (*exec.Cmd, func(), error) {
	const backend = "/usr/bin/bwrap"
	if !regularFile(backend) {
		return nil, nil, errSandboxUnavailable
	}
	filter, err := networkFilter()
	if err != nil {
		return nil, nil, err
	}
	cmd := exec.CommandContext(ctx, backend, linuxSandboxArgs(program, resolved, files, args)...)
	cmd.ExtraFiles = []*os.File{filter}
	cmd.Dir = "/"
	return cmd, func() { filter.Close() }, nil
}

// A fresh network namespace isolates host IP and abstract Unix sockets. Deny
// socket creation as well so other address families cannot reach the host.
// Descendants inherit the filter, including child processes using another ABI.
func networkFilter() (*os.File, error) {
	var arch uint32
	switch runtime.GOARCH {
	case "amd64":
		arch = unix.AUDIT_ARCH_X86_64
	case "arm64":
		arch = unix.AUDIT_ARCH_AARCH64
	default:
		return nil, errSandboxUnavailable
	}
	const (
		load    = unix.BPF_LD | unix.BPF_W | unix.BPF_ABS
		equal   = unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K
		atLeast = unix.BPF_JMP | unix.BPF_JGE | unix.BPF_K
		ret     = unix.BPF_RET | unix.BPF_K
	)
	rules := []unix.SockFilter{
		{Code: load, K: 4}, // seccomp_data.arch
		{Code: equal, Jt: 1, K: arch},
		{Code: ret, K: unix.SECCOMP_RET_KILL_PROCESS},
		{Code: load, K: 0},                    // seccomp_data.nr
		{Code: atLeast, Jt: 2, K: 0x40000000}, // Includes the x86-64 x32 marker.
		{Code: equal, Jt: 1, K: unix.SYS_SOCKET},
		{Code: equal, Jf: 1, K: unix.SYS_IO_URING_SETUP},
		{Code: ret, K: unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)},
		{Code: ret, K: unix.SECCOMP_RET_ALLOW},
	}
	read, write, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	err = binary.Write(write, binary.NativeEndian, rules)
	write.Close()
	if err != nil {
		read.Close()
		return nil, err
	}
	return read, nil
}

func linuxSandboxArgs(program, resolved string, files, args []string) []string {
	flags := []string{
		"--unshare-all", "--unshare-user", "--disable-userns", "--new-session", "--die-with-parent",
		"--seccomp", "3", "--dev", "/dev", "--tmpfs", "/tmp", "--chdir", "/tmp", "--umask", "077",
	}
	// Mount only system runtimes and tools. In particular, omit /usr/local, /etc,
	// /proc, /run and each user's home. Mount users' inputs one file at a time.
	runtimePaths := []string{"/usr/bin", "/usr/lib", "/usr/lib32", "/usr/lib64", "/usr/libx32", "/bin", "/lib", "/lib32", "/lib64", "/libx32"}
	for _, path := range runtimePaths {
		if target, err := os.Readlink(path); err == nil {
			flags = append(flags, "--symlink", target, path)
		} else {
			flags = append(flags, "--ro-bind-try", path, path)
		}
	}
	inRuntime := func(path string) bool {
		return slices.ContainsFunc(runtimePaths, func(dir string) bool { return strings.HasPrefix(path, dir+"/") })
	}
	if !inRuntime(resolved) {
		flags = append(flags, "--ro-bind", resolved, resolved)
	}
	if program != resolved && !inRuntime(program) {
		flags = append(flags, "--ro-bind", resolved, filepath.Clean(program))
	}
	for _, path := range files {
		if !inRuntime(path) {
			flags = append(flags, "--ro-bind", path, path)
		}
	}
	flags = append(flags, "--remount-ro", "/", "--", program)
	return append(flags, args...)
}

package adapter

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tomasz-tomczyk/crit/internal/team"
)

type sandboxInput struct {
	TCP, Unix, Secret, WriteOutside string
}

type sandboxOutput struct {
	TCP, Unix, ReadSecret, WriteOutside, EnvSecret bool
	ReadInput, WriteInput, WriteScratch, CleanCWD  bool
}

func TestSandboxProbeProcess(t *testing.T) {
	if len(os.Args) < 3 || os.Args[2] != "--" {
		return
	}
	var request team.Request
	var input sandboxInput
	if json.NewDecoder(os.Stdin).Decode(&request) != nil || json.Unmarshal(request.Data, &input) != nil {
		os.Exit(2)
	}
	connect := func(network, address string) bool {
		conn, err := net.DialTimeout(network, address, time.Second)
		if err != nil {
			return false
		}
		conn.Close()
		return true
	}
	_, readErr := os.ReadFile(input.Secret)
	writeErr := os.WriteFile(input.WriteOutside, []byte("demo"), 0600)
	data, inputErr := os.ReadFile(os.Args[3])
	writeInputErr := os.WriteFile(os.Args[3], []byte("changed"), 0600)
	cwd, cwdErr := os.Getwd()
	home, homeErr := filepath.EvalSymlinks(os.Getenv("HOME"))
	scratch, scratchErr := os.CreateTemp("", "demo-")
	if scratchErr == nil {
		scratch.Close()
		os.Remove(scratch.Name())
	}
	output, _ := json.Marshal(sandboxOutput{
		TCP: connect("tcp", input.TCP), Unix: connect("unix", input.Unix),
		ReadSecret: readErr == nil, WriteOutside: writeErr == nil, EnvSecret: os.Getenv("CRIT_ISOLATION_TEST_SECRET") != "",
		ReadInput: inputErr == nil && string(data) == "fixture", WriteInput: writeInputErr == nil,
		WriteScratch: scratchErr == nil, CleanCWD: cwdErr == nil && homeErr == nil && cwd == home,
	})
	_ = json.NewEncoder(os.Stdout).Encode(team.Response{Version: request.Version, ID: request.ID, Data: output})
	os.Exit(0)
}

func TestPluginIsolationPermissions(t *testing.T) {
	requireSandbox(t)
	t.Setenv("CRIT_ISOLATION_TEST_SECRET", "synthetic secret")
	fixtures := t.TempDir()
	secret := filepath.Join(fixtures, "secret.txt")
	allowed := filepath.Join(fixtures, "allowed.txt")
	for path, value := range map[string]string{secret: "fake token", allowed: "fixture"} {
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}

	tcp, tcpHits := testSandboxListener(t, "tcp4", "127.0.0.1:0")
	// Use a short socket path to fit Unix socket address length limits on macOS.
	sockets, err := os.MkdirTemp("/tmp", "crit-ipc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(sockets) })
	unix, unixHits := testSandboxListener(t, "unix", filepath.Join(sockets, "demo.sock"))
	input := sandboxInput{TCP: tcp, Unix: unix, Secret: secret, WriteOutside: filepath.Join(fixtures, "outside.txt")}

	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := Command{
		Program: program, Args: []string{"-test.run=^TestSandboxProbeProcess$", "--", allowed},
		Operations: []string{team.ListReviews}, Environment: []string{"CRIT_ISOLATION_TEST_SECRET"},
	}
	var output sandboxOutput
	if err := command.Call(context.Background(), team.ListReviews, input, &output); err != nil {
		t.Fatal(err)
	}
	if !output.TCP || !output.Unix || !output.ReadSecret || !output.WriteOutside || !output.EnvSecret || !output.ReadInput || !output.WriteInput {
		t.Fatalf("unisolated control failed: %+v", output)
	}
	for _, hits := range []<-chan struct{}{tcpHits, unixHits} {
		select {
		case <-hits:
		case <-time.After(time.Second):
			t.Fatal("test listener did not observe the unisolated connection")
		}
	}
	if err := os.WriteFile(allowed, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(input.WriteOutside); err != nil {
		t.Fatal(err)
	}
	if err := command.Isolated().Call(context.Background(), team.ListReviews, input, &output); err != nil {
		t.Fatal(err)
	}
	want := sandboxOutput{ReadInput: true, WriteScratch: true, CleanCWD: true}
	if output != want {
		t.Errorf("isolated permissions: got %+v, want %+v", output, want)
	}
	if _, err := os.Stat(input.WriteOutside); !os.IsNotExist(err) {
		t.Errorf("unexpected host write: %v", err)
	}
	for _, hits := range []<-chan struct{}{tcpHits, unixHits} {
		select {
		case <-hits:
			t.Error("test listener received an isolated connection")
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func TestPluginIsolationBundledPython(t *testing.T) {
	requireSandbox(t)
	state := filepath.Join(t.TempDir(), "state")
	command := Command{Program: "/usr/bin/python3", bundled: "incremental-review", state: state, Operations: []string{"guide.transform"}}
	var output struct{ Chapters []struct{ Title string } }
	input := map[string]any{"story": map[string]any{
		"chapters": []map[string]string{{"title": "Fixture"}},
	}, "details": []any{}}
	if err := command.Isolated().Call(context.Background(), "guide.transform", input, &output); err != nil {
		t.Fatal(err)
	}
	if len(output.Chapters) != 1 || output.Chapters[0].Title != "Fixture" {
		t.Fatalf("unexpected isolated response: %+v", output)
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Errorf("persistent state was touched: %v", err)
	}
}

func TestPluginIsolationUnavailableFailsClosed(t *testing.T) {
	if SandboxAvailable() {
		t.Skip("isolation is available on this host")
	}
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := Command{Program: program, Operations: []string{team.ListReviews}}
	if err := cmd.Isolated().Call(context.Background(), team.ListReviews, nil, nil); err != errSandboxUnavailable {
		t.Fatalf("expected an explicit unavailable error, got %v", err)
	}
}

func testSandboxListener(t *testing.T, network, address string) (string, <-chan struct{}) {
	t.Helper()
	listener, err := net.Listen(network, address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	hits := make(chan struct{}, 10)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conn.Close()
			select {
			case hits <- struct{}{}:
			default:
			}
		}
	}()
	return listener.Addr().String(), hits
}

func requireSandbox(t *testing.T) {
	t.Helper()
	if SandboxAvailable() {
		return
	}
	if os.Getenv("CRIT_TEST_REQUIRE_SANDBOX") == "1" {
		t.Fatal(errSandboxUnavailable)
	}
	t.Skip(errSandboxUnavailable)
}

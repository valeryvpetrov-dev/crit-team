package adapter

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/tomasz-tomczyk/crit/internal/team"
)

func TestTeamPluginProcess(t *testing.T) {
	mode := os.Getenv("CRIT_TEAM_TEST_PLUGIN_MODE")
	if mode == "" {
		return
	}
	var request team.Request
	if json.NewDecoder(os.Stdin).Decode(&request) != nil {
		os.Exit(2)
	}
	version := request.Version
	switch mode {
	case "timeout":
		time.Sleep(10 * time.Second)
	case "version":
		version++
	case "id":
		request.ID = "different-request"
	case "large":
		fmt.Print(strings.Repeat("x", maxMessage+1))
		os.Exit(0)
	}
	fmt.Printf(`{"version":%d,"id":%q,"data":{"operation":%q}}`, version, request.ID, request.Operation)
	os.Exit(0)
}

func TestTeamPluginProtocol(t *testing.T) {
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := Command{
		Program: program, Args: []string{"-test.run=^TestTeamPluginProcess$"},
		Operations: []string{team.ListReviews}, Environment: []string{"CRIT_TEAM_TEST_PLUGIN_MODE"},
	}
	for _, test := range []struct {
		mode, want string
	}{
		{"ok", ""},
		{"version", "version or request ID"},
		{"id", "version or request ID"},
		{"timeout", "context deadline exceeded"},
		{"large", "exceeded 8 MiB"},
	} {
		t.Run(test.mode, func(t *testing.T) {
			t.Setenv("CRIT_TEAM_TEST_PLUGIN_MODE", test.mode)
			timeout := 5 * time.Second
			if test.mode == "timeout" {
				timeout = 100 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			var out struct{ Operation string }
			err := cmd.Call(ctx, team.ListReviews, struct{}{}, &out)
			if test.want != "" {
				if err == nil || !strings.Contains(err.Error(), test.want) {
					t.Fatalf("got %v, want %q", err, test.want)
				}
			} else if err != nil || out.Operation != team.ListReviews {
				t.Fatalf("unexpected output %#v (%v)", out, err)
			}
		})
	}
}

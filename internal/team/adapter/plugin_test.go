package adapter

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tomasz-tomczyk/crit/internal/team"
	"github.com/tomasz-tomczyk/crit/internal/userdirs"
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
	case "scope":
		var input map[string]string
		if json.Unmarshal(request.Data, &input) != nil {
			os.Exit(2)
		}
		if scope, present := input["scope"]; present && scope == "" {
			os.Exit(2)
		}
		fmt.Printf(`{"version":%d,"id":%q,"data":{"head":%q,"base":%q,"full_base":%q,"title":%q}}`,
			version, request.ID, input["head"], input["head"], input["head"], input["scope"])
		os.Exit(0)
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

type scopeOpener struct{}

func (scopeOpener) Open(_ context.Context, target team.Target) (string, error) {
	return target.Label, nil
}

func TestTeamSourceScopeFromConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("CRIT_TEAM_TEST_PLUGIN_MODE", "scope")
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := userdirs.ConfigDir(home)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, include := range []bool{false, true} {
		config := fmt.Sprintf(`{"sources":["demo"],"plugins":{"demo":{
			"program":%q,"args":["-test.run=^TestTeamPluginProcess$"],
			"environment":["CRIT_TEAM_TEST_PLUGIN_MODE"],"operations":["reviews.list","reviews.open"],
			"include_scope":%t}}}`, program, include)
		if err := os.WriteFile(filepath.Join(dir, "team.json"), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(home)
		if err != nil {
			t.Fatal(err)
		}
		q := team.Queue{Sources: cfg.ReviewSources(), Reopen: scopeOpener{}}
		for _, scope := range []string{"layer", "stack"} {
			got, err := q.Open(context.Background(), team.Selection{Plugin: "demo", ID: "change", Head: strings.Repeat("a", 40), Scope: scope})
			want := ""
			if include {
				want = scope
			}
			if err != nil || got != want {
				t.Fatalf("scope %q, want %q, error %v", got, want, err)
			}
		}
	}
}

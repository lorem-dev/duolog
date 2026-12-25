package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	configfile "github.com/lorem-dev/duolog/internal/adapter/config"
	"github.com/lorem-dev/duolog/internal/core/mode"
	"github.com/lorem-dev/duolog/internal/core/pathutil"
	"github.com/lorem-dev/duolog/internal/core/policy"
	"github.com/spf13/cobra"
)

func TestCodexGeneratedImagesHookScope(t *testing.T) {
	root, home := pathutil.Resolved(t.TempDir()), pathutil.Resolved(t.TempDir())
	t.Chdir(root)
	t.Setenv("CODEX_HOME", home)
	t.Setenv("DUOLOG_RUN", "worker")
	t.Setenv(policy.TaskDirEnv, root)
	t.Setenv("DUOLOG_DEPTH", "1")
	t.Setenv("DUOLOG_ROLE", "implement")
	t.Setenv(policy.ImageWritesEnv, `["out.png"]`)
	src := filepath.Join(home, "generated_images", "own", "asset.png")
	if err := os.MkdirAll(filepath.Dir(src), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := configfile.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, agent, depth, peer, session, tool, want string }{
		{"own read", "codex", "1", "", "own", "Read", policy.Allow},
		{"own copy", "codex", "1", "", "own", "Bash", policy.Allow},
		{"another session", "codex", "1", "", "other", "Bash", policy.Ask},
		{"missing session", "codex", "1", "", "", "Bash", policy.Ask},
		{"lead", "codex", "", "", "own", "Bash", policy.Ask},
		{"peer", "codex", "1", "peer", "own", "Bash", policy.Ask},
		{"claude worker", "claude", "1", "", "own", "Bash", policy.Ask},
		{"view_image", "codex", "1", "", "own", "view_image", policy.Ask},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DUOLOG_DEPTH", tc.depth)
			t.Setenv("DUOLOG_PEER", tc.peer)
			actions := imageHookActions(t, root, src, tc.agent, tc.session, tc.tool)
			result := evaluateGateActions(cfg, policy.LeadRules{}, mode.Edits, actions, "implement", tc.tool)
			if result.decision.Kind != tc.want {
				t.Fatalf("got %+v, want %s", result.decision, tc.want)
			}
			if tc.want == policy.Allow && result.decision.Rule != "own generated image" {
				t.Fatalf("got %+v, want the generated-image rule", result.decision)
			}
		})
	}
}

func imageHookActions(t *testing.T, root, src, agent, session, tool string) []policy.Action {
	t.Helper()
	input := map[string]string{"file_path": src, "session_id": "own"}
	if tool == "Bash" {
		input["command"] = `cp -n "` + filepath.ToSlash(src) + `" out.png`
	}
	payload, err := json.Marshal(map[string]any{"cwd": root, "session_id": session, "tool_name": tool, "tool_input": input})
	if err != nil {
		t.Fatal(err)
	}
	cmd := &cobra.Command{}
	cmd.SetIn(strings.NewReader(string(payload)))
	actions, _, err := readGateActions(cmd, root, agent)
	if err != nil {
		t.Fatal(err)
	}
	return actions
}

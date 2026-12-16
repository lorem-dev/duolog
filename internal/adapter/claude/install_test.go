package claude

import (
	"bytes"
	"context"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lorem-dev/duolog/internal/install"
	"github.com/lorem-dev/duolog/internal/testbin"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/hooks")

func checkGolden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", "hooks", name)
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs from its golden\n got: %q\nwant: %q", name, got, want)
	}
}

func TestHooksJSONGolden(t *testing.T) {
	data, err := HooksJSON(install.GateTimeout)
	if err != nil {
		t.Fatal(err)
	}
	checkGolden(t, "claude-all-hooks", data)
}

// Merged into an empty file, the hooks are the document of the golden; a
// second merge changes nothing; a foreign handler is kept.
func TestInstallerHooks(t *testing.T) {
	var i Installer
	merged, notes, err := i.Hooks(nil, install.GateTimeout)
	if err != nil || len(notes) != 0 {
		t.Fatalf("Hooks into no file: %v, %q", err, notes)
	}
	want, err := HooksJSON(install.GateTimeout)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(merged, want) {
		t.Errorf("hooks merged into no file differ from HooksJSON\n got: %s\nwant: %s", merged, want)
	}
	again, _, err := i.Hooks(merged, install.GateTimeout)
	if err != nil || !bytes.Equal(again, merged) {
		t.Errorf("a second merge changed the file (%v)\n%s", err, again)
	}
	foreign := []byte(`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"other"}]}]}}`)
	kept, _, err := i.Hooks(foreign, install.GateTimeout)
	if err != nil || !bytes.Contains(kept, []byte(`"command": "other"`)) {
		t.Errorf("a foreign handler was lost (%v)\n%s", err, kept)
	}
	removed, _, err := i.Hooks(kept, 0)
	if err != nil || bytes.Contains(removed, []byte("duolog")) || !bytes.Contains(removed, []byte(`"command": "other"`)) {
		t.Errorf("a timeout of zero must remove only duolog's hooks (%v)\n%s", err, removed)
	}
}

func TestInstallerPaths(t *testing.T) {
	var i Installer
	base, home := t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if got, want := i.HookFile("project", base, home), filepath.Join(base, ".claude", "settings.json"); got != want {
		t.Errorf("HookFile project = %q, want %q", got, want)
	}
	if got, want := i.HookFile("user", home, home), filepath.Join(home, ".claude", "settings.json"); got != want {
		t.Errorf("HookFile user = %q, want %q", got, want)
	}
	if got, want := i.SkillDir("project", base, home), filepath.Join(base, ".claude", "skills"); got != want {
		t.Errorf("SkillDir project = %q, want %q", got, want)
	}
	if got, want := i.SkillDir("user", home, home), filepath.Join(home, ".claude", "skills"); got != want {
		t.Errorf("SkillDir user = %q, want %q", got, want)
	}
	if current, all := i.InstructionFiles(base); current != filepath.Join(base, "CLAUDE.md") || len(all) != 2 {
		t.Errorf("InstructionFiles = %q, %q", current, all)
	}
	if err := os.MkdirAll(filepath.Join(base, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, ".claude", "CLAUDE.md"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if current, _ := i.InstructionFiles(base); current != filepath.Join(base, ".claude", "CLAUDE.md") {
		t.Errorf("InstructionFiles with .claude/CLAUDE.md = %q", current)
	}
}

func TestClaudeHookShells(t *testing.T) {
	stubDir := t.TempDir()
	var stubPath string
	for _, shell := range []struct {
		name, program string
		windows       bool
		args          []string
	}{
		{"sh", "sh", false, []string{"-c"}},
		{"GitBash", "sh", true, []string{"-c"}},
		{"WindowsPowerShell", "powershell", true, []string{"-NoProfile", "-NonInteractive", "-Command"}},
		{"pwsh", "pwsh", true, []string{"-NoProfile", "-NonInteractive", "-Command"}},
	} {
		t.Run(shell.name, func(t *testing.T) {
			if shell.windows != (runtime.GOOS == "windows") {
				t.Skip("shell case is for a different OS")
			}
			path := shell.program
			if shell.name == "GitBash" {
				gitShell := filepath.Join(filepath.Dir(testbin.GitBashProcess("").Path), "sh.exe")
				if _, err := os.Stat(gitShell); err == nil {
					path = gitShell
				}
			}
			path, err := exec.LookPath(path)
			if err != nil {
				// GitHub's runners have every shell; a skip there would hide
				// that a case never ran.
				if os.Getenv("GITHUB_ACTIONS") == "true" {
					t.Fatalf("%s is unavailable on the CI runner: %v", shell.program, err)
				}
				t.Skipf("%s is unavailable: %v", shell.program, err)
			}
			if stubPath == "" {
				stubPath = buildHookStub(t, stubDir)
			}
			testClaudeHookShell(t, path, shell.args, stubPath)
		})
	}
}

func testClaudeHookShell(t *testing.T, shell string, flags []string, stubPath string) {
	t.Helper()
	settings, err := HooksJSON(install.GateTimeout)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "settings.json")
	writeFile(t, path, string(settings))
	hooks := install.ReadHooks(path)
	empty := t.TempDir()
	env := slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return strings.EqualFold(name, "DUOLOG_DEPTH")
	})
	const input = `{"text":"hook input"}`
	for _, tc := range []struct {
		name, event, depth string
		present            bool
		exit               int
		stderr             string
	}{
		{"lead", "PreToolUse", "", false, 0, ""},
		{"lead-zero", "PermissionRequest", "0", false, 0, ""},
		{"worker-pre-tool", "PreToolUse", "1", false, 2, install.MissingWorkerGate},
		{"worker-permission", "PermissionRequest", "2", false, 2, install.MissingWorkerGate},
		{"worker-notice", "PostToolUse", "1", false, 0, ""},
		{"present-gate", "PreToolUse", "1", true, 37, "gate --agent claude --event PreToolUse"},
		{"present-notice", "PostToolUse", "1", true, 37, "hook PostToolUse --agent claude"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			command := hooks[tc.event][0].Hooks[0].Command
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			cmd := testbin.CommandContext(ctx, shell, append(slices.Clone(flags), command)...)
			cmd.Dir = empty
			lookupPath, wantOutput := empty, ""
			if tc.present {
				lookupPath, wantOutput = stubPath, input
			}
			cmd.Env = append(slices.Clone(env), "PATH="+lookupPath)
			if tc.depth != "" {
				cmd.Env = append(cmd.Env, "DUOLOG_DEPTH="+tc.depth)
			}
			cmd.Stdin = strings.NewReader(input)
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err := cmd.Run()
			// The shells end the blocked worker's line with \n or \r\n.
			if ctx.Err() != nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != tc.exit || stdout.String() != wantOutput || strings.TrimRight(stderr.String(), "\r\n") != tc.stderr {
				t.Fatalf("want exit %d, stdout %q, stderr %q; got %v, stdout %q, stderr %q", tc.exit, wantOutput, tc.stderr, err, stdout.String(), stderr.String())
			}
		})
	}
}

func buildHookStub(t *testing.T, dir string) string {
	t.Helper()
	if runtime.GOOS != "windows" {
		const script = "#!/bin/sh\nIFS= read -r line\nprintf '%s' \"$line\"\nprintf '%s' \"$*\" >&2\nexit 37\n"
		if err := os.WriteFile(filepath.Join(dir, "duolog"), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	const source = `package main

import (
	"io"
	"os"
	"strings"
)

func main() {
	if _, err := io.Copy(os.Stdout, os.Stdin); err != nil {
		os.Exit(1)
	}
	_, _ = os.Stderr.WriteString(strings.Join(os.Args[1:], " "))
	os.Exit(37)
}
`
	path := filepath.Join(dir, "main.go")
	writeFile(t, path, source)
	cmd := exec.CommandContext(t.Context(), "go", "build", "-o", filepath.Join(dir, "duolog.exe"), path)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build hook stub: %v\n%s", err, output)
	}
	return dir
}

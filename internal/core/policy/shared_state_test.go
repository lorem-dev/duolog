package policy

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/lorem-dev/duolog/internal/core/config"
	"github.com/lorem-dev/duolog/internal/core/mode"
	"github.com/lorem-dev/duolog/internal/core/pathutil"
)

// sharedState is a main checkout whose state holds the task folder of the
// delegate that runs in the linked worktree work, and another task's card.
type sharedState struct {
	main, work, state, own string
}

func newSharedState(t *testing.T) sharedState {
	t.Helper()
	main := pathutil.Resolved(t.TempDir())
	s := sharedState{main: main, work: filepath.Join(main, ".worktrees", "w"), state: filepath.Join(main, ".duolog")}
	s.own = filepath.Join(s.state, "tasks", "mine")
	for _, file := range []string{
		".duolog/tasks/mine/task.md", ".duolog/tasks/mine/answer.json",
		".duolog/tasks/other/task.md", ".duolog/config.local.yaml",
		"docs/plan.md", ".worktrees/w/docs/a.md",
	} {
		name := filepath.Join(main, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

// path spells a path below the main checkout with forward slashes.
func (s sharedState) path(name string) string {
	return filepath.ToSlash(s.main) + "/" + name
}

// exec is a command of the delegate, with the main checkout as a Read entry,
// so a state read that the state rule misses would be allowed.
func (s sharedState) exec(command, shell string) Action {
	return Action{Kind: "exec", Target: command, Role: "implement", Shell: shell, Work: s.work, Cwd: s.work, State: s.main, TaskDir: s.own, Reads: []string{s.main}, WideRead: wideSkillRoot}
}

// read is a Read tool call as the gate builds it from the hook's path.
func (s sharedState) read(name, shell string) Action {
	return Action{Kind: "read", Target: RelativeTarget(s.work, s.work, name), ReadPath: name, Role: "implement", Shell: shell, Work: s.work, Cwd: s.work, State: s.main, TaskDir: s.own, Reads: []string{s.main}, WideRead: wideSkillRoot}
}

// wantDecision checks the kind of d, and its rule unless rule is empty.
func wantDecision(t *testing.T, what string, d Decision, kind, rule string) {
	t.Helper()
	if d.Kind != kind || d.Rule == "" || rule != "" && d.Rule != rule {
		t.Errorf("%s: %s (%s, %s), want %s (%s)", what, d.Kind, d.Rule, d.Reason, kind, rule)
	}
}

// writeState is the default write deny that also holds a path a command
// that can write names, such as sed's r file or a cd folder.
const writeState = "write {**/.duolog/**,**/.git,**/.git/**}"

// withoutStateDenies drops every deny rule that names .duolog, so a test
// sees what the state rule holds by itself.
func withoutStateDenies(p config.Policy) config.Policy {
	p.Rules = slices.DeleteFunc(slices.Clone(p.Rules), func(r config.Rule) bool {
		return r.Decision == Deny && strings.Contains(r.Match, ".duolog")
	})
	return p
}

// From a linked worktree a delegate reads its own task card and answer file
// in the main checkout's state, and no other file there, however a command
// names it. rule is the deny's rule under the default policy; without the
// policy's .duolog denies the state rule must deny alone.
func TestSharedStateReadsFromALinkedWorktree(t *testing.T) {
	p := policy(t)
	s := newSharedState(t)
	own, other, local := s.path(".duolog/tasks/mine/task.md"), s.path(".duolog/tasks/other/task.md"), s.path(".duolog/config.local.yaml")
	// Windows compares folder names without case, so .DUOLOG/tasks/mine is the
	// worker's own task folder there, and its card stays readable.
	upperOwn, upperOwnRule := Deny, RuleState
	if runtime.GOOS == "windows" {
		upperOwn, upperOwnRule = Allow, ""
	}
	for _, tc := range []struct{ command, kind, rule string }{
		{"cat " + own, Allow, ""},
		{"sed -n 1,5p " + s.path(".duolog/tasks/mine/answer.json"), Allow, ""},
		{"cat " + s.path("docs/plan.md"), Allow, ""},
		{"cat " + other, Deny, RuleState},
		{"cat " + local, Deny, RuleState},
		{"sed -n 1,5p " + other, Deny, RuleState},
		// An input redirect reads the file as cat does.
		{"cat < " + other, Deny, RuleState},
		{"cat < " + local, Deny, RuleState},
		// A pattern file and a file that sed's r command reads.
		{"grep -f " + other + " docs/a.md", Deny, RuleState},
		{"grep -f " + local + " docs/a.md", Deny, RuleState},
		{"sed 'r " + other + "' docs/a.md", Deny, writeState},
		{"sed 'r " + local + "' docs/a.md", Deny, writeState},
		// A folder change into state, and a relative name after it.
		{"cd " + s.path(".duolog/tasks/other") + " && cat task.md", Deny, writeState},
		{"cd " + s.path(".duolog") + " && cat config.local.yaml", Deny, writeState},
		// Case variants of the folder and of the name.
		{"cat " + s.path(".DUOLOG/tasks/mine/task.md"), upperOwn, upperOwnRule},
		{"cat " + s.path(".duolog/tasks/mine/TASK.MD"), Deny, RuleState},
		{"cat " + s.path(".Duolog/config.local.yaml"), Deny, RuleState},
		{"cat " + s.path(".duolog/TASKS/other/task.md"), Deny, RuleState},
		// The words of a loop header reach the loop body as cat's operand.
		{"for f in " + local + "; do cat \"$f\"; done", Deny, RuleState},
		{"for f in " + other + "; do cat \"$f\"; done", Deny, RuleState},
	} {
		for _, policy := range []config.Policy{p, withoutStateDenies(p)} {
			rule := tc.rule
			if tc.kind == Deny && len(policy.Rules) != len(p.Rules) {
				rule = RuleState
			}
			wantDecision(t, tc.command, Evaluate(policy, LeadRules{}, mode.Full, s.exec(tc.command, "")), tc.kind, rule)
			review := s.exec(tc.command, "")
			review.Role = "review_final"
			wantDecision(t, "review "+tc.command, Evaluate(policy, LeadRules{RoleSandbox: "read-only"}, mode.Full, review), tc.kind, rule)
		}
	}
}

// Windows drops trailing dots and spaces from a name and reads a stream of a
// file by its name, so .duolog. is .duolog there. The rules compare that
// spelling after toolPath, and so does the check of shared state: without
// it, such a read passed as outside state and the main checkout's Read entry
// allowed it.
func TestSharedStateWindowsSpellings(t *testing.T) {
	p := policy(t)
	s := newSharedState(t)
	for _, command := range []string{
		"cat " + s.path(".duolog./config.local.yaml"),
		"cat " + s.path(".duolog /config.local.yaml"),
		"cat " + s.path(".duolog./tasks/other/task.md"),
		"cat " + s.path(".duolog/tasks/other./task.md"),
		"cat " + s.path(".duolog/tasks/mine/task.md."),
		"cat < " + s.path(".duolog./config.local.yaml"),
		"grep -f " + s.path(".duolog./config.local.yaml") + " docs/a.md",
		"for f in " + s.path(".duolog./config.local.yaml") + "; do cat \"$f\"; done",
	} {
		for _, policy := range []config.Policy{p, withoutStateDenies(p)} {
			wantDecision(t, command, Evaluate(policy, LeadRules{}, mode.Full, s.exec(command, "windows")), Deny, RuleState)
		}
	}
	for _, tc := range []struct{ name, kind, rule string }{
		{s.path(".duolog/tasks/mine/task.md"), Allow, RuleTaskRead},
		{s.path(".duolog./config.local.yaml"), Deny, RuleState},
		{s.path(".duolog. /tasks/other/task.md"), Deny, RuleState},
		{s.path(".duolog/config.local.yaml::$DATA"), Deny, "windows name"},
	} {
		wantDecision(t, "Read "+tc.name, Evaluate(p, LeadRules{}, mode.Full, s.read(tc.name, "windows")), tc.kind, tc.rule)
	}
	// A POSIX host's shell parser drops backslashes, so judge the operand of
	// a Windows command line, such as type or Get-Content, directly.
	exec := s.exec("type x", "windows")
	for _, name := range []string{".duolog./tasks/other/task.md", ".duolog/config.local.yaml::$DATA", ".DUOLOG. /config.local.yaml"} {
		written := strings.ReplaceAll(s.path(name), "/", `\`)
		if got := readOperand(exec, "windows", written).sharedState; got != blockedSharedState {
			t.Errorf("operand %s: %v, want blocked", written, got)
		}
	}
	if runtime.GOOS == "windows" {
		for _, command := range []string{"Get-Content ", "cat "} {
			command += strings.ReplaceAll(s.path(".duolog./tasks/other/task.md"), "/", `\`)
			wantDecision(t, command, Evaluate(p, LeadRules{}, mode.Full, s.exec(command, "powershell")), Deny, RuleState)
		}
	}
}

func TestWindowsSpelling(t *testing.T) {
	for in, want := range map[string]string{
		"/m/.duolog./x":           "/m/.duolog/x",
		"/m/.duolog. /x":          "/m/.duolog/x",
		`C:\m\.duolog.\x`:         "C:/m/.duolog/x",
		"C:/m/.duolog::$DATA/x":   "C:/m/.duolog/x",
		"../.duolog/a.md":         "../.duolog/a.md",
		`C:\m\.duolog\tasks\a.md`: `C:\m\.duolog\tasks\a.md`,
		"/m/$env:HOME/x":          "/m/$env:HOME/x",
		"":                        "",
	} {
		if got := windowsSpelling(in); got != want {
			t.Errorf("windowsSpelling(%q) = %q, want %q", in, got, want)
		}
	}
}

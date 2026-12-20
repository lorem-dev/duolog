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
)

// evaluate is Evaluate's decision on the line as a whole, without following
// a leading cd: the decision before the cd tracking.
func evaluate(p config.Policy, lead LeadRules, m mode.Mode, a Action) Decision {
	a.wholeLine = true
	return Evaluate(p, lead, m, a)
}

// A cd may work or fail, so each cd adds the folders it leads to from every
// folder reached before it.
func TestCdFolders(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell lines")
	}
	// Resolved, so the reading by name and the real folder are one.
	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := Action{Kind: "exec", Target: "cd a && cd b; cat x", Work: work, Cwd: work}
	got, ok := cdFolders(a)
	want := []string{filepath.Join(work, "a"), filepath.Join(work, "b"), filepath.Join(work, "a", "b")}
	if !ok || !slices.Equal(got, want) {
		t.Fatalf("got %q %v, want %q", got, ok, want)
	}
	for _, command := range []string{`cd "$d" && cat x`, "cd - && cat x", "cd * && cat x"} {
		if got, ok := cdFolders(Action{Target: command, Work: work, Cwd: work}); !ok || len(got) != 0 {
			t.Errorf("%s: %q %v", command, got, ok)
		}
	}
	// More folders than the gate follows is outside.
	long := strings.Repeat("cd a; cd b; ", 5) + "cat x"
	if _, ok := cdFolders(Action{Target: long, Work: work, Cwd: work}); ok {
		t.Error("an unbounded cd chain was followed")
	}
	if !ExecOutside(Action{Kind: "exec", Target: long, Work: work, Cwd: work}) {
		t.Error("an unbounded cd chain is not outside")
	}
}

func TestTrackedCdDecisions(t *testing.T) {
	f := newReadsFixture(t)
	f.put(t, "docs with spaces/a.md")
	p := policy(t)
	inside := filepath.Join(f.work, "sub")
	if err := os.Mkdir(inside, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inside, "a.md"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	folder := f.word("docs")
	t.Setenv("CDPATH", f.out)
	cd := "cd " + folder
	sub := "cd " + filepath.ToSlash(inside)
	listed := []string{f.path("docs/a.md")}
	strict := p
	strict.OnUnmatched = Deny
	denyPath := p
	denyPath.Rules = append(slices.Clone(p.Rules), config.Rule{Action: "read", Match: "sub/a.md", Decision: Deny})
	denyCwd := p
	denyCwd.Rules = append(slices.Clone(p.Rules), config.Rule{Action: "read", Match: "a.md", Decision: Deny})
	denyWrite := p
	denyWrite.Rules = append(slices.Clone(p.Rules), config.Rule{Action: "write", Match: "sub/a.md", Decision: Deny})
	askCd := p
	askCd.Rules = append(slices.Clone(p.Rules), config.Rule{Action: "exec", Match: "cd *", Decision: Ask})
	readOnly := LeadRules{RoleSandbox: "read-only"}
	for _, tc := range []struct {
		name, line, shell string
		reads             []string
		policy            *config.Policy
		lead              LeadRules
		mode              mode.Mode
		develop, want     string
	}{
		{name: "reported", line: cd + "; sed -n 280,325p a.md", reads: listed, develop: Ask, want: Allow},
		{name: "reported unlisted", line: cd + "; sed -n 280,325p a.md", develop: Ask, want: Ask},
		{name: "listed in plan and read-only", line: cd + " && cat a.md", reads: listed, lead: readOnly, mode: mode.Plan, develop: Deny, want: Allow},
		{name: "unlisted in plan and read-only", line: cd + " && cat a.md", lead: readOnly, mode: mode.Plan, develop: Deny, want: Deny},
		{name: "no general work-root allow", line: sub + " && cat a.md", reads: listed, policy: &strict, develop: Ask, want: Ask},
		{name: "relative work-root read", line: "cd sub; cat a.md", reads: []string{filepath.Join(inside, "a.md")}, develop: Ask, want: Ask},
		{name: "listed under on_unmatched deny", line: cd + " && cat a.md", reads: listed, policy: &strict, develop: Ask, want: Allow},
		{name: "explicit cd approval", line: cd + " && cat a.md", reads: listed, policy: &askCd, develop: Ask, want: Ask},
		{name: "explicit cd approval with quotes", line: "cd '" + folder + "' && cat a.md", reads: listed, policy: &askCd, develop: Ask, want: Ask},
		{name: "other file not in Reads", line: cd + " && cat b.txt", reads: listed, develop: Ask, want: Ask},
		{name: "some operands unlisted", line: cd + " && cat a.md b.txt", reads: listed, develop: Ask, want: Ask},
		{name: "read allowlist commands", line: cd + " && head -5 a.md && tail -3 a.md && grep x a.md && ls -l a.md && wc -l a.md", reads: listed, develop: Ask, want: Allow},
		{name: "quoted read pattern and range", line: cd + " && grep '^x' a.md && sed -n '1,$p' a.md", reads: listed, develop: Ask, want: Allow},
		{name: "recursive search root", line: cd + " && rg x .", reads: []string{f.path("docs")}, develop: Ask, want: Allow},
		{name: "implicit search root", line: cd + " && rg --file a.md", reads: listed, develop: Ask, want: Ask},
		{name: "implicit ls root", line: cd + " && ls -I a.md", reads: listed, develop: Ask, want: Ask},
		{name: "git log patch", line: cd + " && git log -p", reads: []string{f.path("docs")}, develop: Ask, want: Ask},
		{name: "git show", line: cd + " && git show HEAD", reads: []string{f.path("docs")}, develop: Ask, want: Ask},
		{name: "git diff", line: cd + " && git diff", reads: []string{f.path("docs")}, develop: Ask, want: Ask},
		{name: "git revision path", line: sub + " && git show HEAD:.env", reads: []string{inside}, develop: Deny, want: Deny},
		{name: "git own directory", line: cd + " && git -C . log -p", reads: listed, develop: Ask, want: Ask},
		{name: "other command own directory", line: cd + " && go -C . list", reads: listed, develop: Ask, want: Ask},
		{name: "CR", line: cd + "\r && cat a.md", reads: listed, develop: Ask, want: Ask},
		{name: "vertical tab", line: cd + "\v && cat a.md", reads: listed, develop: Ask, want: Ask},
		{name: "form feed", line: cd + "\f && cat a.md", reads: listed, develop: Ask, want: Ask},
		{name: "NBSP", line: cd + "\u00a0 && cat a.md", reads: listed, develop: Ask, want: Ask},
		{name: "zsh stack", line: "cd +1 && cat a.md", reads: listed, develop: Ask, want: Ask},
		{name: "cdable_vars", line: "cd HOME && cat a.md", reads: listed, develop: Ask, want: Ask},
		{name: "relative with CDPATH", line: "cd docs && cat a.md", reads: listed, develop: Ask, want: Ask},
		{name: "relative tilde", line: "cd ~/docs && cat a.md", reads: listed, develop: Ask, want: Ask},
		{name: "zsh extended glob", line: "cd ^docs && cat a.md", reads: listed, develop: Ask, want: Ask},
		{name: "PowerShell splatting", line: "Set-Location @HOME; Get-Content a.md", shell: "powershell", reads: listed, develop: Ask, want: Ask},
		{name: "PowerShell stack", line: "Set-Location +; Get-Content a.md", shell: "powershell", reads: listed, develop: Ask, want: Ask},
		{name: "PowerShell numeric", line: "Set-Location 1kb; Get-Content a.md", shell: "powershell", reads: listed, develop: Ask, want: Ask},
		{name: "PowerShell provider", line: "Set-Location Env:; Get-Content a.md", shell: "powershell", reads: listed, develop: Ask, want: Ask},
		{name: "PowerShell UNC", line: "Set-Location //server/docs; Get-Content a.md", shell: "powershell", reads: listed, develop: Ask, want: Ask},
		{name: "PowerShell relative flag", line: "sl -LiteralPath docs; Get-Content a.md", shell: "powershell", reads: listed, develop: Ask, want: Ask},
		{name: "physical option", line: "cd -P " + folder + " && cat a.md", reads: listed, develop: Ask, want: Ask},
		{name: "end of options", line: "cd -- " + folder + " && cat a.md", reads: listed, develop: Ask, want: Allow},
		{name: "redirect", line: cd + " 2>/dev/null && cat a.md", reads: listed, develop: Ask, want: Ask},
		{name: "background", line: cd + " & cat a.md", reads: listed, develop: Ask, want: Ask},
		{name: "quoted folder", line: "cd '" + folder + "' && cat a.md", reads: listed, develop: Ask, want: Allow},
		{name: "quoted folder with spaces", line: "cd '" + folder + " with spaces' && cat a.md", reads: []string{f.path("docs with spaces/a.md")}, develop: Ask, want: Ask},
		{name: "double quotes", line: "cd \"" + folder + "\" && cat a.md", reads: listed, develop: Ask, want: Ask},
		{name: "newline", line: cd + "\ncat a.md", reads: listed, develop: Ask, want: Allow},
		{name: "missing directory", line: cd + "/missing && cat a.md", reads: listed, develop: Ask, want: Ask},
		{name: "file as directory", line: cd + "/a.md && cat a.md", reads: listed, develop: Ask, want: Ask},
		{name: "cd out of work", line: "cd .. && cat a.md", reads: listed, develop: Ask, want: Ask},
		{name: "absolute with parent segment", line: cd + "/../docs && cat a.md", reads: listed, develop: Ask, want: Ask},
		{name: "not first", line: "cat a.md; " + cd + " && cat a.md", reads: listed, develop: Ask, want: Ask},
		{name: "two cds", line: cd + " && " + cd + " && cat a.md", reads: listed, develop: Ask, want: Ask},
		{name: "uncertain deny", line: "cd - && cat .env", reads: listed, develop: Deny, want: Deny},
		{name: "outside deny", line: cd + " && cat .env", reads: listed, develop: Deny, want: Deny},
		{name: "tracked deny", line: sub + " && cat a.md", policy: &denyPath, reads: []string{filepath.Join(inside, "a.md")}, develop: Ask, want: Deny},
		{name: "hook cwd deny", line: cd + " && cat a.md", policy: &denyCwd, reads: listed, develop: Deny, want: Deny},
		{name: "tracked output redirect deny", line: sub + " && echo x > a.md", policy: &denyWrite, develop: Ask, want: Deny},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := p
			if tc.policy != nil {
				p = *tc.policy
			}
			m := tc.mode
			if m == "" {
				m = mode.Full
			}
			a := f.exec(tc.line, tc.reads...)
			a.Role = "implement"
			a.Shell = tc.shell
			if d := evaluate(p, tc.lead, m, withoutCdIntoCwd(a)); d.Kind != tc.develop {
				t.Errorf("develop: %+v, want %s", d, tc.develop)
			}
			if d := Evaluate(p, tc.lead, m, a); d.Kind != tc.want {
				t.Errorf("tracked: %+v, want %s", d, tc.want)
			}
		})
	}
}

// TestTrackedCdKeepsDevelop holds lines that the cd tracking must leave as
// develop decides them, whatever that is, and must not crash on.
func TestTrackedCdKeepsDevelop(t *testing.T) {
	f := newReadsFixture(t)
	p := config.Policy{OnUnmatched: Ask, Rules: []config.Rule{{Action: "read", Match: "**", Decision: Allow}}}
	cd := "cd " + f.word("docs")
	listed := []string{f.path("docs/a.md")}
	lines := []struct{ line, shell string }{
		{cd + " && then '' & x;", ""},
		{"cd / && then '' & x;", ""},
		{cd + " && do '' & x;", ""},
		{cd + " || cat a.md", ""},
		{cd + " && cat a.md | head -1", ""},
		{cd + " && cat a.md || cat a.md", ""},
		{"Set-Location " + f.word("docs") + "\\.; Get-Content a.md", "powershell"},
	}
	if runtime.GOOS != "windows" {
		// pwsh outside Windows reads a backslash as a separator; Go does not.
		lines = append(lines, struct{ line, shell string }{"Set-Location " + f.word("docs") + "\\sub; Get-Content a.md", "powershell"})
	}
	for _, tc := range lines {
		t.Run(tc.line, func(t *testing.T) {
			a := f.exec(tc.line, listed...)
			a.Role = "implement"
			a.Shell = tc.shell
			develop := evaluate(p, LeadRules{}, mode.Full, withoutCdIntoCwd(a))
			if d := Evaluate(p, LeadRules{}, mode.Full, a); d.Kind != develop.Kind {
				t.Errorf("tracked %+v, develop %+v", d, develop)
			}
		})
	}
}

func TestTrackedCdPowerShell(t *testing.T) {
	f := newReadsFixture(t)
	p := config.Policy{OnUnmatched: Deny, Rules: []config.Rule{
		{Action: "exec", Match: "get-content *", Decision: Allow},
		{Action: "read", Match: "**", Decision: Allow},
	}}
	folder := f.word("docs")
	if runtime.GOOS == "windows" {
		folder = f.path("docs")
	}
	for _, tc := range []struct{ name, prefix string }{
		{"cmdlet", "Set-Location " + folder},
		{"literal path parameter", "Set-Location -LiteralPath '" + folder + "'"},
		{"cd alias", "cd " + folder},
		{"sl alias", "sl '" + folder + "'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := f.exec(tc.prefix+"; Get-Content a.md", f.path("docs/a.md"))
			a.Shell = "powershell"
			if d := evaluate(p, LeadRules{}, mode.Full, withoutCdIntoCwd(a)); d.Kind != Ask {
				t.Errorf("develop: %+v, want ask", d)
			}
			check(t, p, LeadRules{}, mode.Full, a, Allow)
		})
	}
}

func TestTrackedCdSymlinks(t *testing.T) {
	p := policy(t)
	f := newReadsFixture(t)
	f.link(t, "alias", f.path("docs"))
	if err := os.Symlink(f.path("secret/s.md"), filepath.Join(f.work, "a.md")); err != nil {
		t.Skip("symlinks unavailable")
	}
	for _, tc := range []struct {
		name, line, read, want string
	}{
		{"listed symlink", "cd " + f.word("alias") + " && cat a.md", f.path("alias"), Allow},
		{"listed resolved target", "cd " + f.word("alias") + " && cat a.md", f.path("docs/a.md"), Allow},
		{"fallback after semicolon", "cd " + f.word("alias") + "; cat a.md", f.path("alias"), Ask},
		{"fallback after later semicolon", "cd " + f.word("alias") + " && cat a.md; cat a.md", f.path("alias"), Ask},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := f.exec(tc.line, tc.read)
			a.Role = "implement"
			if d := evaluate(p, LeadRules{}, mode.Full, withoutCdIntoCwd(a)); d.Kind != Ask {
				t.Errorf("develop: %+v, want ask", d)
			}
			check(t, p, LeadRules{}, mode.Full, a, tc.want)
		})
	}
}

func TestTrackedCdWithoutReadList(t *testing.T) {
	p := policy(t)
	f := skillHome(t)
	f.put(t, "scratch/result", ".agents/skills/example/SKILL.md")
	for _, tc := range []struct {
		dir, file string
		temp      []string
	}{
		{dir: ".agents/skills/example", file: "SKILL.md"},
		{dir: "scratch", file: "result", temp: []string{f.path("scratch")}},
	} {
		t.Run(tc.dir, func(t *testing.T) {
			a := f.exec("cd " + f.word(tc.dir) + " && cat " + tc.file)
			a.Role, a.Temp = "implement", tc.temp
			if d := evaluate(p, LeadRules{}, mode.Full, withoutCdIntoCwd(a)); d.Kind != Ask {
				t.Errorf("develop: %+v, want ask", d)
			}
			check(t, p, LeadRules{}, mode.Full, a, Ask)
		})
	}
}

package policy

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lorem-dev/duolog/internal/core/config"
	"github.com/lorem-dev/duolog/internal/core/mode"
	"github.com/lorem-dev/duolog/internal/core/pathutil"
)

type imageFixture struct {
	action Action
	home   string
}

func newImageFixture(t *testing.T) imageFixture {
	t.Helper()
	work, home := pathutil.Resolved(t.TempDir()), pathutil.Resolved(t.TempDir())
	for _, file := range []string{"generated_images/own/asset.png", "generated_images/own/sub/asset.png",
		"generated_images/other/asset.png", "other.png"} {
		putImageTestFile(t, filepath.Join(home, filepath.FromSlash(file)))
	}
	for _, file := range []string{"exports/existing.png", "exports/folder/file", ".codex/config.toml"} {
		putImageTestFile(t, filepath.Join(work, filepath.FromSlash(file)))
	}
	writes := TaskReadsValue([]string{"exports/one.png", "exports/existing.png", "exports/*.jpg", "exports/folder", ".codex/config.toml"})
	a := Action{Kind: "exec", Work: work, Cwd: work, Role: "implement", Images: CodexGeneratedImages(home, "own", writes, "")}
	return imageFixture{action: a, home: home}
}

func putImageTestFile(t *testing.T, name string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f imageFixture) word(name string) string {
	return filepath.ToSlash(f.home) + "/generated_images/" + name
}

func TestGeneratedImageReads(t *testing.T) {
	p, f := policy(t), newImageFixture(t)
	src := f.word("own/asset.png")
	for _, cmd := range []string{"cat ", "file ", "ls ", "stat ", "head -n 1 "} {
		a := f.action
		a.Target = cmd + src
		checkImageReadCommand(t, p, a)
	}
	a := f.action
	a.Kind, a.ReadPath, a.Target = "read", src, RelativeTarget(a.Work, a.Cwd, src)
	checkImageAllow(t, p, a)
}

func TestGeneratedImageHomeSpelling(t *testing.T) {
	p, f := policy(t), newImageFixture(t)
	t.Setenv("HOME", filepath.Dir(f.home))
	t.Setenv("USERPROFILE", filepath.Dir(f.home))
	src := "~/" + filepath.Base(f.home) + "/generated_images/own/asset.png"
	a := f.action
	a.Target = "cp -n " + src + " exports/one.png"
	checkImageAllow(t, p, a)
	a.Target = "file " + src
	checkImageReadCommand(t, p, a)
	checkImageFallback(t, p, a, `file "`+src+`"`, Ask)
}

func TestGeneratedImageCopies(t *testing.T) {
	p, f := policy(t), newImageFixture(t)
	src := f.word("own/asset.png")
	for _, tc := range []struct{ flags, target string }{
		{"", "exports/one.png"}, {"-n ", "exports/one.png"}, {"-p ", "exports/existing.png"},
		{"-f ", "exports/existing.png"}, {"-n -p ", "exports/one.png"},
		{"", "exports/by-glob.jpg"}, {"", "exports/folder/by-folder.png"},
	} {
		a := f.action
		a.Target = "cp " + tc.flags + src + " " + tc.target
		checkImageAllow(t, p, a)
	}
}

func TestGeneratedImageFallback(t *testing.T) {
	p, f := policy(t), newImageFixture(t)
	src, target := f.word("own/asset.png"), " exports/one.png"
	other := f.word("other/asset.png")
	for _, tc := range []struct{ command, kind string }{
		{"cat " + other, Ask},
		{"file " + filepath.ToSlash(f.home) + "/other.png", Ask},
		{"ls " + f.word("own"), Ask},
		{"cat " + f.word("own/sub/asset.png"), Ask},
		{"cat " + f.word("own/sub/../asset.png"), Ask},
		{"cat " + f.word("own/*.png"), Ask},
		{"cp " + src + " unlisted.png", Ask},
		{"cp " + src + " " + filepath.ToSlash(f.home) + "/outside.png", Ask},
		{"cp " + src + " .codex/config.toml", Deny},
		{"cp " + src + " exports/folder", Ask},
		{"cp -r " + src + target, Ask},
		{"cp -R " + src + target, Ask},
		{"cp -a " + src + target, Ask},
		{"cp -L " + src + target, Ask},
		{"cp -H " + src + target, Ask},
		{"cp -- " + src + target, Ask},
		{"cp --target-directory=exports " + src, Ask},
		{"cp " + src + " " + other + target, Ask},
		{"cp " + other + target, Ask},
		{"cp " + f.word("own/sub/../asset.png") + target, Ask},
		{"cp " + f.word("own/*.png") + target, Ask},
		{"cp " + src + " exports/../exports/one.png", Ask},
		{"DUOLOG_IMAGE_WRITES=anything cp " + src + target, Ask},
		{"cp " + src + target + " && echo done", Ask},
		{"cat " + src + " > exports/one.png", Ask},
	} {
		checkImageFallback(t, p, f.action, tc.command, tc.kind)
	}
}

func checkImageAllow(t *testing.T, p config.Policy, a Action) {
	t.Helper()
	checkImageRule(t, p, a, ruleGeneratedImage)
}

func checkImageReadCommand(t *testing.T, p config.Policy, a Action) {
	t.Helper()
	const pattern = "{cat,file,ls,stat,head} *"
	p.Rules = append([]config.Rule{{Action: "exec", Match: pattern, Decision: Allow}}, p.Rules...)
	checkImageRule(t, p, a, "exec "+pattern)
	a.Images = GeneratedImages{}
	check(t, p, LeadRules{}, mode.Edits, a, Ask)
}

func checkImageRule(t *testing.T, p config.Policy, a Action, rule string) {
	t.Helper()
	if d := Evaluate(p, LeadRules{}, mode.Edits, a); d.Kind != Allow || d.Rule != rule {
		t.Errorf("%s: got %+v, want allow by %s", a.Kind, d, rule)
	}
}

func checkImageFallback(t *testing.T, p config.Policy, a Action, command, kind string) {
	t.Helper()
	a.Target = command
	d := Evaluate(p, LeadRules{}, mode.Edits, a)
	a.Images = GeneratedImages{}
	baseline := Evaluate(p, LeadRules{}, mode.Edits, a)
	if d != baseline || d.Kind != kind {
		t.Errorf("%q: got %+v, baseline %+v, want %s", command, d, baseline, kind)
	}
}

func TestGeneratedImageLinkedHome(t *testing.T) {
	p, f := policy(t), newImageFixture(t)
	link := filepath.Join(t.TempDir(), "linked-home")
	if err := os.Symlink(f.home, link); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}
	src := f.word("own/asset.png")
	a := f.action
	a.Images = CodexGeneratedImages(link, "own", TaskReadsValue([]string{"exports/one.png"}), "")
	a.Target = "cp " + src + " exports/one.png"
	checkImageAllow(t, p, a)
	a.Target = "file " + src
	checkImageReadCommand(t, p, a)
	checkImageFallback(t, p, a, "file "+f.word("other/asset.png"), Ask)
}

func TestGeneratedImageCopyChecksExecRules(t *testing.T) {
	p, f := policy(t), newImageFixture(t)
	a := f.action
	a.Target = "cp " + f.word("own/asset.png") + " exports/one.png"
	for _, kind := range []string{Ask, Deny} {
		withRule := p
		withRule.Rules = append([]config.Rule{{Action: "exec", Match: "cp *", Decision: kind}}, p.Rules...)
		checkImageFallback(t, withRule, a, a.Target, kind)
	}
	p.OnUnmatched = Deny
	checkImageFallback(t, p, a, a.Target, Deny)
}

func TestGeneratedImagePowerShellRejectsNonASCIICopyOperands(t *testing.T) {
	p, f := policy(t), newImageFixture(t)
	a := f.action
	a.Shell = "powershell"
	for _, dash := range []string{"\u2013", "\u2014", "\u2212", "\u2010"} {
		dest := dash + "Force"
		a.Images = CodexGeneratedImages(f.home, "own", TaskReadsValue([]string{dest}), "")
		checkImageFallback(t, p, a, "cp "+f.word("own/asset.png")+" "+dest, Ask)
	}
	src := f.word("own/\u00e9.png")
	putImageTestFile(t, filepath.FromSlash(src))
	a.Images = f.action.Images
	checkImageFallback(t, p, a, "cp "+src+" exports/one.png", Ask)
}

func TestGeneratedImageLinks(t *testing.T) {
	p, f := policy(t), newImageFixture(t)
	links := [][2]string{
		{f.word("other/asset.png"), f.word("own/link.png")},
		{f.word("other"), f.word("linked")},
		{"unlisted.png", filepath.Join(f.action.Work, "exports", "one.png")},
	}
	for _, link := range links {
		if err := os.Symlink(filepath.FromSlash(link[0]), filepath.FromSlash(link[1])); err != nil {
			t.Skipf("symlinks are unavailable: %v", err)
		}
	}
	for _, cmd := range []string{"cat " + f.word("own/link.png"),
		"cp " + f.word("own/link.png") + " exports/existing.png",
		"cp " + f.word("own/asset.png") + " exports/one.png"} {
		checkImageFallback(t, p, f.action, cmd, Ask)
	}
	a := f.action
	a.Images = CodexGeneratedImages(f.home, "linked", "", "")
	checkImageFallback(t, p, a, "file "+f.word("linked/asset.png"), Ask)
}

func TestGeneratedImageCopyChecksModeAndWriteRules(t *testing.T) {
	p, f := policy(t), newImageFixture(t)
	a := f.action
	a.Target = "cp " + f.word("own/asset.png") + " exports/one.png"
	check(t, p, LeadRules{}, mode.Plan, a, Deny)
	check(t, p, LeadRules{}, mode.Ask, a, Ask)
	check(t, p, LeadRules{RoleSandbox: "read-only"}, mode.Edits, a, Deny)
	lead := LeadRules{Deny: []config.Rule{{Action: "write", Match: "exports/one.png", Decision: Deny}}}
	check(t, p, lead, mode.Edits, a, Deny)
}

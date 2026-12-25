package policy

import (
	"path/filepath"
	"testing"
)

func TestGeneratedImageWindowsPaths(t *testing.T) {
	p, f := policy(t), newImageFixture(t)
	a := f.action
	a.Shell = "powershell"
	src := filepath.FromSlash(f.word("own/asset.png"))
	a.Target = `cp "` + src + `" exports\one.png`
	checkImageAllow(t, p, a)
	a.Kind, a.ReadPath, a.Target = "read", src, RelativeTarget(a.Work, a.Cwd, src)
	checkImageAllow(t, p, a)
	for _, path := range []string{src + "::$DATA", src + ".", filepath.FromSlash(f.word("own/sub/../asset.png"))} {
		if a.Images.ReadFile(a.Cwd, path) {
			t.Errorf("unexpected grant for %q", path)
		}
	}
}

package policy

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/lorem-dev/duolog/internal/core/config"
	"github.com/lorem-dev/duolog/internal/core/mode"
	"github.com/lorem-dev/duolog/internal/core/pathutil"
	"github.com/lorem-dev/duolog/internal/core/taskspec"
)

const ruleGeneratedImage = "own generated image"

// ImageWritesEnv carries the Write list captured by delegate before launch.
// The hook reads its own environment, independent of the command's environment.
const ImageWritesEnv = "DUOLOG_IMAGE_WRITES"

// GeneratedImages is the scope the gate derives from a Codex delegate's hook.
// Its zero value grants no access.
type GeneratedImages struct {
	dir     string
	writes  []string
	command string
}

var imageSession = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// CodexGeneratedImages uses the native hook session ID as one path component.
func CodexGeneratedImages(home, sessionID, writes, command string) GeneratedImages {
	if !filepath.IsAbs(home) || !imageSession.MatchString(sessionID) || !filepath.IsLocal(sessionID) {
		return GeneratedImages{}
	}
	home, err := filepath.EvalSymlinks(home)
	if err != nil {
		return GeneratedImages{}
	}
	images := GeneratedImages{dir: filepath.Join(home, "generated_images", sessionID), command: command}
	if json.Unmarshal([]byte(writes), &images.writes) != nil {
		images.writes = nil
	}
	return images
}

// ReadFile accepts a regular file directly in the session's directory under
// the resolved Codex home. The generated_images and session folders cannot
// be links.
func (images GeneratedImages) ReadFile(cwd, written string) bool {
	if images.dir == "" {
		return false
	}
	name := imageFilePath(cwd, written)
	if name == "" || !samePath(filepath.Dir(name), images.dir) {
		return false
	}
	parent := filepath.Dir(filepath.Dir(name))
	for _, dir := range []string{parent, filepath.Dir(parent)} {
		info, err := os.Lstat(dir)
		if err != nil || info.Mode().Type() != fs.ModeDir {
			return false
		}
	}
	dir, err := os.Lstat(images.dir)
	actual, actualErr := os.Lstat(filepath.Dir(name))
	if err != nil || actualErr != nil || dir.Mode().Type() != fs.ModeDir || !os.SameFile(dir, actual) {
		return false
	}
	info, err := os.Lstat(name)
	return err == nil && info.Mode().IsRegular()
}

func imageFilePath(cwd, written string) string {
	path := pathutil.Slashes(written)
	if written == "" || glob(written) || strings.ContainsRune(written, 0) ||
		slices.Contains(strings.Split(path, "/"), "..") || runtime.GOOS != "windows" && strings.Contains(written, `\`) {
		return ""
	}
	if strings.HasSuffix(path, "/") || !filepath.IsLocal(filepath.Base(written)) {
		return ""
	}
	if runtime.GOOS == "windows" && !plainWindowsImagePath(written, path) {
		return ""
	}
	native := filepath.FromSlash(written)
	if filepath.IsAbs(native) {
		return filepath.Clean(native)
	}
	if pathutil.IsAbs(written) || !filepath.IsAbs(cwd) {
		return ""
	}
	return filepath.Join(cwd, native)
}

func plainWindowsImagePath(written, slashed string) bool {
	canonical, ok := windowsTarget(written)
	relative := strings.TrimPrefix(slashed, windowsDrive.FindString(slashed))
	return ok && canonical == slashed && !strings.HasPrefix(slashed, "//") &&
		!shortNamePath(strings.TrimLeft(relative, "/"))
}

// imageCommandWord accepts a whole literal argument, with optional quotes.
// Keeping the original quoting lets us distinguish ~/foo from "~/foo".
var imageCommandWord = regexp.MustCompile(`^(?:'([^'\t]+)'|"([^"\t]+)"|([^ \t'"]+))(?:[ \t]+|$)`)

func imageCommandWords(a Action) []string {
	command := a.Images.command
	if command == "" {
		command = a.Target
	}
	line := strings.Trim(command, " \t")
	if strings.ContainsAny(line, "\r\n$\x60;|&<>(){}*?[]#!%^\x00") ||
		a.Shell != "powershell" && strings.ContainsRune(line, '\\') ||
		a.Shell == "powershell" && strings.ContainsAny(line, "@,") {
		return nil
	}
	var words []string
	for line != "" {
		match := imageCommandWord.FindStringSubmatch(line)
		if match == nil {
			return nil
		}
		word := match[1] + match[2] + match[3]
		if strings.Contains(word, "~") && (word != match[3] || !strings.HasPrefix(word, "~/") || strings.Contains(word[1:], "~")) {
			return nil
		}
		words = append(words, word)
		line = line[len(match[0]):]
	}
	return words
}

func generatedImageOperand(a Action, written string) bool {
	if a.Images.dir == "" {
		return false
	}
	words := imageCommandWords(a)
	return len(words) > 1 && slices.ContainsFunc(words[1:], func(word string) bool {
		return samePath(written, word) && a.Images.ReadFile(imageCwd(a), expandHome(word))
	})
}

func imageCwd(a Action) string {
	if a.Cwd != "" {
		return a.Cwd
	}
	return a.Work
}

// imageCopyOperands accepts cp with only the listed short flags and exactly
// two file operands. No wrapper, shell operator or expansion is accepted.
func imageCopyOperands(a Action) (source, target string) {
	words := imageCommandWords(a)
	if len(words) < 3 || words[0] != "cp" {
		return "", ""
	}
	args := words[1:]
	for len(args) > 0 && slices.Contains([]string{"-n", "-p", "-f"}, args[0]) {
		args = args[1:]
	}
	if len(args) != 2 || slices.ContainsFunc(args, invalidImageCopyOperand) {
		return "", ""
	}
	return args[0], args[1]
}

func invalidImageCopyOperand(word string) bool {
	// PowerShell also treats some Unicode characters as parameter dashes.
	return strings.HasPrefix(word, "-") || strings.ContainsFunc(word, func(r rune) bool {
		return r < ' ' || r > '~'
	})
}

func generatedImageCopy(p config.Policy, lead LeadRules, m mode.Mode, a Action, parts []string) bool {
	if a.Kind != "exec" || len(a.Images.writes) == 0 || m != mode.Edits && m != mode.Full {
		return false
	}
	source, dest := imageCopyOperands(a)
	if !a.Images.ReadFile(imageCwd(a), expandHome(source)) {
		return false
	}
	target := imageWriteTarget(a, dest)
	if target == "" || len(parts) != 1 || !ExecOutside(a) || !imageCopyExecAllowed(p, a, parts[0]) {
		return false
	}
	read := readOperand(a, a.Shell, source)
	read.imageRead = true
	read.Work, read.ProtectedRoots = a.Work, a.ProtectedRoots
	write := a
	write.Kind, write.Target = "write", target
	return Evaluate(p, lead, m, read).Kind == Allow && Evaluate(p, lead, m, write).Kind == Allow
}

// imageCopyExecAllowed keeps explicit command asks and the unmatched deny.
// Evaluate has already checked command denies.
func imageCopyExecAllowed(p config.Policy, a Action, part string) bool {
	parsed := a
	parsed.Target = part
	for _, rule := range p.Rules {
		if rule.Decision == Ask && (matches(rule, a) || matches(rule, parsed)) {
			return false
		}
	}
	_, matched := firstRule(p, a, parsed)
	return matched || p.OnUnmatched != Deny
}

// imageWriteTarget requires a named regular file or a new file within the
// work root. A directory operand would make cp choose the actual destination.
func imageWriteTarget(a Action, written string) string {
	name := imageFilePath(imageCwd(a), expandHome(written))
	if name == "" || !filepath.IsAbs(a.Work) {
		return ""
	}
	rel, err := filepath.Rel(a.Work, name)
	if err != nil || outside(rel) || !taskspec.WriteCovers(a.Images.writes, pathutil.Clean(rel)) {
		return ""
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(name))
	if err != nil || !samePath(parent, filepath.Join(pathutil.Resolved(a.Work), filepath.Dir(rel))) {
		return ""
	}
	info, err := os.Lstat(name)
	if !errors.Is(err, fs.ErrNotExist) && (err != nil || !info.Mode().IsRegular()) {
		return ""
	}
	return pathutil.Clean(rel)
}

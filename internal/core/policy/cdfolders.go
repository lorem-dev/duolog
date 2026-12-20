package policy

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/lorem-dev/duolog/internal/core/config"
	"github.com/lorem-dev/duolog/internal/core/mode"
	"github.com/lorem-dev/duolog/internal/core/pathutil"
)

// decideTrackedCd retains the whole-line decision except for path denies
// and the task Read exception. For the exception the remaining commands
// must pass the ordinary gate, including role and mode checks. Evaluate
// hands it every decision; tracksCd says which ones it looks at again.
func decideTrackedCd(p config.Policy, lead LeadRules, m mode.Mode, a Action, base Decision) Decision {
	if !tracksCd(a, base) {
		return base
	}
	prefix, sep, tail, dir := trackedCd(a.Target, a.Shell)
	if dir == "" {
		return base
	}
	parts, uncertain := readShellParts(tail, a.Shell)
	if !trackableCdTail(tail, parts) {
		return base
	}
	scoped := a
	scoped.Target, scoped.Cwd, scoped.cdRead = tail, dir, true
	cwd := scoped
	cwd.Cwd = a.Cwd
	original := Evaluate(p, lead, m, cwd)
	moved := Evaluate(p, lead, m, scoped)
	if d, ok := cdPathDeny(original, moved); ok {
		return d
	}
	if base.Kind == Allow || len(a.Reads) == 0 || uncertain || needsReview(parts) {
		return base
	}
	if moved.Kind != Allow || cdCanContinue(sep, tail) && original.Kind != Allow ||
		!listedCdReads(p, lead, m, scoped, parts) || cdPrefixAsks(p, a, prefix) {
		return base
	}
	return Decision{Kind: Allow, Mode: m, Rule: RuleTaskRead, Reason: "a path the task lists under Read from the new directory"}
}

// tracksCd reports whether decideTrackedCd looks again at a decision: one of
// an exec line that is judged neither as written, nor after a tracked cd, nor
// as a whole, whose decision is no deny, or a deny of the role sandbox or of
// plan mode.
func tracksCd(a Action, base Decision) bool {
	if a.Kind != "exec" || a.asWritten || a.cdRead || a.wholeLine {
		return false
	}
	return base.Kind != Deny || base.Rule == "role sandbox" || base.Rule == "mode plan"
}

// cdPathDeny returns the first of decisions that is a deny of a path: a
// protected, state, Windows name, read or write deny, of the lead or not.
func cdPathDeny(decisions ...Decision) (Decision, bool) {
	for _, d := range decisions {
		rule := strings.TrimPrefix(d.Rule, "lead: ")
		if d.Kind == Deny && (rule == RuleProtected || rule == RuleState || rule == "windows name" ||
			strings.HasPrefix(rule, "read ") || strings.HasPrefix(rule, "write ")) {
			return d, true
		}
	}
	return Decision{}, false
}

// cdCanContinue reports whether the tail can run after the cd failed: a
// later list separator can run another read after a failed cd even when the
// first read was guarded by &&.
func cdCanContinue(sep, tail string) bool {
	return sep != "&&" || strings.ContainsAny(tail, ";\n") || strings.Contains(tail, "||")
}

// cdPrefixAsks reports whether a policy rule asks for the whole line, its cd,
// or the cd's words without quotes.
func cdPrefixAsks(p config.Policy, a Action, prefix string) bool {
	literalPrefix := strings.Join(strings.Fields(strings.ReplaceAll(prefix, "'", "")), " ")
	for _, target := range []string{a.Target, prefix, literalPrefix} {
		part := a
		part.Target = target
		if rule, ok := firstRule(p, a, part); ok && rule.Decision == Ask {
			return true
		}
	}
	return false
}

// trackedCd reads a literal leading directory change. Only shell blanks
// separate its words. CR and Unicode spaces stay in the word.
func trackedCd(line, shell string) (prefix, sep, tail, dir string) {
	end := strings.IndexAny(line, "&;\n")
	if end < 0 || shell == "windows" {
		return
	}
	sep = line[end : end+1]
	if sep == "&" {
		if !strings.HasPrefix(line[end:], "&&") {
			return
		}
		sep = "&&"
	}
	prefix = strings.Trim(line[:end], " \t")
	tail = strings.Trim(line[end+len(sep):], " \t\n")
	words := strings.FieldsFunc(prefix, func(r rune) bool { return r == ' ' || r == '\t' })
	if tail == "" || len(words) < 2 || len(words) > 3 || !cdCommand(words, shell) {
		return
	}
	dir = resolveCdDir(words[len(words)-1], shell)
	return
}

// cdCommand reports whether words, two or three of them, are a cd that
// trackedCd follows: cd DIR or cd -- DIR, and in PowerShell cd DIR, sl DIR,
// Set-Location DIR or Set-Location -LiteralPath DIR.
func cdCommand(words []string, shell string) bool {
	if shell != "powershell" {
		return words[0] == "cd" && (len(words) == 2 || words[1] == "--")
	}
	switch strings.ToLower(words[0]) {
	case "set-location":
		return len(words) == 2 || strings.EqualFold(words[1], "-LiteralPath")
	case "cd", "sl":
		return len(words) == 2
	}
	return false
}

func resolveCdDir(word, shell string) string {
	path, quoted := strings.CutPrefix(word, "'")
	if quoted {
		var closed bool
		path, closed = strings.CutSuffix(path, "'")
		if !closed {
			return ""
		}
	}
	body, ok := cdDirBody(path)
	if !ok || !plainCdDir(path, body, shell, quoted) {
		return ""
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return ""
	}
	return resolved
}

// cdDirBody returns the part of an absolute cd folder after its root: on
// Windows after the drive, which must not lead to a number, and elsewhere the
// whole path, which starts with a single slash. ok is false for any other path.
func cdDirBody(path string) (body string, ok bool) {
	if runtime.GOOS != "windows" {
		return path, strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "//")
	}
	if len(path) < 3 || !windowsDrive.MatchString(path) || path[2] != '/' && path[2] != '\\' {
		return "", false
	}
	body = strings.TrimLeft(path[2:], "/\\")
	return body, !isNumber(body[:min(1, len(body))])
}

// plainCdDir reports whether a cd folder names the same folder for Go and the
// shell: plain name characters, no .., and an absolute path.
func plainCdDir(path, body, shell string, quoted bool) bool {
	// Outside Windows a backslash is part of a name for Go and the shells but
	// a separator for PowerShell, so the two would name different folders.
	if runtime.GOOS != "windows" && strings.Contains(path, "\\") || shell != "powershell" && !quoted && strings.Contains(path, "\\") {
		return false
	}
	if strings.ContainsFunc(body, notCdDirRune) || slices.Contains(strings.Split(pathutil.Slashes(body), "/"), "..") {
		return false
	}
	return filepath.IsAbs(path)
}

// notCdDirRune reports a character that a folder trackedCd follows must not have.
func notCdDirRune(c rune) bool {
	return (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') && (c < '0' || c > '9') &&
		!strings.ContainsRune("/\\._-", c)
}

// trackableCdTail limits the recheck to direct commands so that another
// directory change, a wrapper or Git keeps the whole-line decision.
func trackableCdTail(tail string, parts []string) bool {
	if len(parts) == 0 || strings.ContainsAny(tail, "\r#`") || strings.Contains(tail, "\\\n") {
		return false
	}
	raw := rawExecParts(tail)
	if len(raw) != len(parts) {
		return false
	}
	for i, part := range raw {
		if !trackableCdPart(part, parts[i]) {
			return false
		}
	}
	return true
}

// trackableCdPart reports whether one command of the tail, raw as written and
// part as parsed, is a direct command that is no cd, wrapper or Git and does
// not move Git's or the program's folder.
func trackableCdPart(raw, part string) bool {
	words, parsed := strings.Fields(raw), strings.Fields(part)
	if len(words) == 0 || len(parsed) == 0 || !namedPowerShell.MatchString(words[0]) ||
		!strings.EqualFold(words[0], parsed[0]) {
		return false
	}
	name := ProgramName(words[0])
	switch name {
	case "cd", "chdir", "pushd", "popd", "set-location", "sl", "push-location", "pop-location", "git":
		return false
	}
	if slices.Contains(wrapperNames, name) {
		return false
	}
	for _, word := range commandWords(part)[1:] {
		if strings.HasPrefix(word, "--work-tree") || strings.HasPrefix(word, "--git-dir") ||
			strings.HasPrefix(word, "-C") && name != "grep" && name != "rg" {
			return false
		}
	}
	return true
}

func listedCdReads(p config.Policy, lead LeadRules, m mode.Mode, a Action, parts []string) bool {
	if !literalCdLine(a, parts) {
		return false
	}
	for _, part := range parts {
		if !listedCdRead(p, lead, m, a, part) {
			return false
		}
	}
	return true
}

// literalCdLine reports whether the line's words are the ones the shell
// passes on: in PowerShell outside Windows, no capital in its arguments.
func literalCdLine(a Action, parts []string) bool {
	// The existing word parser splits on Unicode whitespace. Use text where
	// its blanks agree with the shell's.
	if strings.ContainsFunc(a.Target, func(c rune) bool { return c != '\t' && c != '\n' && (c < ' ' || c > '~') }) ||
		strings.Contains(a.Target, "!") {
		return false
	}
	if a.Shell != "powershell" {
		for i, raw := range rawExecParts(a.Target) {
			if !literalCdReadWords(raw, commandWords(parts[i])) {
				return false
			}
		}
		return true
	}
	if runtime.GOOS == "windows" {
		return true
	}
	_, args := nextShellWord(a.Target)
	return args == strings.ToLower(args)
}

// listedCdRead reports whether part is a named read command whose relative
// paths, one at least, are all listed under the task's Read.
func listedCdRead(p config.Policy, lead LeadRules, m mode.Mode, a Action, part string) bool {
	words := commandWords(part)
	if words[0] != strings.ToLower(words[0]) || !readOnlyCommand(part) {
		return false
	}
	targets, reason := judgedTargets(p, lead, m, a, part)
	if reason != "" || !explicitCdReadPaths(words) {
		return false
	}
	listed := false
	for _, target := range targets {
		if filepath.IsAbs(target) {
			continue
		}
		if pathutil.IsAbs(target) || strings.Contains(target, ":") ||
			a.Shell == "powershell" && isNumber(target[:min(1, len(target))]) {
			return false
		}
		if !taskReadWord(a, target, searchable(p, lead, a)) {
			return false
		}
		listed = true
	}
	return listed
}

// Check every shell word, including option values and search patterns.
func literalCdReadWords(raw string, parsed []string) bool {
	words, closed := shellWords(raw)
	if !closed || len(words) != len(parsed) {
		return false
	}
	for i, word := range words {
		if word.text != parsed[i] {
			return false
		}
		for j := 0; j < len(word.text); j++ {
			c := word.text[j]
			if !word.quoted[j] && (strings.IndexByte("*?[]^~$<>(){}", c) >= 0 || j == 0 && c == '=') {
				return false
			}
		}
	}
	return true
}

// For commands with an implicit search root, establish that they actually
// name a path. An argument consumed by an option may leave the root implicit.
func explicitCdReadPaths(words []string) bool {
	name, args := words[0], words[1:]
	switch name {
	case "find":
		for _, word := range args {
			if strings.HasPrefix(word, "-newer") || word == "-anewer" || word == "-cnewer" || word == "-samefile" {
				return false
			}
		}
	case "ls", "du", "tree", "get-childitem":
		noValueFlags := map[string]string{"ls": "1aAdFhlLRrtS", "du": "ahHklLmsx", "tree": "adfighlpqstux"}
		for _, word := range args {
			if word == "--" && name != "get-childitem" {
				return true
			}
			if strings.HasPrefix(word, "-") && strings.Trim(word[1:], noValueFlags[name]) != "" {
				return false
			}
		}
	}
	return true
}

// maxCdFolders bounds the folders cdFolders follows; a line whose cds can lead
// to more is outside, so the person decides.
const maxCdFolders = 16

// cdFolders returns the folders other than the one the command starts in that
// the cd and pushd commands of a POSIX line can lead to, each one taken or
// failed in turn. A folder is absolute. ok is false when there are more
// than maxCdFolders. A cd whose folder the gate cannot read, such as cd - or
// cd "$d", adds none: its words are judged as operands already.
func cdFolders(a Action) (folders []string, ok bool) {
	start := a.Cwd
	if start == "" {
		start = a.Work
	}
	if start == "" {
		return nil, true
	}
	reached := []string{start}
	for _, part := range rawExecParts(a.Target) {
		folder, found := cdFolder(part)
		if !found {
			continue
		}
		for _, from := range reached {
			// cd reads .. from the folder's name; cd -P, and a relative path
			// after any cd, from the real folder that a symlink leads to. The
			// gate takes both.
			logical := folder
			if !filepath.IsAbs(logical) {
				logical = filepath.Join(from, logical)
			}
			for _, next := range []string{filepath.Clean(logical), resolvedTarget(physicalJoin(from, folder))} {
				if !slices.Contains(reached, next) {
					reached = append(reached, next)
				}
			}
		}
		if len(reached) > maxCdFolders+1 {
			return nil, false
		}
	}
	return reached[1:], true
}

// cdFolder returns the folder that a part changes to when it is a cd or pushd
// whose folder the gate can read, with ~ expanded: the home folder for a cd
// alone.
func cdFolder(part string) (string, bool) {
	words := strings.Fields(commandAfterKeywords(part))
	if len(words) == 0 || words[0] != "cd" && words[0] != "pushd" {
		return "", false
	}
	folder := ""
	if i := slices.IndexFunc(words[1:], func(word string) bool { return !strings.HasPrefix(word, "-") || word == "-" }); i >= 0 {
		folder = words[i+1]
	}
	switch {
	case folder == "" && words[0] == "cd":
		folder = "~"
	case folder == "" || folder == "-" || strings.ContainsAny(folder, "$`\\*?[{"):
		return "", false
	}
	return expandHome(unquoted.Replace(strings.TrimRight(folder, ";&|)"))), true
}

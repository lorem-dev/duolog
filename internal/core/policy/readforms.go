package policy

import "strings"

// knownOperands reports whether the arguments of a checked read command use
// only known options. cmp compares exactly two files.
func knownOperands(name string, args []string) bool {
	return checkedOptions[name].known(args) && (name != "cmp" || len(args) == 2)
}

// namedReadTargets lists the paths of the read commands whose operands
// readCommandTargets does not read as a search's: pwd, Git, find, jq, and sed
// after a tracked cd. name is words[0] in lower case. ok is false for any
// other command.
func namedReadTargets(name string, words []string, cdRead bool) (targets []string, reason string, ok bool) {
	args := words[1:]
	switch name {
	case "pwd", "get-location":
		return nil, "", true
	case "git":
		targets, reason = gitTargets(args)
		return targets, reason, true
	case "sed":
		if !cdRead || !safeSed(words) {
			return nil, "", false
		}
		targets, reason = checkTargets(args[2:])
		return targets, reason, true
	case "find":
		for _, word := range args {
			if strings.HasPrefix(word, "-") && !isFindSymlinkOption(word) {
				break
			}
			if !strings.HasPrefix(word, "-") {
				targets = append(targets, word)
			}
		}
		targets, reason = checkTargets(targets)
		return targets, reason, true
	case "jq":
		files, _ := jqFiles(args)
		targets, reason = checkTargets(files)
		return targets, reason, true
	}
	return nil, "", false
}

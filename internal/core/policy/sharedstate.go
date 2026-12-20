package policy

import (
	"path/filepath"
	"runtime"
	"strings"

	"github.com/lorem-dev/duolog/internal/core/pathutil"
)

// sharedStateAccess says how a read from a linked worktree meets the main
// checkout's state: outside it, blocked, or the delegate's own task file.
type sharedStateAccess int

const (
	outsideSharedState sharedStateAccess = iota
	blockedSharedState
	ownTaskFile
)

// sharedReadAccess judges a read action against the main checkout's state:
// a Read tool path by its spelling from the hook, an exec operand by the
// access that readOperand found.
func sharedReadAccess(a Action) sharedStateAccess {
	if a.ReadPath != "" {
		return sharedStateRead(a, a.ReadPath, a.Target)
	}
	return a.sharedState
}

// stateReadDenied reports whether a read action names duolog state that the
// worker cannot read, in its own checkout or in the main checkout's.
func stateReadDenied(a Action) bool {
	access := sharedReadAccess(a)
	return access == blockedSharedState || access == outsideSharedState && stateReadAction(a)
}

// readOperand places an exec operand for policy matching and checks its
// original spelling against the main checkout's shared state.
func readOperand(a Action, shell, written string) Action {
	target := workTarget(a, written)
	return Action{Kind: "read", Target: target, Role: a.Role, Shell: shell, sharedState: sharedStateRead(a, written, target)}
}

// sharedStateRead identifies reads of the main checkout's state from another
// checkout. Windows drops trailing dots and spaces and reads a stream of a
// file, so .duolog. and .duolog::$DATA name .duolog there. The rules see
// that spelling after toolPath, so judge it too, on every host as foldCase
// does for case: a read that it judges differently is denied.
func sharedStateRead(a Action, written, target string) sharedStateAccess {
	access := sharedStateSpelling(a, written, target)
	onWindows, onWindowsTarget := windowsSpelling(written), windowsSpelling(target)
	if access == blockedSharedState || onWindows == written && onWindowsTarget == target {
		return access
	}
	if sharedStateSpelling(a, onWindows, onWindowsTarget) != access {
		return blockedSharedState
	}
	return access
}

// windowsSpelling returns name as Windows reads it: without a stream suffix
// or trailing dots and spaces in any part. See windowsTarget.
func windowsSpelling(name string) string {
	drive := windowsDrive.FindString(name)
	parts := strings.Split(strings.TrimPrefix(pathutil.Slashes(name), drive), "/")
	for i, part := range parts {
		if stream := strings.IndexByte(part, ':'); stream >= 0 && !strings.HasPrefix(part, "$") {
			part = part[:stream]
		}
		if part != "." && part != ".." {
			part = strings.TrimRight(part, ". ")
		}
		parts[i] = part
	}
	if spelling := drive + strings.Join(parts, "/"); spelling != pathutil.Slashes(name) {
		return spelling
	}
	return name
}

// sharedStateSpelling judges one spelling for sharedStateRead. Check both
// spellings so a link into or out of state grants no read.
func sharedStateSpelling(a Action, written, target string) sharedStateAccess {
	state, work, ok := linkedState(a, written)
	if !ok {
		return outsideSharedState
	}
	spelling := pathutil.Native(statePath(a.Work, a.Cwd, written))
	target = pathutil.Native(statePath(work, work, target))
	if !inSharedState(a, state, spelling, target) {
		return outsideSharedState
	}
	if a.TaskDir == "" || a.Search || runtime.GOOS != "windows" && strings.Contains(written, `\`) {
		return blockedSharedState
	}
	if ownTaskSpelling(a, state, written, spelling, target) {
		return ownTaskFile
	}
	return blockedSharedState
}

// linkedState returns the main checkout's resolved state folder and the
// resolved work root when a works in another checkout, one outside that
// folder: profile worktrees can live inside state and use the ordinary rules.
func linkedState(a Action, written string) (state, work string, ok bool) {
	if a.State == "" || a.Work == "" || written == "" || samePath(a.State, a.Work) {
		return "", "", false
	}
	main, work := pathutil.Resolved(a.State), pathutil.Resolved(a.Work)
	state = filepath.Join(main, ".duolog")
	if samePath(main, work) || within(state, work) {
		return "", "", false
	}
	return state, work, true
}

// inSharedState reports whether either spelling lies in the main checkout's
// state. Like StateRead, fold case for the deny even on hosts that can mount
// a case-insensitive filesystem.
func inSharedState(a Action, state, spelling, target string) bool {
	spelling = strings.ToLower(spelling)
	return within(strings.ToLower(state), strings.ToLower(target)) ||
		within(strings.ToLower(state), spelling) ||
		within(strings.ToLower(filepath.Join(a.State, ".duolog")), spelling)
}

// ownTaskSpelling accepts only the protocol's named files at the path
// delegate created. stateFile checks the original spelling, including every
// part below .duolog, for .., globs, symlinks and special files.
func ownTaskSpelling(a Action, state, written, spelling, target string) bool {
	name := filepath.Base(spelling)
	return (name == "task.md" || name == "answer.json") &&
		samePath(filepath.Dir(spelling), filepath.Clean(a.TaskDir)) &&
		samePath(filepath.Dir(filepath.Dir(target)), filepath.Join(state, "tasks")) &&
		stateFile(a.Work, a.Cwd, written) == statePlain
}

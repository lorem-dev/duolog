package policy

import (
	"fmt"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/lorem-dev/duolog/internal/core/config"
	"github.com/lorem-dev/duolog/internal/core/pathutil"
)

// ValidateRule exposes validateRule to the lead-rule import in app/gate, which
// must refuse a deny rule that Evaluate would refuse.
func ValidateRule(r config.Rule) error { return validateRule(r) }

// invalidPolicy returns the error of the first rule of the policy, and then
// of the lead's denies, that validateRule refuses, with the rule that Evaluate
// denies by. rule is empty when every rule is valid.
func invalidPolicy(p config.Policy, lead LeadRules) (reason, rule string) {
	for _, r := range p.Rules {
		if err := validateRule(r); err != nil {
			return err.Error(), "invalid policy"
		}
	}
	for _, r := range lead.Deny {
		if err := validateRule(r); err != nil {
			return err.Error(), "invalid lead policy"
		}
	}
	return "", ""
}

func validateRule(r config.Rule) error {
	if r.Match == "" {
		return fmt.Errorf("empty %s permission pattern", r.Action)
	}
	if r.ReadOnly && (r.Action != "mcp" || r.Decision != Allow) {
		return fmt.Errorf("read_only marks an mcp allow rule only, not %s %s %q", r.Decision, r.Action, r.Match)
	}
	switch r.Action {
	case "read", "write":
		for _, pattern := range expandBraces(r.Match) {
			if !doublestar.ValidatePattern(pathutil.Slashes(pattern)) {
				return fmt.Errorf("invalid %s permission pattern %q", r.Action, r.Match)
			}
		}
	case "exec", "net", "spawn", "unknown", "internal", "answer":
	case "mcp":
		for _, pattern := range expandBraces(r.Match) {
			if server, tool, ok := strings.Cut(pattern, "/"); !ok || server == "" || tool == "" {
				return fmt.Errorf("mcp permission pattern %q: write server/tool", r.Match)
			}
		}
	default:
		return fmt.Errorf("unknown permission action %q", r.Action)
	}
	return nil
}

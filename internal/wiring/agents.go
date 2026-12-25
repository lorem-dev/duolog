// Package wiring is the one place that knows every agent.
package wiring

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"time"

	"github.com/lorem-dev/duolog/internal/adapter/claude"
	"github.com/lorem-dev/duolog/internal/adapter/codex"
	configfile "github.com/lorem-dev/duolog/internal/adapter/config"
	"github.com/lorem-dev/duolog/internal/adapter/session"
	"github.com/lorem-dev/duolog/internal/app/delegate"
	"github.com/lorem-dev/duolog/internal/app/doctor"
	"github.com/lorem-dev/duolog/internal/app/hook"
	"github.com/lorem-dev/duolog/internal/app/install"
	"github.com/lorem-dev/duolog/internal/app/lead"
	"github.com/lorem-dev/duolog/internal/app/peer"
	"github.com/lorem-dev/duolog/internal/app/quota"
	"github.com/lorem-dev/duolog/internal/app/remember"
	"github.com/lorem-dev/duolog/internal/app/roster"
	agentsync "github.com/lorem-dev/duolog/internal/app/sync"
	"github.com/lorem-dev/duolog/internal/core/agent"
	"github.com/lorem-dev/duolog/internal/core/agentfile"
	"github.com/lorem-dev/duolog/internal/core/caps"
	"github.com/lorem-dev/duolog/internal/core/config"
)

// doctorAgents gives doctor the ports of each registered agent by name.
func doctorAgents() map[string]doctor.Agent {
	out := map[string]doctor.Agent{}
	for _, a := range Agents() {
		out[a.Facts.Name] = doctor.Agent{Trust: a.Trust, Installer: a.Installer, Caps: a.Caps}
	}
	return out
}

// Lead is what lead register and the hooks ask of an agent's lead session.
type Lead interface {
	lead.Lead
	hook.Lead
}

// Agent is one registered agent. Later ports add their fields here.
type Agent struct {
	Facts  agent.Descriptor
	Lead   Lead
	Events hook.Events
	// Worker runs this agent's workers.
	Worker delegate.Worker
	// ResetTime parses the time a limit message of this agent says the quota
	// returns, or gives a fallback; never the zero time.
	ResetTime func(text string, now time.Time) time.Time
	// Models resolves this agent's model names.
	Models delegate.ModelResolver
	// Login checks this agent's logins and gives its login commands.
	Login delegate.Login
	// Trust reads the agent's hook and folder trust. The app packages that
	// need less of it declare smaller interfaces that this one satisfies.
	Trust delegate.Trust
	// Installer writes the agent's hooks and skill. An agent whose Installer
	// also implements install.Plugins has a plugin that registers the same.
	Installer install.Installer
	// Sync reads and writes the agent's files for duolog sync; nil means the
	// agent takes no part in it.
	Sync agentfile.Format
	// Allow writes the agent's own allow rules for `duolog remember --native`;
	// nil means the agent has none.
	Allow remember.NativeAllow
	// Probe is how doctor checks the agent.
	Probe doctor.Probe
	// Tree guards a calibration tree for the agent's worker. It has the
	// methods of calibration.TreeGuard, which wiring cannot import.
	Tree TreeGuard
	// Pane opens the agent in a peer pane; nil means `peer open` refuses the
	// agent with "peer open: <agent> has no pane support". The texts of its
	// pane are Facts.Pane.
	Pane peer.PaneAgent
	// Quota gives the agent's quota reader, whose reads hand each identity
	// field of a reply to identity (nil for none). Nil means the agent has no
	// quota read: its reads fail, so its verdict is paid, and it gets no paid
	// pass.
	Quota func(identity IdentitySink) quota.Reader
	// Caps lists the agent's skills, plugins and MCP servers and takes the
	// servers of another agent for its workers.
	Caps Caps
}

// Caps is what the app packages ask of an agent's capabilities: delegate's
// Capabilities, and the smaller interfaces of doctor and roster.
type Caps interface {
	delegate.Capabilities
	doctor.Caps
	roster.Caps
}

// IdentitySink receives the identity fields of a quota reply, as
// quota.Reader.IdentitySink of internal/quota does.
type IdentitySink func(agent, kind string, raw []byte) error

func claudeQuota(identity IdentitySink) quota.Reader { return claude.Quota{IdentitySink: identity} }

func codexQuota(identity IdentitySink) quota.Reader { return codex.Quota{IdentitySink: identity} }

// QuotaDeps gives quota the reader of each registered agent that has one,
// with identity as their identity sink.
func QuotaDeps(identity IdentitySink) quota.Deps {
	d := quota.Deps{Agents: map[string]quota.Reader{}}
	for _, a := range Agents() {
		if a.Quota != nil {
			d.Agents[a.Facts.Name] = a.Quota(identity)
		}
	}
	return d
}

// TreeGuard is what an agent needs of a calibration tree: see
// calibration.TreeGuard, whose method set it repeats.
type TreeGuard interface {
	Prepare(dir string, environ func() ([]string, error)) error
	Check(dir string, environ []string) error
}

// Agents returns the registered agents in order: claude, then codex.
func Agents() []Agent {
	return []Agent{
		{Facts: claude.Facts, Lead: claude.Lead{}, Events: claude.Events{}, Worker: claude.Worker{}, ResetTime: claude.ResetTime, Models: claude.Resolver{}, Login: claude.Login{}, Trust: claude.Trust{}, Installer: claude.Installer{}, Sync: claude.Format{}, Allow: claude.NativeAllow{}, Probe: claude.Probe{}, Tree: claude.Tree{}, Pane: claude.Pane{}, Quota: claudeQuota, Caps: claude.Caps{}},
		{Facts: codex.Facts, Lead: codex.Lead{}, Events: codex.Events{}, Worker: codex.Worker{}, ResetTime: codex.ResetTime, Models: codex.Resolver{}, Login: codex.Login{}, Trust: codex.Trust{}, Installer: codex.Installer{}, Sync: codex.Format{}, Allow: codex.NativeAllow{}, Probe: codex.Probe{}, Tree: codex.Tree{}, Pane: codex.Pane{}, Quota: codexQuota, Caps: codex.Caps{}},
	}
}

// Claude's Installer is also its Plugins, and Codex's its Approvals; both
// read their own hooks for install --check. install asserts them.
var (
	_ install.Plugins   = claude.Installer{}
	_ install.Approvals = codex.Installer{}
	_ install.HookParts = claude.Installer{}
	_ install.HookParts = codex.Installer{}
	_ install.LeadEnv   = claude.Installer{}
)

// InstallDeps gives install the Installer of each registered agent, in order,
// and the lookup and runner for plugin setup. The command sets Release.
func InstallDeps() install.Deps {
	d := install.Deps{LeadWindow: leadWindow, Available: agentAvailable, RunPlugin: runPlugin}
	for _, a := range Agents() {
		d.Agents = append(d.Agents, install.Agent{Name: a.Facts.Name, Installer: a.Installer})
	}
	return d
}

// ConfiguredInstall returns d with the project skills folder that dirs names
// for each agent that has such a key (see configfile.ProjectSkillsDirs).
func ConfiguredInstall(d install.Deps, dirs map[string]string) install.Deps {
	agents := slices.Clone(d.Agents)
	for i, a := range agents {
		if c, ok := a.Installer.(codex.Installer); ok {
			agents[i].Installer = c.WithSkillsDir(dirs[a.Name])
		}
	}
	d.Agents = agents
	return d
}

// ServerEnvNames are the variables, beside duolog's own, that the lead's MCP
// server forwards to a delegate run it starts: env_passthrough and every
// agent's paid_runs env names of the config at root. A config that does not
// load gives the default env_passthrough.
func ServerEnvNames(root string) []string {
	cfg, err := configfile.Load(root, ConfigOptions())
	if err != nil {
		return config.DefaultEnvPassthrough(runtime.GOOS)
	}
	names := slices.Clone(cfg.EnvPassthrough)
	for _, paid := range cfg.PaidRuns.Agents {
		names = append(names, paid.Env...)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// WithServerEnv returns d with names forwarded by the MCP server table of
// each agent that writes such a list (see ServerEnvNames).
func WithServerEnv(d install.Deps, names []string) install.Deps {
	agents := slices.Clone(d.Agents)
	for i, a := range agents {
		if c, ok := a.Installer.(codex.Installer); ok {
			agents[i].Installer = c.WithEnvVars(names)
		}
	}
	d.Agents = agents
	return d
}

// HookEnv fills the Events and Lead of env.Agent, and the names and Caps of
// every registered agent. An agent that is not registered gets no Events or Lead,
// and every hook of it does nothing.
func HookEnv(env hook.Env) hook.Env {
	env.Agents = Names()
	if a, ok := Find(env.Agent); ok {
		env.Events, env.Lead = a.Events, a.Lead
		env.OneSessionPerProcess = a.Facts.OneSessionPerProcess
	}
	env.Caps = RosterCaps()
	env.InstallNote = func(root string) string {
		home, err := os.UserHomeDir()
		d, ok := projectInstall(root)
		if err != nil || !ok {
			return ""
		}
		return d.ProjectNote(root, home)
	}
	env.RefreshSkills = func(root string) string {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		line, _ := InstallDeps().RefreshSkills(root, home)
		return line
	}
	env.TrustSweep = func(root string, cfg *config.Config, environ []string) string {
		lines, _ := SweepWorktreeTrust(root, cfg, environ)
		return SweepLine(lines)
	}
	env.RestartNote = func(since time.Time) string {
		home, err := os.UserHomeDir()
		if err != nil || !InstallDeps().NewerThan(home, since) {
			return ""
		}
		return install.RestartNote
	}
	return env
}

// worktreeSweeper is the Trust of an agent that can give every linked
// worktree below a project root the trust of its main checkout: Codex's.
type worktreeSweeper interface {
	AdoptWorktrees(root string, environ []string) ([]string, error)
}

// SweepWorktreeTrust runs the worktree trust sweep of each agent that cfg
// enables and that has one, for the project at root and a process whose
// environment is environ. The lines say what changed; none means nothing did.
func SweepWorktreeTrust(root string, cfg *config.Config, environ []string) ([]string, error) {
	if cfg == nil {
		return nil, nil
	}
	var lines []string
	var errs []error
	for _, a := range Agents() {
		s, ok := a.Trust.(worktreeSweeper)
		if !ok || !cfg.AgentEnabled(a.Facts.Name) {
			continue
		}
		more, err := s.AdoptWorktrees(root, environ)
		lines = append(lines, more...)
		errs = append(errs, err)
	}
	return lines, errors.Join(errs...)
}

// SweepLine is the one line a lead's session start prints for the lines of
// SweepWorktreeTrust: the first, and how many more; "" for none.
func SweepLine(lines []string) string {
	switch len(lines) {
	case 0:
		return ""
	case 1:
		return "duolog: " + lines[0]
	}
	return fmt.Sprintf("duolog: %s; and %d more changes to Codex trust", lines[0], len(lines)-1)
}

// projectInstall returns the install deps with the project skills folders
// that the config files under root set, read as duolog install reads them for
// the root it writes to. ok is false, and the deps are the plain ones, when
// the key cannot be read.
func projectInstall(root string) (install.Deps, bool) {
	dirs, err := configfile.ProjectSkillsDirs(root, Descriptors())
	if err != nil {
		return InstallDeps(), false
	}
	return WithServerEnv(ConfiguredInstall(InstallDeps(), dirs), ServerEnvNames(root)), true
}

// installCheck is doctor's InstallCheck: the project and user installs,
// compared with the folders the config at root selects.
func installCheck(root, home string) []string {
	d, _ := projectInstall(root)
	return d.StaleLines(root, home)
}

// leadCompact is doctor's LeadCompact: the lead's compact window in the
// project at root, as install --check reports it.
func leadCompact(root, home string) string {
	d, _ := projectInstall(root)
	return d.LeadLine(root, home)
}

// statusLineLine is doctor's StatusLineLine: the Claude status line in the
// project at root, when it is the person's or they turned duolog's off.
func statusLineLine(root, home string) string {
	d, _ := projectInstall(root)
	return d.StatusLineLine(root, home)
}

// claudePlugin is doctor's ClaudePlugin: whether the duolog plugin, which
// carries the Claude pane mod, is enabled for a Claude lead at root, as the
// Claude Installer's Enabled reads it from duolog's own environment.
func claudePlugin(root, home string) bool {
	on, err := claude.Installer{}.Enabled(root, home, os.Environ())
	return err == nil && on
}

// RosterCaps gives each registered agent's Caps by name, as roster takes them.
func RosterCaps() map[string]roster.Caps {
	out := map[string]roster.Caps{}
	for _, a := range Agents() {
		out[a.Facts.Name] = a.Caps
	}
	return out
}

// ScanCaps lists what agent has for duolog's own environment, and marks each
// MCP server of its config files with whether a worker of another registered
// agent could borrow it: the first reason one of them gives, or bridgeable.
// dirs names the project skills folder of an agent that has one; a nil map
// keeps the default.
func ScanCaps(ctx context.Context, agent, root string, dirs map[string]string) (caps.Inventory, error) {
	a, ok := Find(agent)
	if !ok {
		return caps.Inventory{Agent: agent, Unknown: true}, nil
	}
	if c, ok := a.Caps.(codex.Caps); ok {
		a.Caps = c.WithSkillsDir(dirs[agent])
	}
	inv, err := a.Caps.Scan(ctx, root, os.Environ())
	if err != nil || inv.Unknown {
		return inv, err
	}
	why := func(s caps.Server) string {
		for _, other := range Agents() {
			if other.Facts.Name == agent {
				continue
			}
			if reason := other.Caps.Refusal(root, s, os.Environ()); reason != "" {
				return reason
			}
		}
		return ""
	}
	inv.Items = caps.Mark(inv.Items, a.Caps.Servers(root, os.Environ()), why)
	return inv, nil
}

// init gives the session registry the variables in which the registered
// agents name a command's session, so that ResolveLead reads them as hints.
func init() { session.SessionEnvNames = SessionEnvNames() }

// SessionEnvNames returns every registered agent's SessionEnv names, in
// registry order.
func SessionEnvNames() []string {
	var names []string
	for _, a := range Agents() {
		names = append(names, a.Facts.SessionEnv...)
	}
	return names
}

// Find returns the registered agent called name.
func Find(name string) (Agent, bool) {
	for _, a := range Agents() {
		if a.Facts.Name == name {
			return a, true
		}
	}
	return Agent{}, false
}

// Names returns the names of the registered agents, in order.
func Names() []string {
	all := Agents()
	names := make([]string, len(all))
	for i, a := range all {
		names[i] = a.Facts.Name
	}
	return names
}

// Descriptors returns the facts of the registered agents, in order.
func Descriptors() []agent.Descriptor {
	all := Agents()
	facts := make([]agent.Descriptor, len(all))
	for i, a := range all {
		facts[i] = a.Facts
	}
	return facts
}

// ConfigOptions is what config loading needs of the registry.
func ConfigOptions() configfile.LoadOptions {
	return configfile.LoadOptions{Agents: Descriptors()}
}

// NativeAgents returns the registered agents in order, as `remember --native`
// writes for them.
func NativeAgents() []remember.Agent {
	all := Agents()
	agents := make([]remember.Agent, len(all))
	for i, a := range all {
		agents[i] = remember.Agent{Name: a.Facts.Name, Allow: a.Allow}
	}
	return agents
}

// SyncFormats returns the sync format of each registered agent that has one.
func SyncFormats() agentsync.Formats {
	formats := agentsync.Formats{}
	for _, a := range Agents() {
		if a.Sync != nil {
			formats[a.Facts.Name] = a.Sync
		}
	}
	return formats
}

// delegateAgents builds the ports of delegate.Deps.Agents from the registry.
func delegateAgents() map[string]delegate.Agent {
	out := map[string]delegate.Agent{}
	for _, a := range Agents() {
		d := delegate.Agent{
			Worker: a.Worker, Models: a.Models, Login: a.Login, Trust: a.Trust, Caps: a.Caps,
			GeneratedImages: a.Facts.Name == codex.Facts.Name,
		}
		if a.Quota != nil {
			// The gate reads through the same port, bound to the account's
			// identity; delegate only learns that the agent has one.
			d.Quota = a.Quota(nil)
		}
		out[a.Facts.Name] = d
	}
	return out
}

// peerModels builds the model resolvers of peer.Deps from the registry.
func peerModels() map[string]peer.ModelResolver {
	out := map[string]peer.ModelResolver{}
	for _, a := range Agents() {
		out[a.Facts.Name] = a.Models
	}
	return out
}

// peerPanes builds the pane support of peer.Deps from the registry. An agent
// with no Pane keeps its texts and has a nil Agent.
func peerPanes() map[string]peer.PaneSupport {
	out := map[string]peer.PaneSupport{}
	for _, a := range Agents() {
		out[a.Facts.Name] = peer.PaneSupport{Agent: a.Pane, Facts: a.Facts.Pane}
	}
	return out
}

// resetTime parses a limit message of the named agent; an unknown agent gets
// no parse.
func resetTime(name, text string, now time.Time) time.Time {
	for _, a := range Agents() {
		if a.Facts.Name == name {
			return a.ResetTime(text, now)
		}
	}
	return now.Add(time.Hour)
}

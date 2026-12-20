package config

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

type Config struct {
	SkillTests     string                 `yaml:"skill_tests" jsonschema_description:"Cross-model skill testing preference: ask before each change, always test, or never test; defaults to ask." jsonschema:"enum=ask,enum=always,enum=never"`
	Coauthors      Coauthors              `yaml:"coauthors" jsonschema_description:"Commit co-author templates for workers; enabled by default."`
	Version        int                    `yaml:"version" jsonschema_description:"Configuration format version; defaults to 1."`
	Wire           Wire                   `yaml:"wire" jsonschema_description:"Task and message encoding and size limits; defaults suit the file bus."`
	Limits         Limits                 `yaml:"limits" jsonschema_description:"Worker and session limits: resumable sessions per lead, live sessions per account by measured tier and in all, and the slot wait."`
	Models         map[string]Model       `yaml:"models" jsonschema_description:"Model aliases and their prices, which drive estimates and admission of paid runs; defaults include the eight vendor families."`
	Roles          map[string]Role        `yaml:"roles" jsonschema_description:"Named task routes; overrides merge by role and field into the eleven defaults."`
	Sessions       Sessions               `yaml:"sessions" jsonschema_description:"Thread lifetime limits; defaults close large or idle threads."`
	Policy         Policy                 `yaml:"policy" jsonschema_description:"Permission rules constrained by the lead; defaults ask for unmatched actions."`
	Capabilities   Capabilities           `yaml:"capabilities" jsonschema_description:"Missing capability handling; defaults read skills and let the lead handle tools."`
	Sync           Sync                   `yaml:"sync" jsonschema_description:"Settings for generating agent and skill files; automatic sync defaults to true."`
	EnvPassthrough []string               `yaml:"env_passthrough" jsonschema_description:"Environment variables passed to workers; defaults include native OS login and agent config directories, not API keys. A free run drops names that bill per token even when listed; only paid_runs.<agent>.allow lets them through."`
	Workers        Workers                `yaml:"workers" jsonschema_description:"What Claude workers and peers inherit from the person's own settings."`
	Lead           Lead                   `yaml:"lead" jsonschema_description:"What duolog adds to the person's own lead session; compact notes are on by default."`
	Rex            Rex                    `yaml:"rex" jsonschema_description:"Terminal capture and startup settings; defaults to 20 lines and 120 seconds."`
	Learning       Learning               `yaml:"learning" jsonschema_description:"Learning mode: task classes, classification rules, ladders and priors; off by default."`
	Telemetry      Telemetry              `yaml:"telemetry" jsonschema_description:"Local telemetry that never leaves the machine; on by default. User level, except that a project may turn off its own events."`
	Calibration    Calibration            `yaml:"calibration" jsonschema_description:"Project calibration caps and task filters; calibration runs only when the person asks the lead for it."`
	WorkerModes    WorkerModes            `yaml:"worker_modes" jsonschema_description:"Native permission mode a delegate worker starts in, per role and model family; never above the lead's mode. User level, project layers may only lower. Absent means duolog's default flags."`
	PaidRuns       PaidRuns               `yaml:"paid_runs" jsonschema_description:"Paid runs per agent with a daily USD cap, and the share of each window used on workspace accounts; paid runs are off by default."`
	Balance        Balance                `yaml:"balance" jsonschema_description:"How quota reads and learned window rates are trusted: read age, interval size and the margin of a tier step up. The shared project config may only make these stricter."`
	Routing        Routing                `yaml:"routing" jsonschema_description:"How a new task picks between a role's agents beyond the ladder: balance subscriptions by pace, and the margin. The shared project config may only tighten these."`
	Agents         map[string]AgentSwitch `yaml:"agents" jsonschema_description:"Which registered agents may run tasks, one key per agent: claude, codex, ..."`
	// Notices names the keys that Load ignored or capped: values of a shared
	// layer, .duolog/config.yaml or a .duolog/config.local.yaml that Git
	// tracks, that would widen paid runs or session limits or lower model
	// prices, and session tiers above their defaults.
	Notices []ConfigNotice `yaml:"-" json:"-" jsonschema:"-"`
}

type Workers struct {
	InheritPlugins bool           `yaml:"inherit_plugins" jsonschema_description:"Let Claude workers and peers load every plugin enabled in the user and project settings; defaults to false, which turns them off except duolog's own, since each adds tokens to every request."`
	CompactWindow  string         `yaml:"compact_window" jsonschema_description:"Context size in tokens at which Claude workers and peers compact, set as CLAUDE_CODE_AUTO_COMPACT_WINDOW in their settings, and for the lead by duolog install in .claude/settings.local.json. auto, the default, takes it from compact_ladder by the Claude plan the quota read names; 0 leaves Claude's own default; otherwise 100000 to 1000000. Codex is not changed."`
	CompactLadder  map[string]int `yaml:"compact_ladder" jsonschema_description:"The window compact_window auto picks, by Claude plan (free, pro, max, ultra, team, business, enterprise or edu). Each value is 0 (Claude's own default) or 100000 to 1000000; a plan that is not listed, or one the read could not name, gets the smallest value above 0."`
}

// Window is the compact window in tokens for a Claude session on plan, 0 for
// none. With auto, a plan the ladder lists gets its value, 0 included; any
// other plan, or none ("" when the quota read could not name it), gets
// FallbackWindow, so that it never runs to Claude's own default. An unset
// compact_window gives 0. The value is the one Load has checked.
func (w Workers) Window(plan string) int {
	if w.CompactWindow == "auto" {
		if n, ok := w.CompactLadder[plan]; ok {
			return n
		}
		return w.FallbackWindow()
	}
	n, _ := strconv.Atoi(w.CompactWindow)
	return n
}

// FallbackWindow is the window auto gives a plan that compact_ladder does not
// list: the smallest value above 0 in the ladder, 0 when it holds none.
func (w Workers) FallbackWindow() int {
	least := 0
	for _, n := range w.CompactLadder {
		if n > 0 && (least == 0 || n < least) {
			least = n
		}
	}
	return least
}

// ValidCompactWindow reports whether n is 0 or within the compact window bounds.
func ValidCompactWindow(n int) bool {
	return n == 0 || n >= MinCompactWindow && n <= MaxCompactWindow
}

// Compact window bounds in tokens, for workers.compact_window.
const (
	MinCompactWindow = 100000
	MaxCompactWindow = 1000000
)

// Lead holds what duolog adds to the person's own lead session.
type Lead struct {
	CompactNotes bool `yaml:"compact_notes" jsonschema_description:"Help the lead keep its delegation state through compaction: the PreCompact hook asks Claude to keep the open peers, open asks, branches and pull requests in the summary and lists the live peers, and the session start after a compaction lists them again. Defaults to true."`
	// FreshSessionHint is the context size from which a Claude lead is
	// reminded to offer a fresh lead session; 0 turns the reminder off.
	FreshSessionHint int `yaml:"fresh_session_hint" jsonschema_description:"Context size in tokens from which a Claude lead between pieces of work is reminded to offer the person a fresh lead session, and again each further 100000 tokens; 0 turns it off, defaults to 200000. duolog only reminds: it never starts or closes a session. Only the user config and a local config of your own may set it; the shared project config may not." jsonschema:"minimum=0"`
	// Notify turns on the alerts that call the person back; nil is true.
	Notify *bool `yaml:"notify,omitempty" jsonschema_description:"Alert the person when something waits for them: a desktop notice when an ask only they can answer is filed and when a run started from the MCP delegate tool ends failed, needing input or handed back, and a terminal notice when a Claude lead's turn ends with news. The notice line in the lead stays either way. Defaults to true. Only the user config and a local config of your own may set it; the shared project config may not."`
}

// Notifies says whether lead.notify leaves the alerts on.
func (l Lead) Notifies() bool { return l.Notify == nil || *l.Notify }

// Coauthors holds the commit co-author settings. In YAML the templates sit
// beside enabled, one key per agent: "one key per agent: claude, codex, ...".
type Coauthors struct {
	Enabled bool `yaml:"enabled" jsonschema_description:"Record worker changes and offer commit co-author lines; defaults to true."`
	// Templates is the co-author template by agent name, with {name} and
	// {model}.
	Templates map[string]string `yaml:"-" jsonschema:"-"`
}

// UnmarshalYAML reads enabled and one template per agent.
func (c *Coauthors) UnmarshalYAML(node *yaml.Node) error {
	return decodeFlat(node, "coauthors", func(key string, value *yaml.Node) error {
		if key == "enabled" {
			return value.Decode(&c.Enabled)
		}
		var template string
		if err := value.Decode(&template); err != nil {
			return err
		}
		if c.Templates == nil {
			c.Templates = map[string]string{}
		}
		c.Templates[key] = template
		return nil
	})
}

// MarshalYAML writes enabled, then each template in agent name order.
func (c Coauthors) MarshalYAML() (any, error) {
	out := &yaml.Node{Kind: yaml.MappingNode}
	if err := addKey(out, "enabled", c.Enabled); err != nil {
		return nil, err
	}
	for _, name := range slices.Sorted(maps.Keys(c.Templates)) {
		if err := addKey(out, name, c.Templates[name]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// AgentSwitch turns one registered agent on or off. An unset Enabled means
// the agent's default, which the embedded defaults give.
type AgentSwitch struct {
	Enabled *bool `yaml:"enabled" jsonschema_description:"Whether this agent may run tasks; the built-in agents default to true and any other registered agent to false."`
	// SkillsDir is read for the agents whose descriptor names a default
	// project skills folder (agent.ConfigFacts.SkillsDir); the schema offers
	// it for those agents only.
	SkillsDir *string `yaml:"skills_dir,omitempty" jsonschema_description:"Folder of this agent's project skills, relative to the project root and written with slashes; user scope is not affected. Defaults to .agents/skills for Codex."`
}

// AgentEnabled reports whether the agent is registered and switched on. A
// config without the agents section, one that was not loaded, enables every
// agent.
func (c *Config) AgentEnabled(name string) bool {
	if c.Agents == nil {
		return true
	}
	s, ok := c.Agents[name]
	return ok && s.Enabled != nil && *s.Enabled
}

// AgentRegistered reports whether Load registered the agent, or true for a
// config that was not loaded.
func (c *Config) AgentRegistered(name string) bool {
	if c.Agents == nil {
		return true
	}
	_, ok := c.Agents[name]
	return ok
}

// AgentSwitchedOff reports whether the agent is registered and
// agents.<name>.enabled is false: it runs nothing, and duolog reads neither
// its quota nor its budget.
func (c *Config) AgentSwitchedOff(name string) bool {
	return c.AgentRegistered(name) && !c.AgentEnabled(name)
}

type Target struct {
	Agent  string `yaml:"agent" jsonschema_description:"Agent that runs this target; the default depends on the role." jsonschema:"enum=claude,enum=codex"`
	Model  string `yaml:"model" jsonschema_description:"Model alias from models, or a deliberate gpt- or claude- version pin; defaults by role."`
	Effort string `yaml:"effort" jsonschema_description:"Requested reasoning effort; defaults by role and is capped by the lead when routed." jsonschema:"enum=low,enum=medium,enum=high,enum=xhigh,enum=max,enum=ultra"`
}

type Role struct {
	Use      Target `yaml:"use" jsonschema_description:"Preferred agent, model and effort; defaults depend on the role."`
	Fallback Target `yaml:"fallback" jsonschema_description:"Alternative target when the preferred agent is unavailable; defaults use the other vendor."`
	Sandbox  string `yaml:"sandbox" jsonschema_description:"Maximum file access for the role; defaults to read-only for reviews and workspace-write for edits." jsonschema:"enum=read-only,enum=workspace-write"`
	Context  string `yaml:"context" jsonschema_description:"Project instruction scope; defaults to project for code work and minimal for small tasks." jsonschema:"enum=minimal,enum=project"`
	Session  string `yaml:"session" jsonschema_description:"Thread reuse policy; defaults to fresh except plan, debug and debug_hard, which resume." jsonschema:"enum=fresh,enum=resume"`
	Balance  *bool  `yaml:"balance,omitempty" jsonschema_description:"Whether pace balancing may move this role to its fallback; defaults to true. false keeps the role on use unless that agent is unavailable or out of quota."`
}

// Balanced reports whether pace balancing may move the role to its fallback.
// An unset balance means true.
func (r Role) Balanced() bool { return r.Balance == nil || *r.Balance }

type Wire struct {
	MaxSummaryBytes int `yaml:"max_summary_bytes" jsonschema_description:"Maximum summary size in bytes; defaults to 200."`
	MaxLineBytes    int `yaml:"max_line_bytes" jsonschema_description:"Maximum bus message size in bytes; defaults to 512."`
	InlineMaxBytes  int `yaml:"inline_max_bytes" jsonschema_description:"Maximum task and Read file bytes sent inline to worker stdin; defaults to 65536."`
}

type Limits struct {
	ManualOnlyModels []string `yaml:"manual_only_models" jsonschema_description:"Model aliases requiring explicit manual permission; defaults to fable and astra."`
	MaxLiveSessions  int      `yaml:"max_live_sessions" jsonschema_description:"Maximum live resumable sessions per lead and agent; defaults to 1 and excludes fresh runs. The account session limits apply too, and the lower one wins."`
	SelfMaxReadFiles int      `yaml:"self_max_read_files" jsonschema_description:"Maximum files for work handled by the lead on a provider limit; defaults to 3."`
	SelfMaxReadLines int      `yaml:"self_max_read_lines" jsonschema_description:"Maximum lines for work handled by the lead on a provider limit; defaults to 200."`
	// The account session limits count running workers and open peer panes
	// of every lead and project together.
	MaxTotalSessions   int          `yaml:"max_total_sessions" jsonschema_description:"Most live sessions of all agents together: running workers and open peer panes of every lead and project; defaults to 10. The shared project config may only lower it." jsonschema:"minimum=1"`
	SessionsByTier     SessionTiers `yaml:"sessions_by_tier" jsonschema_description:"Most live sessions per agent by its measured subscription tier; defaults to 3, 5 and 10. Only the user config may raise a tier above its default; every other config may only lower it. Raising one tier does not raise the next."`
	SessionWaitSeconds int          `yaml:"session_wait_seconds" jsonschema_description:"Seconds a delegation waits for a free session slot, first come first served; defaults to 60. The shared project config may only lower it." jsonschema:"minimum=0"`
	// WorkerTimeoutMinutes bounds every worker run of a delegation; a
	// delegation may ask for less, never more.
	WorkerTimeoutMinutes int `yaml:"worker_timeout_minutes" jsonschema_description:"Minutes a delegate worker may run before duolog stops it, for every run of a delegation; defaults to 30, at most 1440. A delegation may ask for less with --worker-timeout or worker_timeout_minutes, never more. The shared project config may only lower it." jsonschema:"minimum=1,maximum=1440"`
}

// Worker run limits in minutes, for limits.worker_timeout_minutes.
const (
	DefaultWorkerTimeoutMinutes = 30
	MaxWorkerTimeoutMinutes     = 24 * 60
)

// WorkerTimeout is the longest a delegate worker may run: the configured
// minutes, or DefaultWorkerTimeoutMinutes when none are set.
func (l Limits) WorkerTimeout() time.Duration {
	minutes := l.WorkerTimeoutMinutes
	if minutes <= 0 {
		minutes = DefaultWorkerTimeoutMinutes
	}
	return time.Duration(minutes) * time.Minute
}

type Model struct {
	Agent     string  `yaml:"agent" jsonschema_description:"Vendor agent for this alias; defaults to claude or codex according to the family." jsonschema:"enum=claude,enum=codex"`
	Family    string  `yaml:"family" jsonschema_description:"Codex model family used to resolve the newest visible version; absent for Claude aliases."`
	PricedFor string  `yaml:"priced_for" jsonschema_description:"Version whose prices are recorded; the prices drive estimates and admission of paid runs against the daily cap."`
	Input     float64 `yaml:"input" jsonschema_description:"Input price in USD per million tokens; defaults to the recorded vendor price."`
	Cached    float64 `yaml:"cached" jsonschema_description:"Cached input price in USD per million tokens; defaults to the recorded vendor price."`
	Output    float64 `yaml:"output" jsonschema_description:"Output price in USD per million tokens; defaults to the recorded vendor price."`
	Note      string  `yaml:"note" jsonschema_description:"Optional price caveat shown with estimates; empty unless the vendor has a special rate."`
}

type Sessions struct {
	ResumeMaxInputTokens int `yaml:"resume_max_input_tokens" jsonschema_description:"Cumulative input tokens before starting a new thread; defaults to 150000."`
	IdleCloseMinutes     int `yaml:"idle_close_minutes" jsonschema_description:"Minutes of inactivity before closing a thread; defaults to 30."`
}

type Policy struct {
	OnUnmatched             string `yaml:"on_unmatched" jsonschema_description:"Decision for an action with no matching rule; defaults to ask." jsonschema:"enum=allow,enum=deny,enum=ask"`
	AskTimeoutSeconds       int    `yaml:"ask_timeout_seconds" jsonschema_description:"Seconds to wait for a permission answer a lead can give; defaults to 120, at most 120."`
	PersonAskTimeoutSeconds int    `yaml:"person_ask_timeout_seconds" jsonschema_description:"Seconds to wait for a permission answer only the person can give; defaults to 600, at most 600."`
	Rules                   []Rule `yaml:"rules" jsonschema_description:"Permission rules for actions and paths; defaults allow routine work and deny sensitive operations."`
}

type Rule struct {
	Action   string   `yaml:"action" jsonschema_description:"Action type matched by this rule, such as read, write, exec, net or mcp (match server/tool)."`
	Match    string   `yaml:"match" jsonschema_description:"Glob expression selecting paths or commands; ** matches all paths."`
	Decision string   `yaml:"decision" jsonschema_description:"Permission result for a matching rule; deny takes precedence over allow." jsonschema:"enum=allow,enum=deny,enum=ask"`
	Roles    []string `yaml:"roles" jsonschema_description:"Roles to which the rule applies; an omitted list applies to every role."`
	// ReadOnly marks the MCP tools an allow rule names as tools that only
	// read, so a worker at level plan or in a read-only role may run them.
	ReadOnly bool `yaml:"read_only,omitempty" jsonschema_description:"For an mcp allow rule only: the tools it names only read, so a worker at level plan or in a read-only role may run them too."`
	// Under anchors a path rule of a lead imported for a worker in another
	// checkout; config files never set it. A relative Under is the path of
	// the worker's project inside the lead's project, put before a target
	// inside the work root. An absolute Under is the work root, before which
	// a target is put for an absolute selector.
	Under string `yaml:"-" json:"-" jsonschema:"-"`
}

type Capabilities struct {
	OnMissing           MissingCapabilities `yaml:"on_missing" jsonschema_description:"Fallback for each missing capability kind; defaults to read_source for skills and lead_first for tools."`
	Hints               map[string]string   `yaml:"hints" jsonschema_description:"One-line guidance keyed by capability name; defaults to an empty map."`
	OnAuthFailure       string              `yaml:"on_auth_failure" jsonschema_description:"What happens when a worker cannot sign in to its agent or to an MCP server; defaults to login_then_lead, which runs the agent's login once and hands the task to the lead when that fails." jsonschema:"enum=login_then_lead,enum=lead,enum=fail"`
	LoginTimeoutSeconds int                 `yaml:"login_timeout_seconds" jsonschema_description:"Seconds to wait for a login the person must finish; defaults to 180."`
	MCPTools            map[string][]string `yaml:"mcp_tools" jsonschema_description:"Tools a bridged MCP server offers the worker, keyed by server name; a server not listed is bridged whole. Defaults to an empty map."`
}

type MissingCapabilities struct {
	Skill  string `yaml:"skill" jsonschema_description:"Handling for a missing skill; defaults to read_source to read its SKILL.md."`
	MCP    string `yaml:"mcp" jsonschema_description:"Handling for a missing MCP server; defaults to lead_first. bridge hands the lead's server, with its credentials, to the worker for one run." jsonschema:"enum=lead_first,enum=bridge,enum=reroute,enum=refuse"`
	Plugin string `yaml:"plugin" jsonschema_description:"Handling for a missing plugin; defaults to lead_first."`
}

type Sync struct {
	Auto   bool      `yaml:"auto" jsonschema_description:"Update generated files from hooks after choosing a direction; defaults to true."`
	Agents AgentSync `yaml:"agents" jsonschema_description:"Model, effort and frontmatter translation for agent files; defaults map vendor families."`
	Skills SkillSync `yaml:"skills" jsonschema_description:"Frontmatter translation for skill files; defaults preserve all keys."`
}

type AgentSync struct {
	ModelMap      map[string]string   `yaml:"model_map" jsonschema_description:"Claude-to-Codex alias mapping; defaults map fable, opus, sonnet and haiku to astra, sol, terra and luna."`
	ModelRows     []map[string]string `yaml:"model_rows" jsonschema_description:"Model aliases that stand for one another across agents, one row per model with a key per agent; model_map rows are added to them. A pair that model_map and model_rows map differently fails to load."`
	DefaultEffort map[string]string   `yaml:"default_effort" jsonschema_description:"Effort per Claude alias when absent; defaults to high for fable and opus, medium for sonnet, low for haiku."`
	EffortMap     map[string]string   `yaml:"effort_map" jsonschema_description:"Effort translation between agents; defaults preserve levels except ultra becomes max."`
	CodexName     string              `yaml:"codex_name" jsonschema_description:"Agent naming strategy, keep or underscore; defaults to keep."`
	DropKeys      []string            `yaml:"drop_keys" jsonschema_description:"Agent frontmatter keys explicitly discarded; defaults to color."`
	Overrides     map[string]Target   `yaml:"overrides" jsonschema_description:"Per-agent model and effort overrides; defaults to an empty map."`
}

type SkillSync struct {
	DropKeys []string `yaml:"drop_keys" jsonschema_description:"Skill frontmatter keys explicitly discarded; defaults to an empty list."`
}

type AutoAnswer struct {
	Match  string `yaml:"match" jsonschema_description:"Text in a peer question to match, in list order."`
	Answer string `yaml:"answer" jsonschema_description:"Option label to select; trust and persistent approval grants are refused."`
}

// SafeAutoAnswer refuses labels that grant trust or bypass future approvals.
func SafeAutoAnswer(answer string) bool {
	answer = strings.ToLower(strings.TrimSpace(answer))
	return answer != "" && !strings.HasPrefix(answer, "trust") && !strings.Contains(answer, "trust this folder") && !strings.Contains(answer, "without asking") &&
		!strings.HasPrefix(answer, "yes, and don't ask") && !strings.HasPrefix(answer, "always")
}

type Rex struct {
	StuckNotifyMinutes  int          `yaml:"stuck_notify_minutes" jsonschema_description:"Minutes an unanswered peer question waits before one notification from peer wait; defaults to 5. Zero disables reminders." jsonschema:"minimum=0"`
	AutoAnswers         []AutoAnswer `yaml:"auto_answers" jsonschema_description:"Ordered question and option rules; replaces defaults, and an empty list disables them. Defaults to continuing without trusting Codex hooks."`
	CaptureLines        int          `yaml:"capture_lines" jsonschema_description:"Terminal lines captured to inspect state; defaults to 20. Answers are read from files."`
	StartTimeoutSeconds int          `yaml:"start_timeout_seconds" jsonschema_description:"Seconds to wait for terminal startup; defaults to 120."`
}

// MCPToolRules turns capabilities.mcp_tools into gate allows: the tools a
// person listed for a server are the ones a worker may call without asking.
// They add to the policy rules, like learned rules, and a deny still wins.
func MCPToolRules(tools map[string][]string) []Rule {
	servers := make([]string, 0, len(tools))
	for server := range tools {
		servers = append(servers, server)
	}
	slices.Sort(servers)
	var rules []Rule
	for _, server := range servers {
		for _, tool := range tools[server] {
			if strings.TrimSpace(tool) != "" {
				rules = append(rules, Rule{Action: "mcp", Match: server + "/" + tool, Decision: "allow"})
			}
		}
	}
	return rules
}

// LearnedFile holds the allow rules a person approved during work with
// `duolog remember`. It is a separate file because a YAML layer replaces the
// whole rule list, and remembered commands must add to the project's rules.
const LearnedFile = "learned.yaml"

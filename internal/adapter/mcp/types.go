// Package mcp is duolog's stdio MCP server for a Claude lead. It speaks the
// protocol and nothing else: every tool calls App, which cmd/duolog
// implements with the same functions as the CLI commands.
package mcp

import "context"

// ServerName is the server's name in Claude's config, and the tool names it
// serves.
const (
	ServerName    = "duolog"
	ToolDelegate  = "delegate"
	ToolPeer      = "peer"
	ToolAnswerAsk = "answer_ask"
	ToolStatus    = "status"
)

// AllowedTools are the Claude permission entries install adds. answer_ask is
// never among them: the lead's guard or the person decides it.
var AllowedTools = []string{"mcp__duolog__delegate", "mcp__duolog__peer", "mcp__duolog__status"}

// AnswerAskTool is the Claude name of answer_ask, as the lead's guard sees it.
const AnswerAskTool = "mcp__duolog__answer_ask"

// Task is a task file as data: the five sections in their fixed order.
type Task struct {
	Goal   string   `json:"goal"`
	Read   []string `json:"read,omitempty"`
	Write  []string `json:"write,omitempty"`
	Limits []string `json:"limits,omitempty"`
	Run    []string `json:"run,omitempty"`
	Check  []string `json:"check,omitempty"`
}

// DelegateInput is the delegate tool's input.
type DelegateInput struct {
	Action         string   `json:"action,omitempty"` // "run" (default) or "result"
	Role           string   `json:"role,omitempty"`
	Task           *Task    `json:"task,omitempty"`
	TaskPath       string   `json:"task_path,omitempty"` // for result
	Use            string   `json:"use,omitempty"`
	Needs          []string `json:"needs,omitempty"`
	Wait           *bool    `json:"wait,omitempty"` // nil waits; false returns after admission resolves or waits
	SkipPreflight  bool     `json:"skip_preflight,omitempty"`
	TimeoutMinutes int      `json:"timeout_minutes,omitempty"` // how long the call waits
	// WorkerTimeoutMinutes is how long each worker run may take, cut to
	// limits.worker_timeout_minutes; 0 takes that limit.
	WorkerTimeoutMinutes int  `json:"worker_timeout_minutes,omitempty"`
	Force                bool `json:"force,omitempty"` // start a worker for a small task too
	// Worktree is the checkout to run in, or to find a result's task path
	// in: a path, or a name under .worktrees, as for peer open.
	Worktree string `json:"worktree,omitempty"`
}

// BlockedCheck is a Check command that the gate would not allow the worker to
// run. Decision is ask or deny.
type BlockedCheck struct {
	Command  string `json:"command"`
	Decision string `json:"decision"`
	Reason   string `json:"reason,omitempty"`
	Remember string `json:"remember,omitempty"` // for ask: what the person may run to approve it
}

// Waits reports whether the call waits for the run: unless it says wait false.
func (in DelegateInput) Waits() bool { return in.Wait == nil || *in.Wait }

// RunHere is a run here answer as data. Mode is "self" or "subagent".
type RunHere struct {
	Mode   string `json:"mode"`
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
	Task   string `json:"task"`
}

// DelegateOutput is the delegate tool's result.
// DelegateOutput.State is running, done, needs, run_here, failed or lost.
type DelegateOutput struct {
	State      string   `json:"state"`
	WaitReason string   `json:"wait_reason,omitempty"` // admission wait; no worker has started yet
	ID         string   `json:"id,omitempty"`          // the run's id, to call again while it runs
	TaskPath   string   `json:"task_path"`
	Done       *bool    `json:"done,omitempty"` // the worker's own word; set once it answered
	Summary    string   `json:"summary,omitempty"`
	Decisions  []string `json:"decisions,omitempty"`
	Files      []string `json:"files,omitempty"`       // files the worker reports changed
	Diffstat   string   `json:"diffstat,omitempty"`    // git's shortstat of those files
	Answer     string   `json:"answer,omitempty"`      // the CLI's result line
	AnswerPath string   `json:"answer_path,omitempty"` // the result record
	RunHere    *RunHere `json:"run_here,omitempty"`
	Needs      []string `json:"needs,omitempty"`
	// Blocked lists the Check commands a preflight stopped the run for;
	// SkippedChecks the Check lines that were not read as a command.
	Blocked       []BlockedCheck `json:"blocked,omitempty"`
	SkippedChecks []string       `json:"skipped_checks,omitempty"`
}

// PeerInput is the peer tool's input.
type PeerInput struct {
	Action         string `json:"action"` // open|send|wait|answer|status|close|list
	ID             string `json:"id,omitempty"`
	Role           string `json:"role,omitempty"`
	Worktree       string `json:"worktree,omitempty"` // for open: path or name under .worktrees
	Task           *Task  `json:"task,omitempty"`
	Option         string `json:"option,omitempty"`
	Reason         string `json:"reason,omitempty"`
	TimeoutMinutes int    `json:"timeout_minutes,omitempty"`
}

// Ask is an open permission ask, with the number duolog allow/deny takes.
type Ask struct {
	N          int64  `json:"ask"`
	From       string `json:"from"`
	Summary    string `json:"summary"`
	PersonOnly bool   `json:"person_only,omitempty"`
}

// PeerRow is one live peer.
type PeerRow struct {
	ID    string `json:"id"`
	Role  string `json:"role"`
	Agent string `json:"agent"`
	State string `json:"state"`
	Task  string `json:"task,omitempty"`
	// WorkRoot is the checkout that holds the peer's tasks.
	WorkRoot string `json:"work_root,omitempty"`
}

// PeerOutput is the peer tool's result.
type PeerOutput struct {
	ID         string    `json:"id,omitempty"`
	State      string    `json:"state,omitempty"`
	Line       string    `json:"line,omitempty"` // the CLI's line
	Question   string    `json:"question,omitempty"`
	OpenAsks   []Ask     `json:"open_asks,omitempty"`
	Report     string    `json:"report,omitempty"` // first lines of the report file
	ReportPath string    `json:"report_path,omitempty"`
	RunHere    *RunHere  `json:"run_here,omitempty"`
	TaskPath   string    `json:"task_path,omitempty"`
	Peers      []PeerRow `json:"peers,omitempty"` // list
}

// AnswerAskInput is the answer_ask tool's input.
type AnswerAskInput struct {
	Ask      int64  `json:"ask"`
	Decision string `json:"decision"` // allow or deny
	Reason   string `json:"reason,omitempty"`
}

// AnswerAskOutput is the answer_ask tool's result.
type AnswerAskOutput struct {
	Line string `json:"line"`
}

// Delegation is one detached delegation, running or finished.
type Delegation struct {
	TaskPath   string `json:"task_path"`
	Role       string `json:"role"`
	State      string `json:"state"`
	WaitReason string `json:"wait_reason,omitempty"`
	AnswerPath string `json:"answer_path"`
	// WorkRoot is the checkout the run worked in; task_path is relative to it.
	WorkRoot string `json:"work_root,omitempty"`
}

// StatusOutput is the status tool's result.
type StatusOutput struct {
	Peers       []PeerRow    `json:"peers"`
	OpenAsks    []Ask        `json:"open_asks"`
	Delegations []Delegation `json:"delegations"`
	Load        string       `json:"load,omitempty"`
	Quota       string       `json:"quota,omitempty"`
}

// App is what the tools call. An error is shown to the lead as the tool's
// isError text: it names the cause and the next step.
type App interface {
	Delegate(ctx context.Context, in DelegateInput) (DelegateOutput, error)
	Peer(ctx context.Context, in PeerInput) (PeerOutput, error)
	AnswerAsk(ctx context.Context, in AnswerAskInput) (AnswerAskOutput, error)
	Status(ctx context.Context) (StatusOutput, error)
}

// SchemaBudgetBytes caps the compact JSON of all four tool definitions.
const SchemaBudgetBytes = 2600

// MaxWaitMinutes caps timeout_minutes for delegate and peer wait.
const MaxWaitMinutes = 10

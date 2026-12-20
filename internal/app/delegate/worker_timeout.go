package delegate

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/lorem-dev/duolog/internal/core/config"
	"github.com/lorem-dev/duolog/internal/core/run"
)

// workerLimit is how long each worker run of a delegation may take.
type workerLimit struct {
	// Limit is the run limit; Config is limits.worker_timeout_minutes.
	Limit, Config time.Duration
	// Asked is the request when it set Limit, below Config; Cut is a request
	// above Config that was cut to it. At most one of them is set.
	Asked, Cut time.Duration
}

// resolveWorkerLimit is the run limit of a delegation: the requested minutes
// when they are below limits.worker_timeout_minutes, else that limit. A
// request of 0 or less asks for none.
func resolveWorkerLimit(cfg *config.Config, requestedMinutes int) workerLimit {
	l := workerLimit{Config: cfg.Limits.WorkerTimeout()}
	l.Limit = l.Config
	requested := time.Duration(max(requestedMinutes, 0)) * time.Minute
	switch {
	case requested == 0:
	case requested < l.Config:
		l.Limit, l.Asked = requested, requested
	case requested > l.Config:
		l.Cut = requested
	}
	return l
}

// notice is the line that tells the lead its request was cut; "" when it was
// not.
func (l workerLimit) notice() string {
	if l.Cut == 0 {
		return ""
	}
	return fmt.Sprintf("worker timeout %s cut to %s (limits.worker_timeout_minutes)", minutes(l.Cut), minutes(l.Config))
}

// withLimitNotice is notices with the line of a cut request after them, in a
// new slice.
func withLimitNotice(notices []string, l workerLimit) []string {
	out := append([]string(nil), notices...)
	if n := l.notice(); n != "" {
		out = append(out, n)
	}
	return out
}

// interruptedLine is the line of an interrupted worker run and its error: for
// a run stopped at its limit, the error that names the limit and how to raise
// it; for any other interruption, err as it is.
func interruptedLine(role string, l workerLimit, result run.Result, err error) (string, error) {
	if timedOut, timeoutErr := l.timeoutErr(result, err); timedOut {
		return "role " + role + " " + oneLine(timeoutErr.Error()), timeoutErr
	}
	return "role " + role + " interrupted", err
}

// timeoutErr names the limit that stopped a worker run, and how to raise it,
// around err, the runner's deadline error, and reports true. Any other error
// is returned as it is, with false. The result keeps its run.CodeTimeout.
func (l workerLimit) timeoutErr(result run.Result, err error) (bool, error) {
	if result.ErrorCode != run.CodeTimeout || !errors.Is(err, context.DeadlineExceeded) {
		return false, err
	}
	how := fmt.Sprintf("raise limits.worker_timeout_minutes (at most %d) in your user config for longer runs", config.MaxWorkerTimeoutMinutes)
	switch {
	case l.Asked > 0:
		how = fmt.Sprintf("this delegation asked for %s; ask for up to %s with --worker-timeout or worker_timeout_minutes", minutes(l.Asked), minutes(l.Config))
	case l.Cut > 0:
		how = fmt.Sprintf("the %s asked for was cut to it; %s", minutes(l.Cut), how)
	}
	return true, fmt.Errorf("worker stopped at its %s run limit; %s: %w", minutes(l.Limit), how, err)
}

// minutes writes d as whole minutes, as the config and the MCP field take
// them, or as a duration when it is not a whole number of minutes.
func minutes(d time.Duration) string {
	if d < time.Minute || d%time.Minute != 0 {
		return d.String()
	}
	return fmt.Sprintf("%dm", d/time.Minute)
}

// ClampMinutes bounds a requested run limit to 0 (none) through the highest
// limit the config takes, so that any request stays a valid flag value and
// is cut like any other request above the person's limit.
func ClampMinutes(n int) int {
	return min(max(n, 0), config.MaxWorkerTimeoutMinutes)
}

// RequestMinutes is a requested run limit in whole minutes, rounded up, as
// Options.WorkerTimeoutMinutes takes it; 0 for none.
func RequestMinutes(d time.Duration) int {
	if d <= 0 {
		return 0
	}
	if d > config.MaxWorkerTimeoutMinutes*time.Minute {
		return config.MaxWorkerTimeoutMinutes
	}
	return int((d + time.Minute - 1) / time.Minute)
}

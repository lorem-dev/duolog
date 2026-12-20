package delegate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/lorem-dev/duolog/internal/adapter/workertest"
	"github.com/lorem-dev/duolog/internal/app/launch/launchtest"
	"github.com/lorem-dev/duolog/internal/core/config"
	corelaunch "github.com/lorem-dev/duolog/internal/core/launch"
	"github.com/lorem-dev/duolog/internal/core/run"
	"github.com/lorem-dev/duolog/internal/testbin"
)

// The run limit is limits.worker_timeout_minutes, 30 minutes when unset; a
// request below it is used and one above it is cut to it.
func TestResolveWorkerLimit(t *testing.T) {
	cases := []struct {
		name              string
		config, requested int
		limit, asked      time.Duration
		cut               time.Duration
		noticeHolds       string
		noticeIsAbsent    bool
		configLimitWants  time.Duration
	}{
		{name: "default", limit: 30 * time.Minute, noticeIsAbsent: true, configLimitWants: 30 * time.Minute},
		{name: "config raises it", config: 180, limit: 180 * time.Minute, noticeIsAbsent: true, configLimitWants: 180 * time.Minute},
		{name: "request below config", config: 60, requested: 20, limit: 20 * time.Minute, asked: 20 * time.Minute, noticeIsAbsent: true, configLimitWants: time.Hour},
		{name: "request at config", config: 60, requested: 60, limit: time.Hour, noticeIsAbsent: true, configLimitWants: time.Hour},
		{name: "request above config", config: 60, requested: 180, limit: time.Hour, cut: 3 * time.Hour, noticeHolds: "worker timeout 180m cut to 60m (limits.worker_timeout_minutes)", configLimitWants: time.Hour},
		{name: "request above default", requested: 120, limit: 30 * time.Minute, cut: 2 * time.Hour, noticeHolds: "cut to 30m", configLimitWants: 30 * time.Minute},
		{name: "negative request takes config", config: 45, requested: -1, limit: 45 * time.Minute, noticeIsAbsent: true, configLimitWants: 45 * time.Minute},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := &config.Config{Limits: config.Limits{WorkerTimeoutMinutes: c.config}}
			l := resolveWorkerLimit(cfg, c.requested)
			if l.Limit != c.limit || l.Asked != c.asked || l.Cut != c.cut || l.Config != c.configLimitWants {
				t.Fatalf("%+v", l)
			}
			if n := l.notice(); c.noticeIsAbsent != (n == "") || !strings.Contains(n, c.noticeHolds) {
				t.Fatalf("notice %q", n)
			}
		})
	}
}

// The limit reaches the spec of every worker run of a delegation: the first
// run and the fallback after its quota ended.
func TestWorkerTimeoutReachesEveryRun(t *testing.T) {
	cases := []struct {
		name              string
		config, requested int
		want              time.Duration
		cut               bool
	}{
		{"default", 0, 0, 30 * time.Minute, false},
		{"config raises it", 240, 0, 240 * time.Minute, false},
		{"request below config", 240, 90, 90 * time.Minute, false},
		{"request above config", 60, 180, time.Hour, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			if c.config > 0 {
				h.cfg.Limits.WorkerTimeoutMinutes = c.config
			}
			h.limited()
			out, err := h.runWith("implement", Options{WorkerTimeoutMinutes: c.requested})
			if err != nil {
				t.Fatal(out.Line, err)
			}
			h.requireCalls(2)
			for i, s := range h.calls {
				if s.Timeout != c.want {
					t.Fatalf("run %d: Timeout = %s, want %s", i, s.Timeout, c.want)
				}
			}
			if got := strings.Contains(out.Line, "cut to"); got != c.cut {
				t.Fatalf("line %q: cut notice %v, want %v", out.Line, got, c.cut)
			}
		})
	}
}

// A run stopped at its limit keeps run.CodeTimeout, starts no fallback, and
// its error names the limit and how to raise it.
func TestWorkerTimeoutErrorNamesLimit(t *testing.T) {
	cases := []struct {
		name      string
		requested int
		wants     []string
	}{
		{"config limit", 0, []string{"30m run limit", "limits.worker_timeout_minutes", "at most 1440"}},
		{"asked limit", 10, []string{"10m run limit", "asked for 10m", "up to 30m", "--worker-timeout", "worker_timeout_minutes"}},
		{"cut limit", 120, []string{"30m run limit", "120m asked for was cut", "limits.worker_timeout_minutes"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			h.results = []run.Result{{Interrupted: true, ErrorCode: run.CodeTimeout}}
			h.errs = []error{context.DeadlineExceeded}
			seen, opts := h.observed()
			opts.WorkerTimeoutMinutes = c.requested
			out, err := h.runWith("implement", opts)
			h.requireCalls(1)
			if err == nil || !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("err %v", err)
			}
			for _, want := range c.wants {
				if !strings.Contains(err.Error(), want) || !strings.Contains(out.Line, want) {
					t.Errorf("error %q or line %q lacks %q", err, out.Line, want)
				}
			}
			if len(*seen) != 1 || (*seen)[0].ErrorCode != run.CodeTimeout {
				t.Fatalf("%+v", *seen)
			}
		})
	}
	// Any other interruption keeps its own error.
	h := newHarness(t)
	h.results = []run.Result{{Interrupted: true}}
	h.errs = []error{context.Canceled}
	if _, err := h.run("implement"); err == nil || strings.Contains(err.Error(), "run limit") {
		t.Fatalf("cancel: %v", err)
	}
}

// The runner stops a worker that runs past a tiny limit, and the run is a
// timeout.
func TestWorkerTimeoutStopsLongRun(t *testing.T) {
	for _, agent := range []string{"claude", "codex"} {
		t.Run(agent, func(t *testing.T) {
			s := run.Spec{TaskDir: t.TempDir(), Cwd: t.TempDir(), Stdin: []byte("task\n"), Timeout: 200 * time.Millisecond}
			s.Route.Agent, s.Route.Model, s.Route.Sandbox = agent, "sonnet", "read-only"
			if agent == "codex" {
				s.Route.Model = "luna"
			}
			testbin.Install(t, agent, testbin.Scenario{SleepMS: 20000})
			worker := workertest.For(agent)
			p, err := workerEnv(launchtest.Build, corelaunch.ProcessInput{Agent: agent, Variant: corelaunch.Free, Config: &config.Config{}, Environ: os.Environ(), Launch: worker.Launch(s)})
			if err != nil {
				t.Fatal(err)
			}
			s.Process = &p
			start := time.Now()
			r, err := worker.Run(context.Background(), s)
			if elapsed := time.Since(start); elapsed > 10*time.Second {
				t.Fatalf("run took %s past a %s limit", elapsed, s.Timeout)
			}
			if r.ErrorCode != run.CodeTimeout || !r.Interrupted || !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("%+v %v", r, err)
			}
			l := workerLimit{Limit: s.Timeout, Config: s.Timeout}
			if line, wrapped := interruptedLine("implement", l, r, err); !strings.Contains(line, fmt.Sprintf("%s run limit", s.Timeout)) || !errors.Is(wrapped, context.DeadlineExceeded) {
				t.Fatalf("%q %v", line, wrapped)
			}
		})
	}
}

// A CLI duration becomes whole minutes, rounded up.
func TestRequestMinutes(t *testing.T) {
	for d, want := range map[time.Duration]int{0: 0, -time.Minute: 0, time.Second: 1, 90 * time.Minute: 90, 2 * time.Hour: 120, 90*time.Minute + time.Second: 91} {
		if got := RequestMinutes(d); got != want {
			t.Errorf("RequestMinutes(%s) = %d, want %d", d, got, want)
		}
	}
}

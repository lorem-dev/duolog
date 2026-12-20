package main

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lorem-dev/duolog/internal/adapter/mcp"
	"github.com/lorem-dev/duolog/internal/app/delegate"
)

// --worker-timeout reaches the delegation's options; without it the options
// ask for none, and a negative one is refused before any run.
func TestDelegateWorkerTimeoutFlag(t *testing.T) {
	isolatedRouteConfig(t)
	t.Chdir(t.TempDir())
	t.Setenv("DUOLOG_DEPTH", "")
	var got delegate.Options
	ran := 0
	testDeps(t).RunDelegate = func(_ context.Context, r delegate.Request) (delegate.Outcome, error) {
		got = r.Options
		ran++
		return delegate.Outcome{Line: "done=true"}, nil
	}
	for _, c := range []struct {
		args []string
		want int
	}{
		{nil, 0},
		{[]string{"--worker-timeout", "2h"}, 120},
		{[]string{"--worker-timeout", "90m"}, 90},
	} {
		got = delegate.Options{}
		out, e := executeBusCommand(t, append([]string{"delegate", "implement", "--task", "task.md"}, c.args...)...)
		if e != nil || out != "done=true\n" || got.WorkerTimeoutMinutes != c.want {
			t.Fatalf("%v: %q %v, WorkerTimeoutMinutes %d, want %d", c.args, out, e, got.WorkerTimeoutMinutes, c.want)
		}
	}
	out, e := executeBusCommand(t, "delegate", "implement", "--task", "task.md", "--worker-timeout", "-5m")
	if e == nil || ran != 3 || !strings.Contains(out, "--worker-timeout") {
		t.Fatal(out, e, ran)
	}
}

// The MCP field reaches the detached run's options as --worker-timeout,
// for a call that waits and for one with wait false.
func TestMCPDelegateWorkerTimeoutReachesRun(t *testing.T) {
	for _, wait := range []bool{true, false} {
		d, _, _ := mcpDelegateProject(t)
		shortWait(t, time.Minute)
		argv := startInProcess(t, d)
		var got []delegate.Options
		d.RunDelegate = func(_ context.Context, r delegate.Request) (delegate.Outcome, error) {
			got = append(got, r.Options)
			return delegate.Outcome{Line: "done=true"}, nil
		}
		w := wait
		in := mcp.DelegateInput{Role: "implement", Task: testTask, Wait: &w, WorkerTimeoutMinutes: 150, TimeoutMinutes: 2}
		if _, err := d.mcpDelegate(context.Background(), in); err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].WorkerTimeoutMinutes != 150 {
			t.Fatalf("wait %v: options %+v", wait, got)
		}
		if i := slices.Index(*argv, "--worker-timeout"); i < 0 || (*argv)[i+1] != "150m" {
			t.Fatalf("wait %v: argv %q", wait, *argv)
		}
	}
	// Without the field the run asks for no limit of its own.
	if a := mcpDelegateArgv("duolog", mcp.DelegateInput{Role: "implement"}, "t.md", "lead", "r.json"); slices.Contains(a, "--worker-timeout") {
		t.Fatalf("argv %q", a)
	}
}

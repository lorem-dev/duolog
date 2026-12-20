package delegate

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lorem-dev/duolog/internal/app/paidruns"
	"github.com/lorem-dev/duolog/internal/app/paidruns/paidrunstest"
	"github.com/lorem-dev/duolog/internal/core/account"
	"github.com/lorem-dev/duolog/internal/core/config"
	corelaunch "github.com/lorem-dev/duolog/internal/core/launch"
	"github.com/lorem-dev/duolog/internal/core/mode"
	"github.com/lorem-dev/duolog/internal/core/paidrules"
)

func TestKnownPlacementSkipsAccountAdmission(t *testing.T) {
	for _, scenario := range []string{"self", "in lead", "small task", "no agent"} {
		t.Run(scenario, func(t *testing.T) {
			h := newHarness(t)
			h.lead("codex", mode.Ask, "high")
			role := "plan"
			switch scenario {
			case "self":
				h.lead("claude", mode.Ask, "high")
			case "in lead":
				h.unavailable("claude")
			case "small task":
				role = "implement"
				h.cfg.Routing.SmallTaskFiles = 2
			case "no agent":
				h.unavailable("claude")
				h.unavailable("codex")
			}
			h.deps.PaidGate = func(*config.Config) (*paidruns.Gate, error) {
				t.Fatal("known placement opened the account gate")
				return nil, nil
			}
			old := paidruns.PaceRead
			t.Cleanup(func() { paidruns.PaceRead = old })
			paidruns.PaceRead = func(context.Context, corelaunch.Process) (account.Snapshot, error) {
				t.Fatal("known placement waited for quota")
				return account.Snapshot{}, nil
			}
			out, err := h.runWith(role, Options{AdmissionWait: func(reason string) {
				if reason != "" {
					t.Fatalf("known placement waited: %s", reason)
				}
			}})
			h.requireCalls(0)
			if scenario == "no agent" {
				if err == nil {
					t.Fatal("unavailable agents were accepted")
				}
			} else if err != nil || out.RunHere == nil {
				t.Fatalf("placement: %+v %v", out, err)
			}
		})
	}
}

// lowUsage reads a subscription with its weekly window at weekly percent and
// its five-hour window at 1%. It counts the reads in reads and checks that
// each runs under the read's wait reason.
func lowUsage(t *testing.T, weekly float64, reason *string, reads *int) func(context.Context, corelaunch.Process) (account.Snapshot, error) {
	return func(ctx context.Context, p corelaunch.Process) (account.Snapshot, error) {
		*reads++
		if *reason != "reading "+p.Agent+" quota" {
			t.Errorf("a quota read ran under %q", *reason)
		}
		s, err := paidrunstest.Subscription(ctx, p)
		s.Windows[0].UsedPercent, s.Windows[1].UsedPercent = 1, weekly
		return s, err
	}
}

// A fresh read of an account at 3% with no paid_runs cap set admits the
// worker at once: the reasons name the check and the read, never a wait for
// quota or a slot, and nothing waits.
func TestAdmissionWithLowUsageDoesNotWaitForQuota(t *testing.T) {
	h := newHarness(t)
	h.cfg.Routing.Balance = "off"
	h.lead("claude", mode.Ask, "high")
	if paidrules.OptedIn(h.cfg.PaidRuns, "codex") {
		t.Fatal("the test needs codex without a paid_runs cap")
	}
	var reason string
	var reasons []string
	reads := 0
	h.gate.Cache = paidrunstest.Cache(lowUsage(t, 3, &reason, &reads))
	h.gate.Wait = func(context.Context, time.Duration) error {
		t.Fatal("low usage waited")
		return nil
	}
	out, err := h.runWith("implement", Options{
		AdmissionWait: func(s string) { reason = s; reasons = append(reasons, s) },
		Waiting:       func(on bool) { t.Errorf("low usage waited for a slot: %v", on) },
	})
	if err != nil || out.RunHere != nil || reads == 0 {
		t.Fatalf("low usage: %+v %v, %d reads", out, err, reads)
	}
	h.requireCalls(1)
	want := []string{"checking codex admission", "reading codex quota", "checking codex admission", ""}
	if !slices.Equal(reasons, want) {
		t.Fatalf("reasons %q, want %q", reasons, want)
	}
}

// A task that does not fit a quota window is refused at once, without a
// wait: no reason ever says it waits for quota or a slot, and the lead's
// line names the window.
func TestAdmissionQuotaRefusalDoesNotWait(t *testing.T) {
	h := newHarness(t)
	h.cfg.Routing.Balance = "off"
	h.lead("claude", mode.Ask, "high")
	var reason string
	var reasons []string
	reads := 0
	h.gate.Cache = paidrunstest.Cache(lowUsage(t, 99, &reason, &reads))
	h.gate.Wait = func(context.Context, time.Duration) error {
		t.Fatal("a quota refusal waited")
		return nil
	}
	out, err := h.runWith("implement", Options{
		AdmissionWait: func(s string) { reason = s; reasons = append(reasons, s) },
		Waiting:       func(on bool) { t.Errorf("a quota refusal waited for a slot: %v", on) },
	})
	if err != nil || out.RunHere == nil || !strings.Contains(out.Line, "no window headroom") {
		t.Fatalf("quota refusal: %+v %v", out, err)
	}
	h.requireCalls(0)
	for _, r := range reasons {
		if strings.HasPrefix(r, "waiting for") {
			t.Fatalf("a quota refusal showed a wait: %q", reasons)
		}
	}
}

func TestAdmissionReportsReadAndSessionWaits(t *testing.T) {
	h := newHarness(t)
	h.cfg.Routing.Balance = "off"
	if _, err := h.run("implement"); err != nil {
		t.Fatal(err)
	}
	// Keep a live reservation occupying the only slot, then advance a fake
	// clock through the wait. The gate's admission decisions stay unchanged.
	h.cfg.Limits.MaxTotalSessions = 1
	held := h.held[0]
	held.ID = "busy-slot"
	if err := h.gate.Store.Update(context.Background(), func(st *paidruns.State) error {
		st.Reservations[held.ID] = held
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	h.gate.Now = func() time.Time { return now }
	var reason string
	var reasons []string
	var waiting []bool
	h.gate.Wait = func(context.Context, time.Duration) error {
		if !strings.Contains(reason, "session slot") {
			t.Fatalf("session queue has no reason: %q", reason)
		}
		now = now.Add(time.Minute)
		return nil
	}
	h.lead("claude", mode.Ask, "high")
	out, err := h.runWith("implement", Options{
		AdmissionWait: func(s string) { reason = s; reasons = append(reasons, s) },
		Waiting:       func(on bool) { waiting = append(waiting, on) },
	})
	if err != nil || out.RunHere == nil || reason != "" {
		t.Fatalf("after wait: %+v %v; reason %q", out, err, reason)
	}
	// The gate's cache still holds the first run's read: no read runs, and
	// the only wait is for the slot.
	want := []string{"checking codex admission", "waiting for a codex session slot", ""}
	if !slices.Equal(reasons, want) || !slices.Equal(waiting, []bool{true, false}) {
		t.Fatalf("wait callbacks: %q %v", reasons, waiting)
	}
}

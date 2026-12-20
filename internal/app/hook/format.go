package hook

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lorem-dev/duolog/internal/app/gate"
	"github.com/lorem-dev/duolog/internal/bus"
	"github.com/lorem-dev/duolog/internal/core/policy"
)

const (
	// showAll is the most messages one hook prints as lines.
	showAll = 5
	// showNewest is how many a hook prints when there are more than showAll.
	showNewest = 3
	// summaryRunes is the longest summary a line carries.
	summaryRunes = 80
)

// line is one short plain line for a message, in place of its JSON. An ask
// ends in how to answer it and, when it carries its wait, the seconds left at
// now before its asker is denied.
//
//	ask 15287 peer-x: exec go test ./...; duolog allow 15287 or duolog deny 15287, 95s left
//	ask 7 peer-x: exec cat ../x (person); the person runs duolog allow 7 or duolog deny 7 in a separate terminal, 95s left
//	status peer-x: pane closed
//	notice duolog/plugin: plugin offered
//	done 6 codex/review: finished
func line(m bus.Message, now time.Time) string {
	who := m.Ref
	if who == "" {
		who = m.From
	}
	s := cut(m.S, summaryRunes)
	switch m.K {
	case policy.Ask:
		n := strconv.FormatInt(m.N, 10)
		out := "ask " + n + " " + who + ": " + s
		answer := "duolog allow " + n + " or duolog deny " + n
		if m.P {
			out += " (person)"
			answer = "the person runs " + answer + separateTerminal
		}
		out += "; " + answer
		if left, ok := askLeft(m, now); ok {
			out += ", " + strconv.Itoa(left) + "s left"
		}
		return out
	case "status", "notice", "peer-idle", "peer-exit":
		return m.K + " " + who + ": " + s
	}
	kind := m.K
	if kind == "" {
		kind = "msg"
	}
	return kind + " " + strconv.FormatInt(m.N, 10) + " " + m.From + ": " + s
}

// expires reports whether an ask carries a time that gate.AskExpired can count
// from. Only such an ask is held for the next hook; one without it would show
// in every hook until an answer came, so it is shown once.
func expires(m bus.Message) bool {
	_, err := time.Parse(time.RFC3339Nano, m.T)
	return err == nil
}

// askLeft returns the whole seconds, rounded up, before the asker of m stops
// waiting at now. ok is false for an ask that does not carry its wait or time.
func askLeft(m bus.Message, now time.Time) (int, bool) {
	at, err := time.Parse(time.RFC3339Nano, m.T)
	if err != nil || m.W <= 0 {
		return 0, false
	}
	left := at.Add(time.Duration(m.W) * time.Second).Sub(now)
	return max(0, int((left+time.Second-1)/time.Second)), true
}

// cut joins the lines of s and keeps at most n characters, ending in ... when
// it cut.
func cut(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	runes := []rune(s)
	return string(runes[:n-3]) + "..."
}

// answeredAsks lists the numbers of the asks that have an allow or a deny.
func answeredAsks(dir string) (map[string]bool, error) {
	f, err := os.Open(filepath.Join(dir, "bus.ndjson"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	answered := map[string]bool{}
	input := bufio.NewReader(f)
	for {
		raw, err := input.ReadBytes('\n')
		var m bus.Message
		// A torn tail or a line of another shape holds no answer; the lines
		// after it still count.
		if json.Unmarshal(raw, &m) == nil && (m.K == policy.Allow || m.K == policy.Deny) {
			answered[m.Ref] = true
		}
		if err == io.EOF {
			return answered, nil
		}
		if err != nil {
			return answered, err
		}
	}
}

// entry is one bus line with its decoded message.
type entry struct {
	raw []byte
	m   bus.Message
}

// entries decodes lines; a line of another shape becomes a plain message.
func entries(lines [][]byte) (out []entry, asks bool) {
	for _, raw := range lines {
		var m bus.Message
		if json.Unmarshal(raw, &m) != nil {
			m = bus.Message{S: string(bytes.TrimSpace(raw))}
		}
		asks = asks || m.K == policy.Ask
		out = append(out, entry{raw, m})
	}
	return out, asks
}

// present turns the lines an earlier hook held and the lead's unread lines
// into the text of one hook and the lines to keep held. An ask that was
// answered or has expired is dropped: nobody can act on it. Every open ask is
// shown, and held, so that each later hook shows it again until it is answered
// or expires; one without a time to expire from is shown once. More than showAll other new messages show only the newest
// showNewest of them; the rest join the held lines. While any of those other
// lines is held, the text ends in one line that counts them.
func present(dir string, held, unread [][]byte, now time.Time) (text []byte, keep [][]byte) {
	return presentFor(dir, held, unread, now, false)
}

// separateTerminal is where the person answers an ask that only they may
// answer: the lead cannot, and its own session is refused.
const separateTerminal = " in a separate terminal"

// personHint is the line a Stop shows for a person-only ask the lead has not
// seen yet.
func personHint(n string) string {
	return "Ask " + n + " is the person's: tell the person to answer it with `duolog allow " + n + "` or `duolog deny " + n + "`" + separateTerminal + ", not inside this session. You cannot answer it and need not wait for it."
}

// presentFor is present for the prompt hooks, or for a Stop when stop is true.
// A Stop does not repeat an open person-only ask the lead was already shown:
// it stays held for the prompt hooks and blocks nothing. A person-only ask
// the lead has not seen is shown once, with personHint, and held.
func presentFor(dir string, held, unread [][]byte, now time.Time, stop bool) (text []byte, keep [][]byte) {
	old, oldAsks := entries(held)
	fresh, freshAsks := entries(unread)
	var answered map[string]bool
	if oldAsks || freshAsks {
		answered, _ = answeredAsks(dir)
	}
	closed := func(m bus.Message) bool {
		return gate.AskExpired(m) || answered[strconv.FormatInt(m.N, 10)]
	}
	var out bytes.Buffer
	asks, others := writeHeld(&out, old, closed, now, stop)
	shown, newlyHeld := capOthers(fresh, closed)
	asks = append(asks, writeShown(&out, shown, now, stop)...)
	others = append(others, newlyHeld...)
	// A Stop with nothing to show but the count of held notes would hold
	// every turn end with the same line; the prompt hooks still show it.
	if len(others) > 0 && (!stop || out.Len() != 0) {
		out.WriteString("and " + strconv.Itoa(len(others)) + " more: duolog inbox\n")
	}
	return out.Bytes(), append(asks, others...)
}

// writeHeld writes the open asks among the lines an earlier hook held, but
// for a Stop not those only the person may answer, and returns the asks to
// hold again and the other held lines.
func writeHeld(out *bytes.Buffer, old []entry, closed func(bus.Message) bool, now time.Time, stop bool) (asks, others [][]byte) {
	for _, e := range old {
		switch {
		case e.m.K != policy.Ask:
			others = append(others, e.raw)
		case !closed(e.m):
			if !stop || !e.m.P {
				out.WriteString(line(e.m, now) + "\n")
			}
			if expires(e.m) {
				asks = append(asks, e.raw)
			}
		}
	}
	return asks, others
}

// writeShown writes the new lines to show, then for a Stop the personHint
// of each person-only ask among them, and returns the asks to hold.
func writeShown(out *bytes.Buffer, shown []entry, now time.Time, stop bool) (asks [][]byte) {
	var hints []string
	for _, e := range shown {
		out.WriteString(line(e.m, now) + "\n")
		if stop && e.m.K == policy.Ask && e.m.P {
			hints = append(hints, personHint(strconv.FormatInt(e.m.N, 10)))
		}
		if e.m.K == policy.Ask && expires(e.m) {
			asks = append(asks, e.raw)
		}
	}
	for _, h := range hints {
		out.WriteString(h + "\n")
	}
	return asks
}

// capOthers drops closed asks from fresh and splits the rest into the lines
// to show and the lines to hold. An open ask is always shown: its asker waits
// for the lead. More than showAll other lines hold all but the newest
// showNewest of them.
func capOthers(fresh []entry, closed func(bus.Message) bool) (shown []entry, held [][]byte) {
	others := 0
	for _, e := range fresh {
		if e.m.K == policy.Ask && closed(e.m) {
			continue
		}
		if e.m.K != policy.Ask {
			others++
		}
		shown = append(shown, e)
	}
	hold := 0
	if others > showAll {
		hold = others - showNewest
	}
	all := shown
	shown = nil
	for _, e := range all {
		if e.m.K != policy.Ask && hold > 0 {
			hold--
			held = append(held, e.raw)
			continue
		}
		shown = append(shown, e)
	}
	return shown, held
}

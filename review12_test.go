package pirn_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/heedle-ai/pirn"
	"github.com/heedle-ai/reed"
)

// Guards for the findings of the independent review of roadmap 12.2 and
// 12.3 (rule 8) that need a whole act step. Those on outlines alone are in
// review12_internal_test.go.

// TestInv_APasteNeverUnhidesWhatIsTypedNext: what a person pastes is kept
// apart from what they type, so a paste of many lines leaves room for the
// runs typed after it: pasted lines to the bound (MaxPastedLines with the
// text whole) are each hidden one by one, and what is typed next is
// hidden too, in the record and in everything Claude is sent, though its
// field is gone by hand back. A paste with more lines than can be hidden
// one by one is refused before it reaches the browser, never taken and
// half hidden. (Review of roadmap 12.3, finding 4: a 250-line paste filled
// the list of runs, and what was typed next reached Claude and the
// record.)
func TestInv_APasteNeverUnhidesWhatIsTypedNext(t *testing.T) {
	list := func(n int) string {
		var lines []string
		for i := 0; i < n; i++ {
			lines = append(lines, fmt.Sprintf("item-%d-x", i))
		}
		return strings.Join(lines, "\n")
	}
	echo := filepath.Join(t.TempDir(), "echo")
	t.Setenv("FAKE_ECHO_FILE", echo)
	api := newActAPI(t, actTurn("tool_use", navigate), actTurn("tool_use", askPerson), actTurn("tool_use", look), finished)
	a, b := newAct(t, api)
	driver(t, &a, func(w *pirn.Wheel) {
		if err := w.Click(100, 200); err != nil {
			t.Error(err)
		}
		before := strings.Count(codes(t, b), "input")
		if err := w.Paste(list(250)); !errors.Is(err, reed.ErrInvalid) {
			t.Errorf("a paste of 250 lines: %v", err)
		}
		if n := strings.Count(codes(t, b), "input"); n != before {
			t.Error("a paste refused for its lines reached the browser")
		}
		if err := w.Paste(list(pirn.MaxPastedLines - 1)); err != nil {
			t.Errorf("a paste of %d lines: %v", pirn.MaxPastedLines-1, err)
		}
		if err := w.Paste("one more"); !errors.Is(err, reed.ErrInvalid) {
			t.Errorf("a paste past what one hand-over hides: %v", err)
		}
		w.Key("Tab")
		for _, k := range "zebra-9931" {
			if err := w.Key(string(k)); err != nil {
				t.Error(err)
			}
		}
		w.Key("Enter")
		// The next page shows what was typed, and the last pasted line alone.
		os.WriteFile(echo, []byte(fmt.Sprintf("- heading \"Signed in as zebra-9931\" [ref=e20]\n- text: item-%d-x\n- text: one more", pirn.MaxPastedLines-2)), 0o644)
		w.HandBack()
	})
	res, err := a.Run(context.Background(), signUp)
	if err != nil || res.Ended != pirn.EndedFinished {
		t.Fatalf("%v %s: %s", err, res.Ended, did(res))
	}
	out, _ := json.Marshal(res)
	sent, _ := json.Marshal(api.reqs)
	for where, text := range map[string]string{"the record": string(out), "Claude's requests": string(sent)} {
		for _, typed := range []string{"zebra-9931", fmt.Sprintf("item-%d-x", pirn.MaxPastedLines-2)} {
			if strings.Contains(text, typed) {
				t.Errorf("%q is in %s", typed, where)
			}
		}
		if !strings.Contains(text, "one more") {
			t.Errorf("the refused paste, which reached no field, is hidden in %s", where)
		}
	}
}

// TestInv_AHandOverCancelsTheYesItself: a yes waiting for its click is
// cancelled by the hand-over, not by Claude asking again. A person says
// yes to a send and takes the wheel before the click; handed the browser
// back, Claude clicks anyway, without a new confirmation: the hold never
// opens, and nothing is sent on the old yes. (Review of roadmap 12.3,
// finding 6: PIRN-1231's test passed with the cancelling removed, because
// its Claude always asked again.)
func TestInv_AHandOverCancelsTheYesItself(t *testing.T) {
	api := newActAPI(t, actTurn("tool_use", navigate), actTurn("tool_use", askToSend), actTurn("tool_use", next), actTurn("tool_use", next), finished)
	a, b := newAct(t, api)
	a.Confirm = func(context.Context, pirn.ActPending) (bool, error) { return true, nil }
	asked := false
	taker(t, &a, func(r pirn.ActResult) bool {
		if asked || len(r.Calls) != 2 || r.Calls[1].Tool != pirn.ConfirmTool || r.Calls[1].IsError || r.Pending != nil {
			return false
		}
		asked = true
		return true
	}, func(w *pirn.Wheel) { w.HandBack() })
	res, err := a.Run(context.Background(), signUp)
	if err != nil || res.Ended != pirn.EndedFinished {
		t.Fatalf("%v %s: %s", err, res.Ended, did(res))
	}
	if did(res) != "browser_navigate confirm hand_over browser_click! browser_click" || len(res.HandOvers) != 1 {
		t.Fatalf("calls: %s", did(res))
	}
	if c := codes(t, b); strings.Contains(c, "release") || strings.Count(c, "browser_click") != 1 {
		t.Errorf("the hold opened on a yes given before the person took the wheel: %s", c)
	}
	if !strings.Contains(res.Calls[2].Output, "The confirmation you had is cancelled") {
		t.Errorf("Claude wasn't told the yes was cancelled: %s", res.Calls[2].Output)
	}
}

// TestInv_LaterActionsOfATakenTurnAreNotRun: when a person takes the
// wheel before one action of a turn of Claude's, the turn's later actions
// aren't run either: Claude chose them for the page as it was. (Review of
// roadmap 12.3, finding 6: no test of PIRN-1235 had two actions in such a
// turn, so they passed with the rule removed.)
func TestInv_LaterActionsOfATakenTurnAreNotRun(t *testing.T) {
	api := newActAPI(t, actTurn("tool_use", navigate), actTurn("tool_use", look, next, fillName), actTurn("tool_use", look), finished)
	a, b := newAct(t, api)
	taker(t, &a, after(1), func(w *pirn.Wheel) { w.HandBack() })
	res, err := a.Run(context.Background(), signUp)
	if err != nil || res.Ended != pirn.EndedFinished {
		t.Fatalf("%v %s: %s", err, res.Ended, did(res))
	}
	if did(res) != "browser_navigate hand_over browser_snapshot! browser_click! browser_fill_form! browser_snapshot" {
		t.Errorf("calls: %s", did(res))
	}
	if c := codes(t, b); strings.Contains(c, "browser_click") || strings.Contains(c, "browser_fill_form") {
		t.Errorf("an action Claude chose before the person drove ran after they handed back: %s", c)
	}
	for _, i := range []int{3, 4} {
		if !strings.Contains(res.Calls[i].Output, "the person had the wheel earlier in this turn") {
			t.Errorf("call %d was answered: %s", i, res.Calls[i].Output)
		}
	}
}

// TestInv_APasswordPageHandedBackStopsNothingAgain: the password rule
// stops a step once for a page. After the person hands that page back
// unchanged, an action that would type into the password field is still
// refused, and never run, but the step doesn't pause for a person a second
// time: Claude is told why, and goes on. (Review of roadmap 12.3, finding
// 6: only the code rule's quiet page was tested, so PIRN-1238 held with
// the password rule's own check removed.)
func TestInv_APasswordPageHandedBackStopsNothingAgain(t *testing.T) {
	t.Setenv("FAKE_PASSWORD", "1")
	typePassword := browserUse("t5", "browser_type", `{"element":"Password","target":"e9","text":"hunter2"}`)
	api := newActAPI(t, actTurn("tool_use", navigate), actTurn("tool_use", typePassword), actTurn("tool_use", typePassword), actTurn("tool_use", typePassword), finished)
	a, b := newAct(t, api)
	seen, _ := taker(t, &a, never, func(w *pirn.Wheel) { w.HandBack() })
	res, err := a.Run(context.Background(), signUp)
	if err != nil || res.Ended != pirn.EndedFinished {
		t.Fatalf("%v %s: %s", err, res.Ended, did(res))
	}
	if len(*seen) != 1 || len(res.HandOvers) != 1 || did(res) != "browser_navigate browser_type! hand_over browser_type! browser_type!" {
		t.Errorf("stopped %d times: %s", len(*seen), did(res))
	}
	out, _ := json.Marshal(res)
	if strings.Contains(codes(t, b), "browser_type") || strings.Contains(string(out), "hunter2") {
		t.Errorf("a refused action ran or was kept: %s", codes(t, b))
	}
}

// TestInv_WorkAfterAHandOverCountsAgainstTheBudget: a step's budget
// stands still only while it waits for the person. Once they hand back,
// or the wait runs out, what the step does to take the browser back
// (reading what they typed, closing the hold) is its own work again: a
// browser slow to answer there uses the budget up, and the step ends as
// timed out, with its record, rather than running on past a timeout that
// allows for the waits alone. (Review of roadmap 12.3, finding 8: that
// work ran with the budget paused, up to minutes at each of six
// hand-overs, against five minutes of slack in ActOptions.)
func TestInv_WorkAfterAHandOverCountsAgainstTheBudget(t *testing.T) {
	t.Setenv("FAKE_SLOW_TYPED", "3000")
	api := newActAPI(t, actTurn("tool_use", navigate), actTurn("tool_use", askPerson), actTurn("tool_use", look), finished)
	a, _ := newAct(t, api)
	a.Budget = 2 * time.Second
	driver(t, &a, func(w *pirn.Wheel) {
		time.Sleep(time.Second) // the wait for the person isn't the step's work
		w.HandBack()
	})
	res, err := a.Run(context.Background(), signUp)
	if err != nil {
		t.Fatal(err)
	}
	if res.Ended != pirn.EndedTimeout || len(res.HandOvers) != 1 || res.HandOvers[0].Ended != pirn.HandOverBack {
		t.Errorf("three seconds of work after a hand-over, on a budget of two: ended %s: %s", res.Ended, did(res))
	}
	// The arithmetic the step's timeout rests on: beyond the budget and the
	// waits, at most one hand-over's close-out and the step's own last
	// readings, each one browser call's time.
	if slack := pirn.ActOptions.Timeout - pirn.ActBudget - (pirn.MaxConfirmations+pirn.MaxHandOvers+pirn.MaxTakes)*pirn.ConfirmTimeout; slack < 4*pirn.ActionTimeout+reed.PersonWindow {
		t.Errorf("the timeout leaves %v beyond the budget and the waits", slack)
	}
}

// TestInv_AHandBackTheWheelTookIsNeverRecordedAsNoOne: "I've finished", a
// word for Claude, or a plain hand back that the wheel took is what the
// record says and what the step does, also when the wait for the person
// ran out at the same moment: never "no one came". Here the wait is over
// as it begins, and the person has already said they've finished, or left
// a word: both are ready at once, every time. (Review of roadmap 12.3,
// finding 9, reproduced: the wheel answered that it took them, and about
// every other time the hand-over was recorded as no one having come, the
// step going on with Claude.)
func TestInv_AHandBackTheWheelTookIsNeverRecordedAsNoOne(t *testing.T) {
	for name, c := range map[string]struct {
		hand         func(w *pirn.Wheel) error
		ended, step  string
		note, calls  string
		turnsOfClaud int
	}{
		"finished": {func(w *pirn.Wheel) error { return w.Finish() }, pirn.HandOverFinished, pirn.EndedByYou, "", "browser_navigate ask_person", 2},
		"a word":   {func(w *pirn.Wheel) error { return w.HandBackWith("use the second address") }, pirn.HandOverBack, pirn.EndedFinished, "use the second address", "browser_navigate ask_person browser_snapshot", 4},
		"plainly":  {func(w *pirn.Wheel) error { w.HandBack(); return nil }, pirn.HandOverBack, pirn.EndedFinished, "", "browser_navigate ask_person browser_snapshot", 4},
	} {
		t.Run(name, func(t *testing.T) {
			for i := 0; i < 10; i++ {
				api := newActAPI(t, actTurn("tool_use", navigate), actTurn("tool_use", askPerson), actTurn("tool_use", look), finished)
				a, _ := newAct(t, api)
				a.ConfirmWithin = time.Nanosecond // the wait is over as it begins
				a.Wheels = &pirn.Wheels{CheckNote: func(string) error { return nil }}
				took := false
				a.OnProgress = func(r pirn.ActResult, _ reed.Frame) {
					// In the step's own beat as the wait begins: before it looks.
					if r.Wheel == nil || took {
						return
					}
					took = true
					w, ok := a.Wheels.Wheel(r.Wheel.ID)
					if !ok {
						t.Error("a step waiting for a person isn't in the registry")
						return
					}
					if err := c.hand(w); err != nil {
						t.Errorf("the wheel didn't take it: %v", err)
					}
				}
				res, err := a.Run(context.Background(), signUp)
				if err != nil {
					t.Fatal(err)
				}
				if len(res.HandOvers) != 1 || res.HandOvers[0].Ended != c.ended || res.HandOvers[0].Note != c.note || res.Ended != c.step || did(res) != c.calls || len(api.reqs) != c.turnsOfClaud {
					t.Fatalf("run %d: the wheel took it, and the record says %+v; the step ended %s after %d turns: %s", i, res.HandOvers, res.Ended, len(api.reqs), did(res))
				}
			}
		})
	}
}

package pirn_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/heedle-ai/pirn"
	"github.com/heedle-ai/reed"
)

// Where replay through a hand-over (roadmap 12.3, through.go) meets what
// the review of roadmap 12 tightened (doubt.go, wheel.go): each was built
// without the other, so each guard here is of the two together.

// TestInv_AReplayThatCarriesOnAfterAPersonHidesWhatTheyTypedAndPasted: in
// a replay that asks for the person again and carries on without Claude,
// the wheel takes no input it couldn't hide (a paste of more lines than it
// can keep is refused and reaches no browser), and what the person pastes
// and then types is hidden, the last pasted line alone and a run typed
// into a field that is gone by hand back too: in the record, the script,
// every beat, and, when the page they leave differs and Claude carries on,
// everything Claude is sent. (The review's finding 4, on the replay 12.3
// added.)
func TestInv_AReplayThatCarriesOnAfterAPersonHidesWhatTheyTypedAndPasted(t *testing.T) {
	set := servePage(t, volunteer)
	list := func(n int) string {
		var lines []string
		for i := 0; i < n; i++ {
			lines = append(lines, fmt.Sprintf("item-%d-x", i))
		}
		return strings.Join(lines, "\n")
	}
	last := fmt.Sprintf("item-%d-x", pirn.MaxPastedLines-2)
	// The page a person leaves shows what they typed and one pasted line.
	shows := func(typed, line, more string) string {
		return volunteer + "\n  - paragraph [ref=e51]: Signed in as member " + typed + "\n  - paragraph [ref=e52]: " + line + more
	}
	ask := use("p1", pirn.AskPersonTool, `{"reason":"The form asks me to sign in."}`)
	set(volunteer)
	first := withPerson(t, signUp, func(w *pirn.Wheel) {
		w.Click(613, 477)
		w.Paste("alpha-1-x\nalpha-2-x")
		w.Key("Tab")
		typeKeys(w, "kx9-mmm")
		set(shows("kx9-mmm", "alpha-2-x", ""))
		w.HandBack()
	}, actTurn("tool_use", navigate), actTurn("tool_use", ask), actTurn("tool_use", fillName), finished)
	if len(first.Script) != 3 || first.Script[1].Tool != pirn.AskPersonTool {
		t.Fatalf("script %+v", first.Script)
	}

	// The next run's person pastes too much, then as much as can be kept,
	// then types, and leaves the page recorded.
	person := func(b *fakeActBrowser, more string) func(*pirn.Wheel) {
		return func(w *pirn.Wheel) {
			if err := w.Click(613, 477); err != nil {
				t.Error(err)
			}
			before := strings.Count(codes(t, b), "input")
			if err := w.Paste(list(pirn.MaxPastedLines + 50)); !errors.Is(err, reed.ErrInvalid) {
				t.Errorf("a paste of more lines than a wheel hides: %v", err)
			}
			if n := strings.Count(codes(t, b), "input"); n != before {
				t.Error("a paste refused for its lines reached the browser")
			}
			if err := w.Paste(list(pirn.MaxPastedLines - 1)); err != nil {
				t.Errorf("a paste of %d lines: %v", pirn.MaxPastedLines-1, err)
			}
			w.Key("Tab")
			for _, k := range "zebra-9931" {
				if err := w.Key(string(k)); err != nil {
					t.Error(err)
				}
			}
			set(shows("zebra-9931", last, more))
			w.HandBack()
		}
	}
	hidden := func(t *testing.T, where string, v any) {
		t.Helper()
		if got := found(v, "zebra-9931", last, "kx9-mmm", "alpha-2-x"); len(got) > 0 {
			t.Errorf("%s holds what a person typed or pasted: %v", where, got)
		}
	}
	hidden(t, "the first record", first)

	set(volunteer)
	a, b := newAct(t, noClaude(t))
	a.Script = from(first, nil)
	var mu sync.Mutex
	var beats []string
	seen := driver(t, &a, person(b, ""))
	drive := a.OnProgress
	a.OnProgress = func(r pirn.ActResult, f reed.Frame) {
		mu.Lock()
		beats = append(beats, string(must(json.Marshal(r)))+f.URL)
		mu.Unlock()
		drive(r, f)
	}
	second, err := a.Run(context.Background(), signUp)
	if err != nil || second.Ended != pirn.EndedFinished || second.Turns != 0 || second.Replay == nil || second.Replay.HandedOver || second.Replay.Replayed != 3 || len(*seen) != 1 {
		t.Fatalf("%v %s %+v: %s", err, second.Ended, second.Replay, did(second))
	}
	second = roundTrip(t, second)
	hidden(t, "the replay's record", second)
	if !sameScript([]pirn.ActResult{first}, []pirn.ActResult{second}) {
		t.Errorf("script %+v\nreplayed as %+v", first.Script, second.Script)
	}
	if !strings.Contains(second.Script[1].After, "Signed in as member "+pirn.TypedPlaceholder) {
		t.Errorf("the page the person left, as the script keeps it: %s", second.Script[1].After)
	}
	mu.Lock()
	hidden(t, "a beat", beats)
	mu.Unlock()

	// The page they leave differs: Claude carries on, and is sent neither.
	set(volunteer)
	api := newActAPI(t, actTurn("tool_use", look), finished)
	a, b = newAct(t, api)
	a.Script = from(first, nil)
	driver(t, &a, person(b, "\n  - paragraph [ref=e53]: Your membership has lapsed."))
	third, err := a.Run(context.Background(), signUp)
	if rp := third.Replay; err != nil || rp == nil || !rp.HandedOver || rp.Replayed != 2 || !strings.Contains(rp.Why, "the page the person left differs from the one recorded") {
		t.Fatalf("%v %+v", err, third.Replay)
	}
	hidden(t, "the record of a replay Claude carried on from", roundTrip(t, third))
	hidden(t, "what Claude was sent", api.reqs)
	if told := toldClaude(api); !strings.Contains(told, "Signed in as member "+pirn.TypedPlaceholder) || !strings.Contains(told, "Your membership has lapsed.") {
		t.Errorf("Claude wasn't shown the page with what was typed hidden: %s", told)
	}
}

// TestInv_APersonsPartObeysTheTolerantRules: a tolerant replay that
// carries on after a person leaves a page that differs to the next
// action's own check, and that check is the tightened one: where the
// page the person left has a second element of the role and name the
// action is on, the replay doesn't choose between them; the action runs
// on nothing, nothing is recorded as tolerated, no send is asked for, and
// Claude carries on, told why. On a page that changed only elsewhere the
// action is carried on over as before (and then nothing is sent over the
// change: TestInv_ReplayGoesThroughAHandOver). A step that sends without
// asking takes the page the person left exactly. (The review's finding 1,
// on the replay 12.3 added.)
func TestInv_APersonsPartObeysTheTolerantRules(t *testing.T) {
	set := servePage(t, volunteer)
	// Another form on the page with a field that reads like the form's own.
	twin := strings.Replace(volunteer, `  - heading "Volunteer" [level=1] [ref=e2]`,
		"  - search \"Members\" [ref=e60]:\n    - textbox \"Name\" [ref=e61]\n    - button \"Find\" [ref=e62]\n  - heading \"Volunteer\" [level=1] [ref=e2]", 1)
	prev := recordedWithPerson(t, tolerantSignUp, signIn...)
	if len(prev.Script) != 5 || prev.Script[1].Tool != pirn.AskPersonTool || len(prev.Script[2].Places) != 1 {
		t.Fatalf("script %+v", prev.Script)
	}
	run := func(t *testing.T, q pirn.ActQuestion, prev pirn.ActResult, leaves string) (pirn.ActResult, *actAPI, string, int) {
		t.Helper()
		set(volunteer)
		api := newActAPI(t, actTurn("tool_use", look), finished)
		a, b := newAct(t, api)
		asked := 0
		a.Script, a.Confirm = from(prev, nil), yes(&asked)
		driver(t, &a, func(w *pirn.Wheel) { set(leaves); w.HandBack() })
		res, err := a.Run(context.Background(), q)
		if err != nil || res.Replay == nil {
			t.Fatalf("%v %+v", err, res.Replay)
		}
		return roundTrip(t, res), api, codes(t, b), asked
	}
	t.Run("an element that reads like another", func(t *testing.T) {
		res, api, c, asked := run(t, tolerantSignUp, prev, twin)
		rp := res.Replay
		if !rp.HandedOver || rp.Replayed != 2 || rp.At != 3 || len(rp.Tolerated) != 0 || !strings.Contains(rp.Why, "a replay never chooses among elements that read alike") {
			t.Fatalf("%+v", rp)
		}
		if asked != 0 || strings.Contains(c, "browser_fill_form") || strings.Contains(c, "release") {
			t.Errorf("the replay acted among elements that read alike, or sent (asked %d): %s", asked, c)
		}
		if told := toldClaude(api); !strings.Contains(told, "a person had the wheel here") || !strings.Contains(told, "read alike") {
			t.Errorf("Claude wasn't told: %s", told)
		}
	})
	t.Run("changed elsewhere", func(t *testing.T) {
		res, _, c, asked := run(t, tolerantSignUp, prev, elsewhere)
		rp := res.Replay
		if !rp.HandedOver || rp.Replayed != 3 || len(rp.Tolerated) != 1 || rp.Tolerated[0].At != 3 || !strings.Contains(rp.Why, "a replay never sends over a change") {
			t.Fatalf("%+v", rp)
		}
		if asked != 0 || strings.Count(c, "browser_fill_form") != 1 || strings.Contains(c, "release") {
			t.Errorf("asked %d: %s", asked, c)
		}
	})
	t.Run("sending without asking is exact", func(t *testing.T) {
		q := tolerantSignUp
		q.SendFreely = true
		set(volunteer)
		free := recordedWithPerson(t, q, actTurn("tool_use", navigate), actTurn("tool_use", askPerson), actTurn("tool_use", fillName), finished)
		res, _, c, _ := run(t, q, free, twin)
		if rp := res.Replay; !rp.HandedOver || rp.Replayed != 2 || len(rp.Tolerated) != 0 || !strings.Contains(rp.Why, "the page the person left differs from the one recorded") || strings.Contains(c, "browser_fill_form") {
			t.Errorf("%+v: %s", rp, c)
		}
	})
}

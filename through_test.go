package pirn_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/heedle-ai/pirn"
	"github.com/heedle-ai/reed"
)

// Replay through a hand-over (roadmap 12.3, through.go).

var typePassword = browserUse("t5", "browser_type", `{"element":"Password","target":"e9","text":"hunter2"}`)

// typeKeys types s into the browser a person drives, key by key.
func typeKeys(w *pirn.Wheel, s string) {
	for _, k := range s {
		w.Key(string(k))
	}
}

// yes is a person who confirms every send, counted.
func yes(asked *int) func(context.Context, pirn.ActPending) (bool, error) {
	return func(context.Context, pirn.ActPending) (bool, error) { *asked++; return true, nil }
}

// sameScript says whether two scripts are the same but for who did each
// step (Claude or a replay).
func sameScript(a, b []pirn.ActResult) bool {
	strip := func(r pirn.ActResult) []pirn.ScriptStep {
		out := append([]pirn.ScriptStep(nil), r.Script...)
		for i := range out {
			out[i].Replayed = false
		}
		return out
	}
	return reflect.DeepEqual(strip(a[0]), strip(b[0]))
}

// withPerson is a first run of q, by Claude playing turns, with a person
// who drives with drive whenever the step waits for one and says yes to
// every send.
func withPerson(t *testing.T, q pirn.ActQuestion, drive func(*pirn.Wheel), turns ...string) pirn.ActResult {
	t.Helper()
	a, _ := newAct(t, newActAPI(t, turns...))
	n := 0
	a.Confirm = yes(&n)
	driver(t, &a, drive)
	res, err := a.Run(context.Background(), q)
	if err != nil || res.Ended != pirn.EndedFinished {
		t.Fatalf("%v %s: %s", err, res.Ended, did(res))
	}
	return roundTrip(t, res)
}

// signIn is Claude's first run of a form that needs a sign-in: open, ask
// for the person, fill, ask to send, send.
var signIn = []string{actTurn("tool_use", navigate), actTurn("tool_use", askPerson), actTurn("tool_use", fillName), actTurn("tool_use", askToSend), actTurn("tool_use", next), finished}

// found are the strings of inputs that v, as JSON, holds.
func found(v any, inputs ...string) (out []string) {
	j := string(must(json.Marshal(v)))
	for _, in := range inputs {
		if strings.Contains(j, in) {
			out = append(out, in)
		}
	}
	return out
}

// TestInv_ScriptNeverKeepsWhatAPersonDid: a step in which a person acted
// keeps its script, and the script, like the rest of the record, holds
// nothing the person did: not where they clicked, not a key, not what they
// typed or pasted (though the page they left shows it, and Claude's reason
// happens to name it), not a frame. A person's part keeps who asked, why,
// and the outlines of the page before and after, where what they typed
// reads as the placeholder. The same holds for the run that replays it,
// for everything Claude is sent when the page they left differs, and for
// every beat; and a later person who types something else onto the same
// page is on "the page recorded". (Roadmap 12.3.)
func TestInv_ScriptNeverKeepsWhatAPersonDid(t *testing.T) {
	set := servePage(t, volunteer)
	shows := func(typed, more string) string {
		return volunteer + "\n  - textbox \"Member number\" [ref=e50]: " + typed + "\n  - paragraph [ref=e51]: Signed in as member " + typed + more
	}
	person := func(typed, pasted, more string) func(*pirn.Wheel) {
		return func(w *pirn.Wheel) {
			w.Click(613, 477)
			typeKeys(w, typed)
			w.Key("Tab")
			w.Paste(pasted)
			w.Scroll(613, 477, 0, 240)
			set(shows(typed, more)) // the page they leave shows what they typed
			w.HandBack()
		}
	}
	// Claude's reason names what the person then types.
	ask := use("p1", pirn.AskPersonTool, `{"reason":"Sign in as member zq7-w."}`)
	turns := []string{actTurn("tool_use", navigate), actTurn("tool_use", ask), actTurn("tool_use", fillName), finished}
	inputs := []string{"zq7-w", "correct horse", "battery staple", "kx9-m", "tr0ub4dor", "vj3-p", "xkcd-936"}
	bare := func(r pirn.ActResult) pirn.ActResult { // the record without its screenshots, whose bytes could hold any digits
		r.Calls = append([]pirn.ActCall(nil), r.Calls...)
		for i := range r.Calls {
			r.Calls[i].Shot = ""
		}
		return r
	}
	check := func(t *testing.T, res pirn.ActResult, parts int) {
		t.Helper()
		if got := found(bare(res), inputs...); len(got) > 0 {
			t.Errorf("the record holds what a person typed or pasted: %v", got)
		}
		if got := found(res.Script, append(inputs, "613", "477", "240", "data:image", "screenshot")...); len(got) > 0 {
			t.Errorf("the script holds what a person did: %v", got)
		}
		n := 0
		for _, st := range res.Script {
			if st.Tool != pirn.AskPersonTool && st.Tool != pirn.HandOverCall {
				continue
			}
			n++
			var fields map[string]json.RawMessage
			json.Unmarshal(must(json.Marshal(st)), &fields)
			for k := range fields {
				if !map[string]bool{"tool": true, "input": true, "outline": true, "outlineSha256": true, "after": true, "afterSha256": true, "replayed": true}[k] {
					t.Errorf("a person's part keeps %q: %s", k, fields[k])
				}
			}
			if st.Input != `{"reason":"Sign in as member `+pirn.TypedPlaceholder+`."}` || !strings.Contains(st.After, `Signed in as member `+pirn.TypedPlaceholder) || strings.Contains(st.Outline, "Member number") {
				t.Errorf("the part: %+v", st)
			}
		}
		if n != parts {
			t.Errorf("%d person's parts in the script, want %d: %+v", n, parts, res.Script)
		}
	}

	set(volunteer)
	first := withPerson(t, signUp, person("zq7-w", "correct horse\nbattery staple", ""), turns...)
	if len(first.Script) != 3 {
		t.Fatalf("script %+v", first.Script)
	}
	check(t, first, 1)
	// The guard itself: a script that held what they typed would be found.
	leaky := append([]pirn.ScriptStep(nil), first.Script...)
	leaky[1].After += "zq7-w"
	if len(found(leaky, inputs...)) != 1 {
		t.Fatal("the guard doesn't find what a person typed in a script")
	}

	// The next run: another person types something else, and the page
	// they leave shows that instead. It is the page recorded, since both
	// read as the placeholder, and the replay carries on without Claude.
	set(volunteer)
	a, b := newAct(t, noClaude(t))
	asked := 0
	a.Script, a.Confirm = from(first, nil), yes(&asked)
	var mu sync.Mutex
	var beats []string
	seen := driver(t, &a, person("vj3-p", "xkcd-936", ""))
	drive := a.OnProgress
	a.OnProgress = func(r pirn.ActResult, f reed.Frame) {
		mu.Lock()
		beats = append(beats, string(must(json.Marshal(bare(r))))+f.URL)
		mu.Unlock()
		drive(r, f)
	}
	second, err := a.Run(context.Background(), signUp)
	if err != nil || second.Ended != pirn.EndedFinished || second.Replay.Replayed != 3 || second.Replay.HandedOver || len(*seen) != 1 {
		t.Fatalf("%v %s %+v, asked %d: %s", err, second.Ended, second.Replay, asked, codes(t, b))
	}
	second = roundTrip(t, second)
	check(t, second, 1)
	if !sameScript([]pirn.ActResult{first}, []pirn.ActResult{second}) {
		t.Errorf("script %+v\nreplayed as %+v", first.Script, second.Script)
	}
	mu.Lock()
	if got := found(beats, inputs...); len(got) > 0 {
		t.Errorf("a beat holds what a person typed or pasted: %v", got)
	}
	mu.Unlock()

	// And a run whose person leaves another page: Claude carries on, and
	// nothing Claude is sent holds what they typed.
	set(volunteer)
	api := newActAPI(t, actTurn("tool_use", look), finished)
	a, _ = newAct(t, api)
	a.Script, a.Confirm = from(first, nil), yes(&asked)
	driver(t, &a, person("kx9-m", "tr0ub4dor", "\n  - paragraph [ref=e52]: Your membership has lapsed."))
	third, err := a.Run(context.Background(), signUp)
	if err != nil || third.Replay == nil || !third.Replay.HandedOver || third.Replay.Replayed != 2 || third.Replay.At != 3 ||
		!strings.Contains(third.Replay.Why, "the page the person left differs from the one recorded") || !strings.Contains(third.Replay.Why, "Your membership has lapsed.") {
		t.Fatalf("%v %+v", err, third.Replay)
	}
	check(t, roundTrip(t, third), 1)
	if got := found(api.reqs, inputs...); len(got) > 0 {
		t.Errorf("Claude was sent what a person typed or pasted: %v", got)
	}
	told := toldClaude(api)
	for _, want := range []string{"It stopped before action 3 of 3", "a person had the wheel here, and handed it back; what they did isn't shown", "Signed in as member " + pirn.TypedPlaceholder, "they sent, themselves:"} {
		if !strings.Contains(told, want) {
			t.Errorf("Claude wasn't told %q: %s", want, told)
		}
	}
}

// recordedWithPerson is a first run of q on the page the stand-in browser
// serves, by Claude playing turns, with a person who hands back whenever
// the step waits for one and says yes to every send. Like recordedAs, it
// is run once for all the tests that ask for the same one.
func recordedWithPerson(t *testing.T, q pirn.ActQuestion, turns ...string) pirn.ActResult {
	t.Helper()
	page, _ := os.ReadFile(os.Getenv("FAKE_PAGE"))
	key := "with a person\x00" + string(must(json.Marshal(q))) + "\x00" + string(page) + "\x00" + strings.Join(turns, "\x00")
	firstRuns.Lock()
	defer firstRuns.Unlock()
	if out, ok := firstRuns.of[key]; ok {
		res, _ := pirn.ParseAct(out)
		return res
	}
	res := withPerson(t, q, func(w *pirn.Wheel) { w.HandBack() }, turns...)
	firstRuns.of[key] = string(must(json.Marshal(res)))
	return res
}

// TestInv_ReplayGoesThroughAHandOver: the next run of a step in which a
// person acted, because Claude asked for them, replays to that point, asks
// for the person again with the same reason, and carries on replaying,
// without Claude, if the page they leave is the one recorded; the send
// still waits for its yes. Otherwise Claude carries on, told where and
// why: when the page they leave differs (an exact replay; a tolerant one
// lets the next action's own check decide, and then never sends over the
// change; a step that sends without asking is exact whatever it says, and
// so is a part that ends the script), when the page they would be asked
// for on differs, when they leave Claude a word or don't come; and when
// they finish the step themselves, nothing more is done. A step whose
// wheel the person took themselves keeps no script, though Claude had
// asked for them before. (Roadmap 12.3. The rules' hand-overs:
// TestInv_PracticeFormsStopByTheirRules.)
func TestInv_ReplayGoesThroughAHandOver(t *testing.T) {
	set := servePage(t, volunteer)
	back := func(w *pirn.Wheel) { w.Key("s"); w.HandBack() }
	leaves := func(page string) func(*pirn.Wheel) {
		return func(w *pirn.Wheel) { set(page); w.HandBack() }
	}
	first := recordedWithPerson(t, signUp, signIn...)
	var tools []string
	for _, st := range first.Script {
		tools = append(tools, st.Tool)
	}
	if strings.Join(tools, " ") != "browser_navigate ask_person browser_fill_form confirm browser_click" || len(first.HandOvers) != 1 {
		t.Fatalf("script %v, hand-overs %+v", tools, first.HandOvers)
	}
	part := first.Script[1]
	if part.Input != `{"reason":"The form asks me to sign in."}` || len(part.OutlineSHA) != 64 || len(part.AfterSHA) != 64 || !strings.Contains(part.After, `- textbox "Name"`) || len(part.Targets) != 0 {
		t.Fatalf("the person's part: %+v", part)
	}
	// replay runs q again with prev's script, a person who drives with
	// drive, and Claude playing turns (none: Claude must not be asked).
	replay := func(t *testing.T, q pirn.ActQuestion, prev pirn.ActResult, drive func(*pirn.Wheel), change func(*pirn.Act), turns ...string) (pirn.ActResult, *[]pirn.ActWheel, *actAPI, string, int) {
		t.Helper()
		set(volunteer)
		api := noClaude(t)
		if len(turns) > 0 {
			api = newActAPI(t, turns...)
		}
		a, b := newAct(t, api)
		asked := 0
		a.Script, a.Confirm = from(prev, nil), yes(&asked)
		seen := driver(t, &a, drive)
		if change != nil {
			change(&a)
		}
		res, err := a.Run(context.Background(), q)
		if err != nil {
			t.Fatal(err)
		}
		return roundTrip(t, res), seen, api, codes(t, b), asked
	}
	carriesOn := []string{actTurn("tool_use", look), finished}

	t.Run("the page recorded", func(t *testing.T) {
		res, seen, _, c, asked := replay(t, signUp, first, back, nil)
		rp := res.Replay
		if res.Ended != pirn.EndedFinished || res.Turns != 0 || res.InputTokens != 0 || rp.Replayed != 5 || rp.Steps != 5 || rp.HandedOver {
			t.Fatalf("%s %+v: %s", res.Ended, rp, did(res))
		}
		if len(*seen) != 1 || (*seen)[0].Reason != "The form asks me to sign in." || (*seen)[0].By != pirn.ByClaude {
			t.Errorf("the person was asked %+v", *seen)
		}
		if asked != 1 || strings.Count(c, "release") != 1 || strings.Count(c, "browser_fill_form") != 1 || strings.Count(c, "browser_click") != 1 {
			t.Errorf("asked to send %d times; browser: %s", asked, c)
		}
		if did(res) != "browser_navigate ask_person browser_fill_form confirm browser_click" || !res.Calls[1].Replayed ||
			len(res.HandOvers) != 1 || res.HandOvers[0] != (pirn.HandOver{By: pirn.ByClaude, Reason: "The form asks me to sign in.", Call: 1, Ended: pirn.HandOverBack}) {
			t.Errorf("record: %s, %+v", did(res), res.HandOvers)
		}
		if !sameScript([]pirn.ActResult{first}, []pirn.ActResult{res}) {
			t.Errorf("script %+v\nreplayed as %+v", first.Script, res.Script)
		}
		if !strings.Contains(res.Text, "Replayed, without Claude, the 5 actions run r1 recorded.") {
			t.Errorf("answer %q", res.Text)
		}
	})
	t.Run("another page", func(t *testing.T) {
		res, _, api, c, asked := replay(t, signUp, first, leaves(elsewhere), nil, carriesOn...)
		rp := res.Replay
		if !rp.HandedOver || rp.Replayed != 2 || rp.At != 3 || !strings.Contains(rp.Why, "the page the person left differs from the one recorded") || !strings.Contains(rp.Why, "Cookies") {
			t.Fatalf("%+v", rp)
		}
		if asked != 0 || strings.Contains(c, "browser_fill_form") || strings.Contains(c, "release") {
			t.Errorf("the replay went on from a page that differed: %s", c)
		}
		if told := toldClaude(api); !strings.Contains(told, "a person had the wheel here") || !strings.Contains(told, "The page now:") {
			t.Errorf("Claude wasn't told: %s", told)
		}
		// Its own script goes on through the person's part, for the next run.
		if len(res.Script) != 2 || res.Script[1].Tool != pirn.AskPersonTool {
			t.Errorf("script %+v", res.Script)
		}
	})
	t.Run("tolerant, changed elsewhere", func(t *testing.T) {
		set(volunteer)
		tolerant := recordedWithPerson(t, tolerantSignUp, signIn...)
		res, _, _, c, asked := replay(t, tolerantSignUp, tolerant, leaves(elsewhere), nil, carriesOn...)
		rp := res.Replay
		if !rp.HandedOver || rp.Replayed != 3 || rp.At != 4 || len(rp.Tolerated) != 1 || rp.Tolerated[0].At != 3 || !strings.Contains(rp.Why, "a replay never sends over a change") {
			t.Fatalf("%+v", rp)
		}
		if asked != 0 || strings.Count(c, "browser_fill_form") != 1 || strings.Contains(c, "release") {
			t.Errorf("asked %d: %s", asked, c)
		}
		// Whatever :replay says, a person is asked for again only on
		// exactly the recorded page.
		api := newActAPI(t, carriesOn...)
		a, _ := newAct(t, api)
		a.Script = from(tolerant, nil)
		seen := driver(t, &a, back)
		set(elsewhere)
		got, err := a.Run(context.Background(), tolerantSignUp)
		if rp := got.Replay; err != nil || !rp.HandedOver || rp.Replayed != 1 || rp.At != 2 || len(*seen) != 0 ||
			!strings.Contains(rp.Why, "a person is asked for again only on exactly the recorded page") || !strings.Contains(rp.Why, "Cookies") {
			t.Errorf("%v %+v, asked %+v", err, rp, *seen)
		}
	})
	t.Run("tolerant, sending without asking, is exact", func(t *testing.T) {
		q := tolerantSignUp
		q.SendFreely = true
		set(volunteer)
		prev := recordedWithPerson(t, q, actTurn("tool_use", navigate), actTurn("tool_use", askPerson), actTurn("tool_use", fillName), finished)
		res, _, _, c, _ := replay(t, q, prev, leaves(elsewhere), nil, carriesOn...)
		if rp := res.Replay; !rp.HandedOver || rp.Replayed != 2 || len(rp.Tolerated) != 0 || !strings.Contains(rp.Why, "the page the person left differs from the one recorded") || strings.Contains(c, "browser_fill_form") {
			t.Errorf("%+v: %s", rp, c)
		}
	})
	t.Run("a word for Claude", func(t *testing.T) {
		word := func(w *pirn.Wheel) {
			if err := w.HandBackWith("use the second address"); err != nil {
				t.Error(err)
			}
		}
		check := func(a *pirn.Act) { a.Wheels.CheckNote = func(string) error { return nil } }
		res, _, api, c, _ := replay(t, signUp, first, word, check, carriesOn...)
		if rp := res.Replay; !rp.HandedOver || rp.Replayed != 1 || rp.At != 2 || !strings.Contains(rp.Why, "left Claude a word") || strings.Contains(c, "browser_fill_form") {
			t.Errorf("%+v: %s", rp, c)
		}
		if told := toldClaude(api); !strings.Contains(told, "use the second address") {
			t.Errorf("Claude wasn't told the word: %s", told)
		}
		// What Claude does after a word isn't replayed: no script is kept.
		if len(res.Script) != 0 {
			t.Errorf("script %+v", res.Script)
		}
	})
	t.Run("finished by the person", func(t *testing.T) {
		res, _, _, c, _ := replay(t, signUp, first, func(w *pirn.Wheel) { w.Finish() }, nil)
		if rp := res.Replay; res.Ended != pirn.EndedByYou || rp.HandedOver || rp.Replayed != 1 || rp.At != 2 || !strings.Contains(rp.Why, "finished the step themselves") || strings.Contains(c, "browser_fill_form") {
			t.Errorf("%s %+v: %s", res.Ended, rp, c)
		}
	})
	t.Run("no one comes", func(t *testing.T) {
		res, seen, api, c, _ := replay(t, signUp, first, func(*pirn.Wheel) {}, func(a *pirn.Act) { a.ConfirmWithin = 50 * time.Millisecond }, finished)
		if rp := res.Replay; len(*seen) != 1 || !rp.HandedOver || rp.Replayed != 1 || rp.At != 2 || !strings.Contains(rp.Why, "didn't hand the browser back") || strings.Contains(c, "browser_fill_form") || len(res.Script) != 0 {
			t.Errorf("%+v: %s", rp, c)
		}
		if told := toldClaude(api); !strings.Contains(told, "No one took the wheel within 50ms") {
			t.Errorf("Claude wasn't told: %s", told)
		}
	})
	t.Run("the last thing in the script", func(t *testing.T) {
		// Claude asked for the person and then had nothing more to do: no
		// action follows whose check could decide, so the page they leave
		// must be exactly the one recorded, in a tolerant replay too.
		set(volunteer)
		prev := recordedWithPerson(t, tolerantSignUp, actTurn("tool_use", navigate), actTurn("tool_use", askPerson), finished)
		if len(prev.Script) != 2 {
			t.Fatalf("script %+v", prev.Script)
		}
		res, _, api, _, _ := replay(t, tolerantSignUp, prev, leaves(elsewhere), nil, carriesOn...)
		if rp := res.Replay; !rp.HandedOver || rp.Replayed != 2 || rp.At != 2 || !strings.Contains(rp.Why, "the page the person left differs from the one recorded") {
			t.Errorf("%+v", rp)
		}
		if told := toldClaude(api); !strings.Contains(told, "replayed all 2 actions") || !strings.Contains(told, "a person had the wheel here") || !strings.Contains(told, "Cookies") {
			t.Errorf("Claude wasn't told: %s", told)
		}
	})
	t.Run("the person took the wheel themselves", func(t *testing.T) {
		// Claude asked for them, and later they took it themselves: what
		// they did then is nowhere, so no script at all is kept, and the
		// next run is Claude's.
		set(volunteer)
		a, _ := newAct(t, newActAPI(t, actTurn("tool_use", navigate), actTurn("tool_use", askPerson), actTurn("tool_use", look), finished))
		taker(t, &a, after(2), func(w *pirn.Wheel) { w.HandBack() })
		res, err := a.Run(context.Background(), signUp)
		if err != nil || len(res.HandOvers) != 2 || res.HandOvers[0].By != pirn.ByClaude || res.HandOvers[1].By != pirn.ByPerson || len(res.Script) != 0 {
			t.Errorf("%v hand-overs %+v, script %+v", err, res.HandOvers, res.Script)
		}
	})
}

// TestInv_HandOverPartsKeepEveryGuard: a replay that asks for a person
// keeps every guard of a hand-over and of a replay. A script with a
// person's part between a confirmed send and its click cancels the yes
// first: the click opens no hold, and nothing is sent. Asking again is
// counted with the step's other hand-overs (MaxHandOvers), which with the
// sends and the wheels a person takes fit the step's timeout. The call a
// replay asks by in a rule's name is no tool of Claude's. A page asking
// for a card, when it is the page the person leaves, stops the replay:
// for the person, in a step that sends without asking. (Roadmap 12.3.)
func TestInv_HandOverPartsKeepEveryGuard(t *testing.T) {
	set := servePage(t, volunteer)
	first := recordedWithPerson(t, signUp, signIn...)
	nav, part, fill, confirm, click := first.Script[0], first.Script[1], first.Script[2], first.Script[3], first.Script[4]
	with := func(script ...pirn.ScriptStep) pirn.ActResult {
		r := first
		r.Script = script
		return roundTrip(t, r)
	}

	t.Run("never between a yes and its click", func(t *testing.T) {
		a, b := newAct(t, noClaude(t))
		asked := 0
		a.Script, a.Confirm = from(with(nav, fill, confirm, part, click), nil), yes(&asked)
		driver(t, &a, func(w *pirn.Wheel) { w.HandBack() })
		res, err := a.Run(context.Background(), signUp)
		if err != nil || asked != 1 || did(res) != "browser_navigate browser_fill_form confirm ask_person browser_click" {
			t.Fatalf("%v asked %d: %s", err, asked, did(res))
		}
		if c := codes(t, b); strings.Contains(c, "release") || !strings.Contains(res.Calls[3].Output, "The confirmation you had is cancelled") {
			t.Errorf("the hold opened after a hand-over, or the yes wasn't cancelled: %s\n%s", c, res.Calls[3].Output)
		}
	})
	t.Run("counted with the step's others", func(t *testing.T) {
		api := newActAPI(t, actTurn("tool_use", askPerson), finished)
		a, _ := newAct(t, api)
		a.Script = from(with(nav, part, part, part, fill), nil)
		n := 0
		var mu sync.Mutex
		seen := driver(t, &a, func(w *pirn.Wheel) {
			mu.Lock()
			n++
			third := n == 3
			mu.Unlock()
			if third {
				set(elsewhere) // the third leaves another page: Claude carries on
			}
			w.HandBack()
		})
		res, err := a.Run(context.Background(), signUp)
		set(volunteer)
		if err != nil || len(*seen) != 3 || len(res.HandOvers) != 3 || !res.Replay.HandedOver || res.Replay.Replayed != 4 {
			t.Fatalf("%v asked %d times, %+v: %s", err, len(*seen), res.Replay, did(res))
		}
		if last := res.Calls[len(res.Calls)-1]; last.Tool != pirn.AskPersonTool || !last.IsError || !strings.Contains(last.Output, fmt.Sprintf("at most %d times", pirn.MaxHandOvers)) {
			t.Errorf("a fourth hand-over wasn't refused: %+v", last)
		}
		if pirn.ActOptions.Timeout < pirn.ActBudget+(pirn.MaxConfirmations+pirn.MaxHandOvers+pirn.MaxTakes)*pirn.ConfirmTimeout {
			t.Errorf("a step's waits for a person don't fit its timeout %s", pirn.ActOptions.Timeout)
		}
	})
	t.Run("only a replay asks in a rule's name", func(t *testing.T) {
		// The call a replay asks by is no tool of Claude's: from Claude it
		// reaches no one and opens no wheel.
		set(volunteer)
		a, _ := newAct(t, newActAPI(t, actTurn("tool_use", use("h1", pirn.HandOverCall, `{"by":"rule","rule":"code"}`)), finished))
		seen := driver(t, &a, func(w *pirn.Wheel) { w.HandBack() })
		res, err := a.Run(context.Background(), signUp)
		if err != nil || len(*seen) != 0 || len(res.HandOvers) != 0 || did(res) != "hand_over!" || !strings.Contains(res.Calls[0].Output, "No such tool") {
			t.Errorf("%v asked %+v: %s %+v", err, *seen, did(res), res.Calls)
		}
	})
	card := volunteer + "\n  - textbox \"Card number\" [ref=e60]"
	t.Run("a page asking for a card", func(t *testing.T) {
		set(volunteer)
		api := newActAPI(t, finished)
		a, b := newAct(t, api)
		a.Script = from(first, nil)
		driver(t, &a, func(w *pirn.Wheel) { set(card); w.HandBack() })
		res, err := a.Run(context.Background(), signUp)
		if rp := res.Replay; err != nil || !rp.HandedOver || rp.Replayed != 2 || rp.At != 3 || !strings.Contains(rp.Why, "the page asks for a card, and a replay never pays") || strings.Contains(codes(t, b), "browser_fill_form") {
			t.Errorf("%v %+v: %s", err, rp, codes(t, b))
		}
	})
	t.Run("a page asking for a card, sending without asking", func(t *testing.T) {
		// The person's part ends the script, and they leave a page asking
		// for a card: the step stops for them, never handed to Claude.
		set(volunteer)
		q := signUp
		q.SendFreely = true
		prev := recordedWithPerson(t, q, actTurn("tool_use", navigate), actTurn("tool_use", askPerson), finished)
		a, _ := newAct(t, noClaude(t))
		a.Script = from(prev, nil)
		driver(t, &a, func(w *pirn.Wheel) { set(card); w.HandBack() })
		res, err := a.Run(context.Background(), q)
		if rp := res.Replay; err != nil || res.Ended != pirn.EndedStopped || rp.HandedOver || !strings.Contains(rp.Why, "asks for a card") {
			t.Errorf("%v %s %+v", err, res.Ended, rp)
		}
	})
}

// TestInv_PersonPartsAreStrict: a person's part of a script is who asked
// and why, the SHA-256 of the page before and of the page after, and
// nothing else: ParseAct refuses one with an element, a kept form, any
// other field in its input (so nothing a person did has a place to be), a
// reason that is empty or too long, a rule it doesn't know, or no page
// after; a page after on a step that isn't a person's; and more parts
// than a step may ask for a person. A script without parts reads, and
// replays, as before. (Roadmap 12.3.)
func TestInv_PersonPartsAreStrict(t *testing.T) {
	servePage(t, volunteer)
	first := recordedWithPerson(t, signUp, signIn...)
	part := first.Script[1]
	parses := func(change func(*pirn.ActResult)) bool {
		r := first
		r.Script = append([]pirn.ScriptStep(nil), first.Script...)
		change(&r)
		_, ok := pirn.ParseAct(string(must(json.Marshal(r))))
		return ok
	}
	if !parses(func(*pirn.ActResult) {}) {
		t.Fatal("a record with a person's part isn't an act record")
	}
	rule := part
	rule.Tool, rule.Input = pirn.HandOverCall, `{"by":"rule","rule":"code"}`
	if !parses(func(r *pirn.ActResult) { r.Script[1] = rule }) {
		t.Error("a rule's part isn't read")
	}
	for name, change := range map[string]func(st *pirn.ScriptStep){
		"an element":           func(st *pirn.ScriptStep) { st.Targets = []pirn.Locator{{Role: "textbox", Name: "Password"}} },
		"a kept form":          func(st *pirn.ScriptStep) { st.Regions = []pirn.Region{{SHA: st.AfterSHA}} },
		"a place":              func(st *pirn.ScriptStep) { st.Places = []pirn.Place{{}} },
		"what they typed":      func(st *pirn.ScriptStep) { st.Input = `{"reason":"Sign in.","typed":"hunter2"}` },
		"their keys":           func(st *pirn.ScriptStep) { st.Input = `{"reason":"Sign in.","keys":["h","u"]}` },
		"no reason":            func(st *pirn.ScriptStep) { st.Input = `{"reason":" "}` },
		"no input":             func(st *pirn.ScriptStep) { st.Input = `{}` },
		"a long reason":        func(st *pirn.ScriptStep) { st.Input = `{"reason":"` + strings.Repeat("x", pirn.MaxPartReason+1) + `"}` },
		"two inputs":           func(st *pirn.ScriptStep) { st.Input = `{"reason":"Sign in."}{"reason":"x"}` },
		"no page after":        func(st *pirn.ScriptStep) { st.AfterSHA = "" },
		"a page after too big": func(st *pirn.ScriptStep) { st.After = strings.Repeat("x", pirn.MaxOutline+1) },
		"no page before":       func(st *pirn.ScriptStep) { st.OutlineSHA = "" },
		"the person's own":     func(st *pirn.ScriptStep) { st.Tool, st.Input = pirn.HandOverCall, `{"by":"person"}` },
		"a rule unknown":       func(st *pirn.ScriptStep) { st.Tool, st.Input = pirn.HandOverCall, `{"by":"rule","rule":"learned"}` },
		"a rule with more": func(st *pirn.ScriptStep) {
			st.Tool, st.Input = pirn.HandOverCall, `{"by":"rule","rule":"code","clicks":[[1,2]]}`
		},
		"a rule's by Claude": func(st *pirn.ScriptStep) { st.Input = `{"by":"rule","rule":"code"}` },
	} {
		if parses(func(r *pirn.ActResult) { change(&r.Script[1]) }) {
			t.Errorf("a person's part with %s is read", name)
		}
	}
	if parses(func(r *pirn.ActResult) { r.Script[2].After, r.Script[2].AfterSHA = part.After, part.AfterSHA }) {
		t.Error("an action that keeps a page after is read")
	}
	if !parses(func(r *pirn.ActResult) { r.Script = append(r.Script, part, part) }) || parses(func(r *pirn.ActResult) { r.Script = append(r.Script, part, part, part) }) {
		t.Errorf("a script reads with other than at most %d person's parts", pirn.MaxHandOvers)
	}
	// A record over MaxResult loses the page after as text with the other
	// outlines, never its SHA-256: it still replays.
	big := first
	big.Script = append([]pirn.ScriptStep(nil), first.Script...)
	for i := range big.Calls {
		big.Calls[i].Output = strings.Repeat("o", 255)
	}
	big.Text = strings.Repeat("t", pirn.MaxResult)
	if got, ok := pirn.ParseAct(string(must(json.Marshal(big)))); !ok || got.Script[1].After == "" {
		t.Fatal("the big record isn't read")
	}

	// Old records: a script without parts is read as it was written, and
	// replays as before (TestInv_ReplayMakesNoClaudeCalls).
	old := `{"tool":"browser_click","input":"{\"element\":\"Next\",\"target\":\"@0\"}","targets":[{"role":"button","name":"Next"}],"outline":"- button \"Next\"","outlineSha256":"` + strings.Repeat("a", 64) + `"}`
	var st pirn.ScriptStep
	if err := json.Unmarshal([]byte(old), &st); err != nil || string(must(json.Marshal(st))) != old {
		t.Errorf("an old script step reads as %s", must(json.Marshal(st)))
	}
	if !parses(func(r *pirn.ActResult) { r.Script = []pirn.ScriptStep{st} }) {
		t.Error("an old script isn't read")
	}
}

// replayReproducesThroughAHandOver is Soundness law 22 for scripts with a
// person's part: for random act steps in which Claude asks for a person,
// and a rule does too (a password about to be typed, a page asking for a
// one-time code), a second run replaying the first's script, on unchanged
// pages and with a person who leaves each page as recorded, does exactly
// its actions, asks for the person at the same points with the same
// reasons, asks Claude nothing, and records the same script:
// script(replay(s)) = s. What the person does is no part of s: the second
// run's person pastes something else, and neither is in either script. It
// holds for an exact replay, a tolerant one, and a step that sends without
// asking.
func replayReproducesThroughAHandOver(t *testing.T) {
	r := rand.New(rand.NewSource(12))
	freely := signUp
	freely.SendFreely = true
	kinds := []struct {
		name string
		q    pirn.ActQuestion
		rule string // the rule its pages make fire, if one
		env  string // how the stand-in browser shows them
	}{
		{"exact, a password", signUp, pirn.RulePassword, "FAKE_PASSWORD"},                    // typing into it is refused, and the rule asks
		{"sending without asking, a one-time code", freely, pirn.RuleCode, "FAKE_CODE_PAGE"}, // the second page asks for one
		{"tolerant", tolerantSignUp, "", "FAKE_PAGE"},
	}
	moves := []string{navigate, fillName, browserUse("p", "browser_press_key", `{"key":"ArrowDown"}`), browserUse("h", "browser_hover", `{"element":"Next","target":"e8"}`), next}
	parts, ruled, sends := 0, map[string]int{}, 0
	for i, kind := range kinds {
		for _, k := range kinds {
			if k.env != "" {
				t.Setenv(k.env, "")
			}
		}
		switch kind.env {
		case "FAKE_PAGE":
			servePage(t, volunteer)
		case "FAKE_CODE_PAGE":
			t.Setenv(kind.env, "2")
		case "FAKE_PASSWORD":
			t.Setenv(kind.env, "1")
		}
		turns := []string{actTurn("tool_use", navigate)}
		asked := 0
		for k := 2 + r.Intn(3); k > 0; k-- {
			switch x := r.Intn(8); {
			case x < 2 && asked < 1: // each ask lets a page that meets a rule stop the step once more: three hand-overs at most
				asked++
				turns = append(turns, actTurn("tool_use", use("a1", pirn.AskPersonTool, fmt.Sprintf(`{"reason":"Reason of program %d."}`, i))))
			case x == 2 && !kind.q.SendFreely:
				sends++
				turns = append(turns, actTurn("tool_use", askToSend), actTurn("tool_use", next))
			default:
				turns = append(turns, actTurn("tool_use", moves[r.Intn(len(moves))]))
			}
		}
		if asked == 0 { // every program has a person's part, somewhere after its first page
			at := 1 + r.Intn(len(turns))
			turns = append(turns[:at], append([]string{actTurn("tool_use", use("a1", pirn.AskPersonTool, fmt.Sprintf(`{"reason":"Reason of program %d."}`, i)))}, turns[at:]...)...)
		}
		if must := map[string]string{pirn.RulePassword: typePassword, pirn.RuleCode: next}[kind.rule]; must != "" { // and meets its rule
			at := 1 + r.Intn(len(turns))
			turns = append(turns[:at], append([]string{actTurn("tool_use", must)}, turns[at:]...)...)
		}
		turns = append(turns, finished)
		run := func(api *actAPI, prev *pirn.ActResult, typed string) (pirn.ActResult, []string, string) {
			a, b := newAct(t, api)
			c := 0
			a.Confirm = yes(&c)
			if prev != nil {
				a.Script = from(*prev, nil)
			}
			seen := driver(t, &a, func(w *pirn.Wheel) { w.Paste(typed); w.HandBack() })
			res, err := a.Run(context.Background(), kind.q)
			if err != nil {
				t.Fatal(err)
			}
			var why []string
			for _, w := range *seen {
				why = append(why, w.By+"/"+w.Rule+"/"+w.Reason)
			}
			return roundTrip(t, res), why, codes(t, b)
		}
		first, asked1, _ := run(newActAPI(t, turns...), nil, "q7run-one-typed")
		for _, st := range first.Script {
			if st.Tool == pirn.AskPersonTool || st.Tool == pirn.HandOverCall {
				parts++
			}
			if st.Tool == pirn.HandOverCall {
				ruled[kind.rule]++
			}
		}
		if len(first.Script) == 0 || len(asked1) != len(first.HandOvers) {
			t.Fatalf("program %d (%s): script %+v, asked %v, hand-overs %+v: %s", i, kind.name, first.Script, asked1, first.HandOvers, did(first))
		}
		second, asked2, c := run(noClaude(t), &first, "q7run-two-typed")
		if !sameScript([]pirn.ActResult{first}, []pirn.ActResult{second}) || second.Replay.Replayed != len(first.Script) || second.Replay.HandedOver || second.Ended != pirn.EndedFinished || second.Turns != 0 {
			t.Fatalf("program %d (%s): script %v\nreplayed as %v (%+v)\nbrowser: %s", i, kind.name, first.Script, second.Script, second.Replay, c)
		}
		if !reflect.DeepEqual(asked1, asked2) {
			t.Fatalf("program %d (%s): the person was asked %v, then %v", i, kind.name, asked1, asked2)
		}
		if got := found([]any{first.Script, second.Script, second}, "q7run"); len(got) > 0 {
			t.Fatalf("program %d (%s): a script holds what a person pasted", i, kind.name)
		}
	}
	if parts < len(kinds) || ruled[pirn.RulePassword] == 0 || ruled[pirn.RuleCode] == 0 || ruled[""] != 0 || sends == 0 {
		t.Errorf("the programs have %d person's parts (by a rule: %v) and %d sends", parts, ruled, sends)
	}
}

// TestInv_WikiSaysWhatAPersonsPartKeeps: the wiki's section on replaying
// through a hand-over shows the person's part a step keeps (exactly: the
// part of a step where Claude asked for a sign-in on the stand-in
// browser's page), a rule's input that ParseAct reads, a diagram, and the
// bounds the code has.
func TestInv_WikiSaysWhatAPersonsPartKeeps(t *testing.T) {
	page, err := os.ReadFile("docs/wiki/How-It-Works.md")
	if err != nil {
		t.Fatal(err)
	}
	_, sec, _ := strings.Cut(string(page), "### Replay through a hand-over")
	sec, _, _ = strings.Cut(sec, "\n## ")
	_, kept, _ := strings.Cut(sec, "```json\n")
	kept, _, _ = strings.Cut(kept, "\n```")
	var shown pirn.ScriptStep
	d := json.NewDecoder(strings.NewReader(kept))
	d.DisallowUnknownFields()
	prev := withPerson(t, signUp, func(w *pirn.Wheel) { w.Key("x"); w.HandBack() }, actTurn("tool_use", navigate), actTurn("tool_use", askPerson), finished)
	if err := d.Decode(&shown); err != nil || len(prev.Script) != 2 || !reflect.DeepEqual(shown, prev.Script[1]) {
		t.Errorf("the wiki shows %+v (%v); the step keeps %s", shown, err, must(json.Marshal(prev.Script)))
	}
	rule := prev
	rule.Script = append([]pirn.ScriptStep(nil), prev.Script...)
	rule.Script[1].Tool, rule.Script[1].Input = pirn.HandOverCall, `{"by":"rule","rule":"code"}`
	if _, ok := pirn.ParseAct(string(must(json.Marshal(rule)))); !ok || !strings.Contains(sec, "`{\"by\": \"rule\", \"rule\": \"code\"}`") {
		t.Error("the wiki's input of a rule's part isn't one ParseAct reads")
	}
	if pirn.MaxHandOvers != 3 || pirn.ConfirmTimeout != 30*time.Minute {
		t.Errorf("the wiki says three hand-overs of 30 minutes; the code says %d of %s", pirn.MaxHandOvers, pirn.ConfirmTimeout)
	}
	for _, want := range []string{
		"[[/images/through.svg|alt=",
		fmt.Sprintf("up to %d KiB (`MaxOutline`)", pirn.MaxOutline>>10),
		"at most 30 minutes (`ConfirmTimeout`)", "the three hand-overs a step may ask for (`MaxHandOvers`",
		"`" + pirn.TypedPlaceholder + "`", "`TestInv_ScriptNeverKeepsWhatAPersonDid`", "`TestInv_PersonPartsAreStrict`",
	} {
		if !strings.Contains(sec, want) {
			t.Errorf("the wiki doesn't say %q", want)
		}
	}
}

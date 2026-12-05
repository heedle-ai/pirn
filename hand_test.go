package pirn_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/heedle-ai/pirn"
	"github.com/heedle-ai/reed"
)

// Take the wheel any time (roadmap 12.3): the person asks for a running
// step's wheel themselves.

// taker is a person at a running step's live view: at each beat for which
// when says so, they ask for its wheel (Wheels.Take, by the ID the beat
// carries); when the step waits for them they drive with drive. It returns
// each wheel the step's beats showed, and each error Take gave.
func taker(t *testing.T, a *pirn.Act, when func(pirn.ActResult) bool, drive func(w *pirn.Wheel)) (waited *[]pirn.ActWheel, refused *[]error) {
	var mu sync.Mutex
	seen, errs := []pirn.ActWheel{}, []error{}
	a.Wheels = &pirn.Wheels{}
	a.OnProgress = func(r pirn.ActResult, _ reed.Frame) {
		if len(r.Take) != 32 {
			t.Errorf("a beat carries no ID to ask for the wheel by: %q", r.Take)
		}
		if r.Wheel == nil {
			if when(r) {
				if err := a.Wheels.Take(r.Take); err != nil {
					mu.Lock()
					errs = append(errs, err)
					mu.Unlock()
				}
			}
			return
		}
		mu.Lock()
		first := len(seen) == 0 || seen[len(seen)-1].ID != r.Wheel.ID
		if first {
			seen = append(seen, *r.Wheel)
		}
		mu.Unlock()
		if first {
			go func(id string) {
				w, ok := a.Wheels.Wheel(id)
				if !ok {
					t.Error("a step waiting for a person isn't in the registry")
					return
				}
				drive(w)
			}(r.Wheel.ID)
		}
	}
	return &seen, &errs
}

// did is a step's calls in a line, each refused or failed one marked "!":
// never their screenshots.
func did(res pirn.ActResult) string {
	var out []string
	for _, c := range res.Calls {
		out = append(out, c.Tool+map[bool]string{true: "!"}[c.IsError])
	}
	return strings.Join(out, " ")
}

// after says a step has recorded exactly n calls and waits for no one.
func after(n int) func(pirn.ActResult) bool {
	return func(r pirn.ActResult) bool { return len(r.Calls) == n && r.Pending == nil }
}

// TestInv_PersonTakesTheWheelThemselves: a person asks for the wheel of a
// running step (Wheels.Take, by the ID its beats carry). The step pauses
// before its next action, which isn't run; its budget stands still and its
// beat says the person asked. From there it is the hand-over Claude's
// ask_person makes: their clicks and keys reach the browser, what they
// send is theirs, hand back gives Claude a fresh outline and the note that
// a person acted, and what they typed is nowhere afterwards: not in the
// record, not in anything Claude is sent, not in a beat, not in the
// browser's log. The record says who asked and how it ended; the step
// keeps no script; every turn is metered once. (Roadmap 12.3.)
func TestInv_PersonTakesTheWheelThemselves(t *testing.T) {
	echo := filepath.Join(t.TempDir(), "echo")
	t.Setenv("FAKE_ECHO_FILE", echo)
	t.Setenv("FAKE_TYPED", "otp-code-5521")
	t.Setenv("FAKE_SIGNED_IN_QUERY", "?who=hunt3r")
	api := newActAPI(t, actTurn("tool_use", navigate), actTurn("tool_use", browserUse("t2", "browser_type", `{"element":"Name","target":"e5","text":"Grace"}`)),
		actTurn("tool_use", look), finished)
	a, b := newAct(t, api)
	a.Budget = 8 * time.Second // the wait doesn't count against it
	var mu sync.Mutex
	var beats []string
	var kept *pirn.Wheel
	seen, refused := taker(t, &a, after(1), func(w *pirn.Wheel) {
		kept = w
		if f := w.Frame(); len(f.JPEG) == 0 {
			t.Error("no frame for the person")
		}
		if err := w.Click(100, 200); err != nil {
			t.Error(err)
		}
		for _, k := range append(append(strings.Split("hunt3r", ""), "Tab"), "x", "9", "Enter") {
			w.Key(k)
		}
		os.WriteFile(echo, []byte("- textbox \"User\" [ref=e20]: hunt3r\n- textbox \"Code\" [ref=e21]: x9\n- text: otp-code-5521\n- text: HUNT3R"), 0o644)
		time.Sleep(8500 * time.Millisecond) // longer than the whole budget
		w.HandBack()
		if err := w.Key("z"); !errors.Is(err, pirn.ErrNotWaiting) {
			t.Errorf("a key just after hand back: %v", err)
		}
	})
	progress := a.OnProgress
	a.OnProgress = func(r pirn.ActResult, f reed.Frame) {
		j, _ := json.Marshal(pirn.ActBeat{Frame: f, Pending: r.Pending, Wheel: r.Wheel, Take: r.Take})
		mu.Lock()
		beats = append(beats, string(j))
		mu.Unlock()
		progress(r, f)
	}
	m := &pirn.Meter{}
	res, err := a.Run(pirn.WithMeter(context.Background(), m), signUp)
	if err != nil {
		t.Fatal(err)
	}
	if len(*refused) != 0 {
		t.Fatalf("asking for the wheel: %v", *refused)
	}
	if len(*seen) != 1 || (*seen)[0].By != pirn.ByPerson || (*seen)[0].Reason != pirn.TakenReason || (*seen)[0].Node != "n1" || len((*seen)[0].ID) != 32 {
		t.Fatalf("waited %+v; ended %s", *seen, res.Ended)
	}
	// The action it was about to do isn't run: not then, and not after.
	signedIn := "https://forms.example.org/volunteer/signed-in?who=" + pirn.TypedPlaceholder
	if res.Ended != pirn.EndedFinished || len(res.Calls) != 4 || res.Calls[1].Tool != pirn.HandOverCall || res.Calls[1].IsError || res.Calls[1].Shot == "" ||
		!strings.Contains(res.Calls[1].Output, "took the wheel themselves") || !strings.Contains(res.Calls[1].Output, "a person acted") || res.Calls[1].URL != signedIn || res.URL != signedIn ||
		did(res) != "browser_navigate hand_over browser_type! browser_snapshot" || !strings.HasPrefix(res.Calls[2].Output, "Not run: the person took the wheel before this action.") {
		t.Fatalf("ended %s on %s: %s", res.Ended, res.URL, did(res))
	}
	if c := codes(t, b); strings.Contains(c, "browser_type") || !strings.Contains(c, "person browser_tabs shot input") || !strings.Contains(c, "person-done") || strings.Count(c, "input") != 11 {
		t.Errorf("the browser ran: %s", c)
	}
	// What it would have typed isn't kept: no one checked the field.
	if strings.Contains(res.Calls[2].Input, "Grace") {
		t.Errorf("the action not run kept its text: %s", res.Calls[2].Input)
	}
	// The record says who asked, and how it ended.
	if len(res.HandOvers) != 1 || res.HandOvers[0] != (pirn.HandOver{By: pirn.ByPerson, Reason: pirn.TakenReason, Call: 1, Ended: pirn.HandOverBack}) {
		t.Errorf("hand-overs: %+v", res.HandOvers)
	}
	if got := roundTrip(t, res); len(got.HandOvers) != 1 {
		t.Errorf("the record didn't keep its hand-overs: %+v", got.HandOvers)
	}
	if len(res.Script) != 0 {
		t.Errorf("a step a person acted in kept a script: %+v", res.Script)
	}
	if strings.Join(res.SentByYou, " ") != "POST https://forms.example.org/volunteer/signin" {
		t.Errorf("sent by you: %v", res.SentByYou)
	}
	if got := len(m.Calls()); got != len(api.reqs) || got != 4 {
		t.Errorf("metered %d calls around the pause; Claude answered %d", got, len(api.reqs))
	}
	// Claude is told a person acted, with the page as they left it, as the
	// answer to the action that wasn't run; and never what they typed.
	out, _ := json.Marshal(res)
	sent, _ := json.Marshal(api.reqs)
	logged, _ := os.ReadFile(b.calls)
	mu.Lock()
	all := strings.Join(beats, "\n")
	mu.Unlock()
	for _, want := range []string{"Not run: the person took the wheel before this action.", "took the wheel themselves, and handed it back", "The page now:", "They sent, themselves: POST https://forms.example.org/volunteer/signin", pirn.TypedPlaceholder, "The person may also take the wheel themselves"} {
		if !strings.Contains(string(sent), want) {
			t.Errorf("Claude wasn't told %q", want)
		}
	}
	for where, text := range map[string]string{"the record": string(out), "Claude's requests": string(sent), "the beats": all, "the browser's log": string(logged)} {
		for _, typed := range []string{"hunt3r", ": x9", "otp-code-5521"} {
			if strings.Contains(strings.ToLower(text), strings.ToLower(typed)) {
				t.Errorf("%q is in %s", typed, where)
			}
		}
	}
	if !strings.Contains(all, `"by":"person"`) || !strings.Contains(all, `"take":"`) {
		t.Errorf("the beats don't say the person asked: %.300s", all)
	}
	// Input only while it waits for them: none once handed back, and the
	// step is gone from the registry when it ends.
	before := strings.Count(codes(t, b), "input")
	if err := kept.Click(1, 1); !errors.Is(err, pirn.ErrNotWaiting) {
		t.Errorf("a click after hand back: %v", err)
	}
	if _, ok := a.Wheels.Wheel(kept.ID); ok || strings.Count(codes(t, b), "input") != before {
		t.Error("the step still takes input")
	}
	if err := a.Wheels.Take(res.Take); !errors.Is(err, pirn.ErrNotRunning) {
		t.Errorf("asking for the wheel of a step that ended: %v", err)
	}
	if _, ok := a.Wheels.Taking(res.Take); ok {
		t.Error("a step that ended is still in the registry")
	}
}

// TestInv_TakeNeverCutsAnAction: a person's request for the wheel is taken
// up before an action, never inside one: asked while a click runs, the
// click finishes first, and no wheel is open until it has. It never falls
// between a confirmed send and its click: the yes is cancelled first, so
// the click isn't run, the hold is never opened for it, and Claude must
// ask again. Asked while a form waits for its answer, the question is
// withdrawn (not a no: the step goes on), nothing is sent, and a later yes
// sends through the hold as ever. Asked as Claude ends, the person gets
// the wheel before the step ends, and Claude is asked again. (Roadmap
// 12.3.)
func TestInv_TakeNeverCutsAnAction(t *testing.T) {
	// Asked while a click runs.
	t.Run("inside an action", func(t *testing.T) {
		t.Setenv("FAKE_SLOW_CLICK", "600")
		api := newActAPI(t, actTurn("tool_use", navigate), actTurn("tool_use", next), actTurn("tool_use", look), finished)
		a, b := newAct(t, api)
		a.Wheels = &pirn.Wheels{}
		var once sync.Once
		a.OnProgress = func(r pirn.ActResult, _ reed.Frame) {
			if r.Wheel != nil {
				go func(id string) {
					if w, ok := a.Wheels.Wheel(id); ok {
						w.HandBack()
					}
				}(r.Wheel.ID)
				return
			}
			if len(r.Calls) == 1 {
				once.Do(func() {
					go func(take string) {
						// The click has started, and hasn't finished.
						for !strings.Contains(codes(t, b), "browser_click") {
							time.Sleep(5 * time.Millisecond)
						}
						if err := a.Wheels.Take(take); err != nil {
							t.Error(err)
						}
						if s, ok := a.Wheels.Taking(take); !ok || !s.Asked || s.Wheel != nil || strings.Contains(codes(t, b), "click-done") {
							t.Errorf("asked inside an action: %+v, the browser ran %s", s, codes(t, b))
						}
					}(r.Take)
				})
			}
		}
		res, err := a.Run(context.Background(), signUp)
		if err != nil || res.Ended != pirn.EndedFinished || len(res.HandOvers) != 1 {
			t.Fatalf("%v %+v", err, res.HandOvers)
		}
		c := codes(t, b)
		click, done, person := strings.Index(c, "browser_click"), strings.Index(c, "click-done"), strings.Index(c, " person ")
		if click < 0 || done < click || person < done || strings.Count(c, " person ") != 1 {
			t.Errorf("the pause cut the click: %s", c)
		}
		// The click itself went through, and the action after it didn't run.
		if did(res) != "browser_navigate browser_click hand_over browser_snapshot!" {
			t.Errorf("calls: %s", did(res))
		}
	})

	// Asked between a yes and its click.
	t.Run("between a yes and its click", func(t *testing.T) {
		api := newActAPI(t, actTurn("tool_use", navigate), actTurn("tool_use", askToSend), actTurn("tool_use", next), actTurn("tool_use", askToSend), actTurn("tool_use", next), finished)
		a, b := newAct(t, api)
		a.Confirm = func(context.Context, pirn.ActPending) (bool, error) { return true, nil }
		asked := false
		seen, _ := taker(t, &a, func(r pirn.ActResult) bool {
			// The person said yes, and the click hasn't come.
			if asked || len(r.Calls) != 2 || r.Calls[1].Tool != pirn.ConfirmTool || r.Calls[1].IsError || r.Pending != nil {
				return false
			}
			asked = true
			return true
		}, func(w *pirn.Wheel) { w.HandBack() })
		res, err := a.Run(context.Background(), signUp)
		if err != nil || res.Ended != pirn.EndedFinished || len(*seen) != 1 {
			t.Fatalf("%v %s %+v", err, res.Ended, *seen)
		}
		c := codes(t, b)
		if strings.Count(c, "release") != 1 || strings.Count(c, "browser_click") != 1 || strings.Index(c, "release") < strings.Index(c, "person-done") ||
			!strings.Contains(c, "release browser_click close") {
			t.Errorf("the yes outlived the hand-over: %s", c)
		}
		if did(res) != "browser_navigate confirm hand_over browser_click! confirm browser_click" || !strings.Contains(res.Calls[2].Output, "The confirmation you had is cancelled") {
			t.Errorf("calls: %s: %.300s", did(res), res.Calls[2].Output)
		}
	})

	// Asked while a form waits for its answer.
	t.Run("while a form waits", func(t *testing.T) {
		api := newActAPI(t, actTurn("tool_use", navigate), actTurn("tool_use", askToSend), actTurn("tool_use", askToSend), actTurn("tool_use", next), finished)
		a, b := newAct(t, api)
		asks := 0
		a.Confirm = func(ctx context.Context, _ pirn.ActPending) (bool, error) {
			if asks++; asks == 1 { // no answer comes: they take the wheel instead
				<-ctx.Done()
				return false, ctx.Err()
			}
			return true, nil
		}
		asked := false
		seen, _ := taker(t, &a, func(r pirn.ActResult) bool {
			if asked || r.Pending == nil {
				return false
			}
			asked = true
			return true
		}, func(w *pirn.Wheel) { w.HandBack() })
		start := time.Now()
		res, err := a.Run(context.Background(), signUp)
		if err != nil || res.Ended != pirn.EndedFinished || len(*seen) != 1 || time.Since(start) > 20*time.Second {
			t.Fatalf("%v %s %+v", err, res.Ended, *seen)
		}
		c := codes(t, b)
		if strings.Count(c, "release") != 1 || strings.Index(c, "release") < strings.Index(c, "person-done") {
			t.Errorf("something was sent on a question the person never answered: %s", c)
		}
		if did(res) != "browser_navigate confirm! hand_over confirm browser_click" || !strings.Contains(res.Calls[1].Output, "took the wheel instead of answering") {
			t.Errorf("calls: %s", did(res))
		}
	})

	// Asked as Claude ends.
	t.Run("as Claude ends", func(t *testing.T) {
		api := newActAPI(t, actTurn("tool_use", navigate), actTurn("end_turn", `{"type":"text","text":"I can't go on.\nResult: stopped"}`), actTurn("tool_use", look), finished)
		a, _ := newAct(t, api)
		seen, _ := taker(t, &a, after(1), func(w *pirn.Wheel) { w.HandBack() })
		res, err := a.Run(context.Background(), signUp)
		if err != nil || res.Ended != pirn.EndedFinished || len(*seen) != 1 || len(api.reqs) != 4 || res.Turns != 4 {
			t.Fatalf("%v %s %+v, %d turns", err, res.Ended, *seen, res.Turns)
		}
		if sent, _ := json.Marshal(api.reqs[2]); !strings.Contains(string(sent), "took the wheel themselves, and handed it back") {
			t.Errorf("Claude wasn't told a person acted: %s", sent)
		}
	})
}

// TestInv_TakesAreBoundedAndCounted: a person takes one step's wheel at
// most MaxTakes times, each counted (the next request is refused, and
// changes nothing); a wheel they took and didn't hand back closes by
// itself after ConfirmTimeout, takes no more input, and Claude carries on,
// told so; the record says each time who asked and how it ended. With no
// registry no one can ask. An act step's timeout covers every such wait,
// with every send and every hand-over it may ask for
// (TestInv_ActStepsEndBeforeTheirBrowser). (Roadmap 12.3.)
func TestInv_TakesAreBoundedAndCounted(t *testing.T) {
	turns := []string{actTurn("tool_use", navigate)}
	for i := 0; i < pirn.MaxTakes+1; i++ {
		turns = append(turns, actTurn("tool_use", look))
	}
	// Claude's own hand-overs are counted apart: the person's take none.
	turns = append(turns, actTurn("tool_use", askPerson))
	api := newActAPI(t, append(turns, finished)...)
	a, _ := newAct(t, api)
	// They ask whenever the step isn't waiting for them, from the first
	// page on.
	seen, refused := taker(t, &a, func(r pirn.ActResult) bool { return len(r.Calls) >= 1 }, func(w *pirn.Wheel) { w.HandBack() })
	res, err := a.Run(context.Background(), signUp)
	if err != nil || res.Ended != pirn.EndedFinished {
		t.Fatalf("%v %s: %s", err, res.Ended, did(res))
	}
	if len(*seen) != pirn.MaxTakes+1 || len(res.HandOvers) != pirn.MaxTakes+1 || len(*refused) == 0 {
		t.Fatalf("handed over %d times, recorded %d, refused %d: %s", len(*seen), len(res.HandOvers), len(*refused), did(res))
	}
	for _, err := range *refused {
		if !errors.Is(err, pirn.ErrTakenTooOften) {
			t.Errorf("refused with %v", err)
		}
	}
	for i, h := range res.HandOvers {
		by, call := pirn.ByPerson, pirn.HandOverCall
		if i >= pirn.MaxTakes {
			by, call = pirn.ByClaude, pirn.AskPersonTool
		}
		if h.By != by || h.Ended != pirn.HandOverBack || res.Calls[h.Call].Tool != call || (*seen)[i].By != by {
			t.Errorf("hand-over %d: %+v, shown as %+v", i, h, (*seen)[i])
		}
	}
	// The look after the last take ran: the step went on by itself.
	if want := "browser_navigate" + strings.Repeat(" hand_over browser_snapshot!", pirn.MaxTakes) + " browser_snapshot ask_person"; did(res) != want {
		t.Errorf("calls: %s", did(res))
	}

	// They take it and walk away.
	api = newActAPI(t, actTurn("tool_use", navigate), actTurn("tool_use", next), actTurn("tool_use", look), finished)
	var b *fakeActBrowser
	a, b = newAct(t, api)
	a.ConfirmWithin = 400 * time.Millisecond
	var kept *pirn.Wheel
	var mu sync.Mutex
	taker(t, &a, after(1), func(w *pirn.Wheel) { mu.Lock(); kept = w; mu.Unlock(); w.Key("a") })
	res, err = a.Run(context.Background(), signUp)
	if err != nil || res.Ended != pirn.EndedFinished || len(res.HandOvers) != 1 || res.HandOvers[0].Ended != pirn.HandOverNoOne {
		t.Fatalf("%v %s %+v", err, res.Ended, res.HandOvers)
	}
	mu.Lock()
	w := kept
	mu.Unlock()
	if err := w.Key("b"); !errors.Is(err, pirn.ErrNotWaiting) {
		t.Errorf("a key once the wheel closed by itself: %v", err)
	}
	if sent, _ := json.Marshal(api.reqs); !strings.Contains(string(sent), "didn't hand it back within 400ms") || !strings.Contains(string(sent), "a person may have acted") {
		t.Errorf("Claude wasn't told the wheel closed: %s", sent)
	}
	if c := codes(t, b); !strings.Contains(c, "person-done") || strings.Contains(c, "browser_click") {
		t.Errorf("the browser ran: %s", c)
	}

	// No registry: no one can ask, and nothing says they can.
	var none *pirn.Wheels
	if err := none.Take(strings.Repeat("0", 32)); !errors.Is(err, pirn.ErrNotRunning) {
		t.Errorf("asking with no registry: %v", err)
	}
	if err := (&pirn.Wheels{}).Take(strings.Repeat("0", 32)); !errors.Is(err, pirn.ErrNotRunning) {
		t.Errorf("asking for a step that isn't running: %v", err)
	}
	api = newActAPI(t, actTurn("tool_use", navigate), finished)
	a, _ = newAct(t, api)
	a.OnProgress = func(r pirn.ActResult, _ reed.Frame) {
		if r.Take != "" {
			t.Errorf("a step no one can drive says it can be taken: %q", r.Take)
		}
	}
	if res, err = a.Run(context.Background(), signUp); err != nil || res.Ended != pirn.EndedFinished {
		t.Fatalf("%v %s: %s", err, res.Ended, did(res))
	}
}

// TestInv_HandOversSayWhoAsked: the record says who asked for each
// hand-over (Claude, with its reason, or the person) and how it ended
// (handed back, or no one came), each naming its call; a record from
// before 12.3, with none, still reads, and one naming an asker, an ending
// or a call this format doesn't know is refused. (Roadmap 12.3.)
func TestInv_HandOversSayWhoAsked(t *testing.T) {
	api := newActAPI(t, actTurn("tool_use", navigate), actTurn("tool_use", askPerson), actTurn("tool_use", askPerson), finished)
	a, _ := newAct(t, api)
	a.ConfirmWithin = 400 * time.Millisecond
	drives := 0
	driver(t, &a, func(w *pirn.Wheel) {
		if drives++; drives == 1 {
			w.HandBack() // the second time, no one comes
		}
	})
	res, err := a.Run(context.Background(), signUp)
	if err != nil {
		t.Fatal(err)
	}
	want := []pirn.HandOver{{By: pirn.ByClaude, Reason: "The form asks me to sign in.", Call: 1, Ended: pirn.HandOverBack}, {By: pirn.ByClaude, Reason: "The form asks me to sign in.", Call: 2, Ended: pirn.HandOverNoOne}}
	if len(res.HandOvers) != 2 || res.HandOvers[0] != want[0] || res.HandOvers[1] != want[1] || did(res) != "browser_navigate ask_person ask_person!" {
		t.Fatalf("hand-overs %+v: %s", res.HandOvers, did(res))
	}
	rec := string(must(json.Marshal(res)))
	if _, ok := pirn.ParseAct(rec); !ok {
		t.Fatalf("not a strict act output: %s", rec)
	}
	// A record from before 12.3 has no hand-overs, and reads.
	var old map[string]any
	json.Unmarshal([]byte(rec), &old)
	delete(old, "handOvers")
	if got, ok := pirn.ParseAct(string(must(json.Marshal(old)))); !ok || got.HandOvers != nil || len(got.Calls) != 3 {
		t.Errorf("an older record doesn't read: %v", ok)
	}
	for name, h := range map[string]string{
		"an unknown asker":  `{"by":"page","reason":"x","call":1,"ended":"handed_back"}`,
		"an unknown ending": `{"by":"claude","reason":"x","call":1,"ended":"sent"}`,
		"a call it hasn't":  `{"by":"person","reason":"x","call":3,"ended":"handed_back"}`,
		"a call before 0":   `{"by":"person","reason":"x","call":-1,"ended":"handed_back"}`,
		"an unknown field":  `{"by":"person","reason":"x","call":1,"ended":"handed_back","acts":true}`,
	} {
		old["handOvers"] = []json.RawMessage{json.RawMessage(h)}
		if _, ok := pirn.ParseAct(string(must(json.Marshal(old)))); ok {
			t.Errorf("%s was read", name)
		}
	}
	// A beat from before 12.3 names no asker: Claude asked.
	var beat pirn.ActBeat
	if err := json.Unmarshal([]byte(`{"wheel":{"id":"0123456789abcdef0123456789abcdef","reason":"Sign in.","url":"https://x.example/"}}`), &beat); err != nil || beat.Wheel == nil || beat.Wheel.By != "" || beat.Take != "" {
		t.Errorf("an older beat: %v %+v", err, beat)
	}
}

// TestInv_TakeStopsAReplay: a person who takes the wheel while a step
// replays an earlier run's script gets it before the next recorded action,
// which isn't run; what they did is in no script, so the replay ends there
// and Claude carries on, told a person acted and given the page as it is
// now; the step keeps no script, and its record says where the replay
// stopped and why. (Roadmap 12.3 with 9.9.)
func TestInv_TakeStopsAReplay(t *testing.T) {
	prev := recorded(t)
	api := newActAPI(t, actTurn("tool_use", look), finished)
	a, b := newAct(t, api)
	a.Script = from(prev, nil)
	a.Confirm = func(context.Context, pirn.ActPending) (bool, error) { return true, nil }
	seen, _ := taker(t, &a, after(1), func(w *pirn.Wheel) { w.Key("a"); w.HandBack() })
	res, err := a.Run(context.Background(), signUp)
	if err != nil || res.Ended != pirn.EndedFinished || len(*seen) != 1 {
		t.Fatalf("%v %s %+v", err, res.Ended, *seen)
	}
	rp := res.Replay
	if rp == nil || !rp.HandedOver || rp.Replayed != 1 || rp.At != 2 || !strings.Contains(rp.Why, "a person had the wheel there") {
		t.Fatalf("replay %+v", rp)
	}
	if len(res.Script) != 0 || len(res.HandOvers) != 1 || res.HandOvers[0].By != pirn.ByPerson {
		t.Errorf("script %+v, hand-overs %+v", res.Script, res.HandOvers)
	}
	// The recorded fill, send and click never ran: only the page opened.
	if c := codes(t, b); strings.Contains(c, "browser_fill_form") || strings.Contains(c, "browser_click") || strings.Contains(c, "release") {
		t.Errorf("the replay went on after the person took the wheel: %s", c)
	}
	first, _ := json.Marshal(api.reqs[0])
	for _, want := range []string{"It stopped before action 2 of 4, because a person had the wheel there", "took the wheel themselves, and handed it back", "The page now:"} {
		if !strings.Contains(string(first), want) {
			t.Errorf("Claude wasn't told %q: %s", want, first)
		}
	}
}

// TestInv_PersonScrollsAndPastes: while a person drives, the mouse wheel
// scrolls the page, and what they paste goes to the focused field as
// typed by them: it is hidden like anything they type, whole and line by
// line, in the record, in everything Claude is sent, in every beat and in
// the browser's log. A scroll off the page or too far, and a paste that
// is empty, too long or not text, reach no browser; nor does either once
// they have handed back. (Roadmap 12.3.)
func TestInv_PersonScrollsAndPastes(t *testing.T) {
	echo := filepath.Join(t.TempDir(), "echo")
	t.Setenv("FAKE_ECHO_FILE", echo)
	const pasted = "pasted-s3cret-77\nline two of it"
	api := newActAPI(t, actTurn("tool_use", navigate), actTurn("tool_use", askPerson), actTurn("tool_use", look), finished)
	a, b := newAct(t, api)
	var mu sync.Mutex
	var beats []string
	var kept *pirn.Wheel
	driver(t, &a, func(w *pirn.Wheel) {
		kept = w
		for name, err := range map[string]error{
			"a scroll off the page": w.Scroll(reed.Width, 10, 0, 100), "a scroll of nothing": w.Scroll(10, 10, 0, 0), "a scroll too far": w.Scroll(10, 10, 0, reed.MaxScroll+1),
			"an empty paste": w.Paste(""), "a paste too long": w.Paste(strings.Repeat("a", reed.MaxPaste+1)), "a paste of a control character": w.Paste("a\x00b"),
		} {
			if !errors.Is(err, reed.ErrInvalid) {
				t.Errorf("%s: %v", name, err)
			}
		}
		if c := codes(t, b); strings.Contains(c, "scroll") || strings.Contains(c, "input") {
			t.Errorf("a refused scroll or paste reached the browser: %s", c)
		}
		if err := w.Scroll(100, 200, 0, 300); err != nil {
			t.Error(err)
		}
		if err := w.Click(100, 200); err != nil {
			t.Error(err)
		}
		if err := w.Paste(pasted); err != nil {
			t.Error(err)
		}
		// The page shows what was pasted: in its field, and a line of it alone.
		os.WriteFile(echo, []byte("- textbox \"Message\" [ref=e20]: pasted-s3cret-77 line two of it\n- text: LINE TWO OF IT\n- text: pasted-s3cret-77"), 0o644)
		w.HandBack()
	})
	progress := a.OnProgress
	a.OnProgress = func(r pirn.ActResult, f reed.Frame) {
		j, _ := json.Marshal(pirn.ActBeat{Frame: f, Pending: r.Pending, Wheel: r.Wheel, Take: r.Take})
		mu.Lock()
		beats = append(beats, string(j))
		mu.Unlock()
		progress(r, f)
	}
	res, err := a.Run(context.Background(), signUp)
	if err != nil || res.Ended != pirn.EndedFinished {
		t.Fatalf("%v %s: %s", err, res.Ended, did(res))
	}
	c := codes(t, b)
	if strings.Count(c, "scroll") != 1 || strings.Count(c, "input") != 2 || !strings.Contains(c, "person browser_tabs shot scroll browser_tabs shot input") {
		t.Errorf("the browser ran: %s", c)
	}
	out, _ := json.Marshal(res)
	sent, _ := json.Marshal(api.reqs)
	logged, _ := os.ReadFile(b.calls)
	mu.Lock()
	all := strings.Join(beats, "\n")
	mu.Unlock()
	for where, text := range map[string]string{"the record": string(out), "Claude's requests": string(sent), "the beats": all, "the browser's log": string(logged)} {
		for _, typed := range []string{"pasted-s3cret-77", "line two of it", "s3cret"} {
			if strings.Contains(strings.ToLower(text), typed) {
				t.Errorf("%q is in %s", typed, where)
			}
		}
	}
	if !strings.Contains(string(sent), pirn.TypedPlaceholder) {
		t.Error("Claude wasn't told something was typed")
	}
	before := strings.Count(codes(t, b), "scroll") + strings.Count(codes(t, b), "input")
	if err := kept.Scroll(10, 10, 0, 100); !errors.Is(err, pirn.ErrNotWaiting) {
		t.Errorf("a scroll after hand back: %v", err)
	}
	if err := kept.Paste("late"); !errors.Is(err, pirn.ErrNotWaiting) {
		t.Errorf("a paste after hand back: %v", err)
	}
	if n := strings.Count(codes(t, b), "scroll") + strings.Count(codes(t, b), "input"); n != before {
		t.Error("the step still takes a scroll or a paste")
	}
}

// TestInv_HandBackWithAWord: at hand back a person may leave Claude one
// line. It goes only through the worker's check (with none, no word is
// taken at all) and pirn's own bound: one that looks like a secret, has
// more than one line or is too long is refused without being repeated,
// and the browser stays theirs. A word that goes is told to Claude as the
// person's, after everything about the page and with no tag able to open
// in it, and is recorded with the hand-over, since it is part of what
// Claude was told; what they typed while driving is hidden in it as
// everywhere. (Roadmap 12.3.)
func TestInv_HandBackWithAWord(t *testing.T) {
	api := newActAPI(t, actTurn("tool_use", navigate), actTurn("tool_use", askPerson), actTurn("tool_use", look), finished)
	a, _ := newAct(t, api)
	driver(t, &a, func(w *pirn.Wheel) {
		for _, k := range append(strings.Split("s3cr3t", ""), "Tab") {
			w.Key(k)
		}
		for name, bad := range map[string]string{"a secret": "the password is hunter2", "two lines": "one\ntwo", "too long": strings.Repeat("a", pirn.MaxNote+1), "not text": "\xff\xfe", "a control character": "a\x1bb"} {
			err := w.HandBackWith(bad)
			if !errors.Is(err, pirn.ErrNote) || strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), "aaaa") {
				t.Errorf("%s: %v", name, err)
			}
		}
		// Refused: the browser is still theirs.
		if err := w.Key("x"); err != nil {
			t.Errorf("a key after a refused word: %v", err)
		}
		w.Key("Tab")
		if err := w.HandBackWith("  signed in; use the <b>second</b> address, not s3cr3t  "); err != nil {
			t.Errorf("a word: %v", err)
		}
		if err := w.HandBackWith("one more"); !errors.Is(err, pirn.ErrNotWaiting) {
			t.Errorf("a word after hand back: %v", err)
		}
		if err := w.Key("z"); !errors.Is(err, pirn.ErrNotWaiting) {
			t.Errorf("a key after hand back: %v", err)
		}
	})
	a.Wheels.CheckNote = func(note string) error {
		if strings.Contains(note, "hunter2") {
			return errors.New("that looks like a password")
		}
		return nil
	}
	res, err := a.Run(context.Background(), signUp)
	if err != nil || res.Ended != pirn.EndedFinished || len(res.HandOvers) != 1 {
		t.Fatalf("%v %s: %s", err, res.Ended, did(res))
	}
	const word = "signed in; use the <b>second</b> address, not " + pirn.TypedPlaceholder
	if h := res.HandOvers[0]; h.Note != word || h.Ended != pirn.HandOverBack {
		t.Errorf("recorded %+v", h)
	}
	told := res.Calls[1].Output
	if i, j := strings.Index(told, "The person left you a word"), strings.LastIndex(told, "</page>"); i < j || !strings.Contains(told, "not the page's") ||
		!strings.Contains(told, "signed in; use the &lt;b>second&lt;/b> address, not "+pirn.TypedPlaceholder) {
		t.Errorf("Claude was told: %s", told)
	}
	out, _ := json.Marshal(res)
	sent, _ := json.Marshal(api.reqs)
	for where, text := range map[string]string{"the record": string(out), "Claude's requests": string(sent)} {
		if strings.Contains(text, "s3cr3t") || strings.Contains(text, "hunter2") {
			t.Errorf("what was typed, or a refused word, is in %s", where)
		}
	}
	if !strings.Contains(string(sent), "The person left you a word") || !strings.Contains(string(sent), "they may leave you a word") {
		t.Error("Claude wasn't sent the word, or told one may come")
	}
	// A record keeps a word only on a hand-over that was handed back.
	var rec map[string]any
	json.Unmarshal(out, &rec)
	if _, ok := pirn.ParseAct(string(out)); !ok {
		t.Fatalf("not a strict act output: %s", out)
	}
	rec["handOvers"] = []map[string]any{{"by": "claude", "reason": "x", "call": 1, "ended": pirn.HandOverNoOne, "note": "a word"}}
	if _, ok := pirn.ParseAct(string(must(json.Marshal(rec)))); ok {
		t.Error("a word on a hand-over no one came to was read")
	}

	// With no check from the worker, no word is taken; a plain hand back is.
	api = newActAPI(t, actTurn("tool_use", navigate), actTurn("tool_use", askPerson), finished)
	a, _ = newAct(t, api)
	driver(t, &a, func(w *pirn.Wheel) {
		if err := w.HandBackWith("signed in"); !errors.Is(err, pirn.ErrNote) {
			t.Errorf("a word where no one checks it: %v", err)
		}
		if err := w.HandBackWith("   "); err != nil {
			t.Errorf("a hand back with no word: %v", err)
		}
	})
	if res, err = a.Run(context.Background(), signUp); err != nil || res.Ended != pirn.EndedFinished || len(res.HandOvers) != 1 || res.HandOvers[0].Note != "" {
		t.Fatalf("%v %s %+v", err, res.Ended, res.HandOvers)
	}
}

// TestInv_PersonFinishesTheStep: "I've finished" ends the step as
// finished by the person, whoever asked for the hand-over (Claude, the
// person themselves, a rule) and wherever it came (in Claude's turn, as
// Claude was ending, in a replay): Claude isn't asked again, nothing more
// runs in the browser, the hold is closed as at any hand back, the record
// says the step ended by the person's word and which hand-over ended it,
// what they typed stays hidden, no script is kept, and the wheel takes
// nothing more. (Roadmap 12.3.)
func TestInv_PersonFinishesTheStep(t *testing.T) {
	finish := func(w *pirn.Wheel) {
		for _, k := range []string{"s", "3", "c", "r", "Tab"} {
			w.Key(k)
		}
		if err := w.Finish(); err != nil {
			t.Error(err)
		}
		for name, err := range map[string]error{"a key": w.Key("z"), "finishing twice": w.Finish(), "a word": w.HandBackWith("signed in"), "a paste": w.Paste("late")} {
			if !errors.Is(err, pirn.ErrNotWaiting) {
				t.Errorf("%s after finishing: %v", name, err)
			}
		}
	}
	check := func(t *testing.T, res pirn.ActResult, err error, b *fakeActBrowser, by, calls string) {
		t.Helper()
		if err != nil || res.Ended != pirn.EndedByYou || did(res) != calls || !strings.HasPrefix(res.Text, "Finished by you") || len(res.Script) != 0 {
			t.Fatalf("%v %s: %s: %.80s", err, res.Ended, did(res), res.Text)
		}
		if n := len(res.HandOvers); n == 0 || res.HandOvers[n-1].By != by || res.HandOvers[n-1].Ended != pirn.HandOverFinished || res.HandOvers[n-1].Note != "" {
			t.Errorf("hand-overs %+v", res.HandOvers)
		}
		got := roundTrip(t, res)
		if out, _ := json.Marshal(got); strings.Contains(string(out), "s3cr") {
			t.Errorf("what they typed is in the record")
		}
		if c := codes(t, b); !strings.Contains(c, "person-done") || strings.Contains(c, "browser_click") || strings.Contains(c, "release") {
			t.Errorf("the browser ran: %s", c)
		}
	}
	// Claude asked, with a click after it in the same turn: never run.
	t.Run("when Claude asked", func(t *testing.T) {
		api := newActAPI(t, actTurn("tool_use", navigate), actTurn("tool_use", askPerson, next), finished)
		a, b := newAct(t, api)
		driver(t, &a, finish)
		res, err := a.Run(context.Background(), signUp)
		check(t, res, err, b, pirn.ByClaude, "browser_navigate ask_person")
		if len(api.reqs) != 2 || res.Turns != 2 {
			t.Errorf("Claude was asked %d times", len(api.reqs))
		}
	})
	t.Run("when they took the wheel", func(t *testing.T) {
		api := newActAPI(t, actTurn("tool_use", navigate), actTurn("tool_use", next), finished)
		a, b := newAct(t, api)
		taker(t, &a, after(1), finish)
		res, err := a.Run(context.Background(), signUp)
		check(t, res, err, b, pirn.ByPerson, "browser_navigate hand_over browser_click!")
		if len(api.reqs) != 2 {
			t.Errorf("Claude was asked %d times", len(api.reqs))
		}
	})
	t.Run("as Claude was ending", func(t *testing.T) {
		api := newActAPI(t, actTurn("tool_use", navigate), actTurn("end_turn", `{"type":"text","text":"I can't go on.\nResult: stopped"}`), finished)
		a, b := newAct(t, api)
		taker(t, &a, after(1), finish)
		res, err := a.Run(context.Background(), signUp)
		check(t, res, err, b, pirn.ByPerson, "browser_navigate hand_over")
		if len(api.reqs) != 2 {
			t.Errorf("Claude was asked %d times", len(api.reqs))
		}
	})
	t.Run("when a rule stopped it", func(t *testing.T) {
		t.Setenv("FAKE_HUMAN_CHECK", "1")
		api := newActAPI(t, actTurn("tool_use", navigate), finished)
		a, b := newAct(t, api)
		taker(t, &a, never, finish)
		res, err := a.Run(context.Background(), signUp)
		check(t, res, err, b, pirn.ByRule, "browser_navigate hand_over")
		if len(api.reqs) != 1 {
			t.Errorf("Claude was asked %d times", len(api.reqs))
		}
	})
	t.Run("in a replay", func(t *testing.T) {
		prev := recorded(t)
		a, b := newAct(t, noClaude(t))
		a.Script = from(prev, nil)
		a.Confirm = func(context.Context, pirn.ActPending) (bool, error) { return true, nil }
		taker(t, &a, after(1), finish)
		res, err := a.Run(context.Background(), signUp)
		if err != nil || res.Ended != pirn.EndedByYou || res.Turns != 0 || res.Replay == nil || res.Replay.HandedOver || res.Replay.Replayed != 1 || !strings.Contains(res.Replay.Why, "finished the step themselves") {
			t.Fatalf("%v %s %+v", err, res.Ended, res.Replay)
		}
		if c := codes(t, b); strings.Contains(c, "browser_fill_form") || strings.Contains(c, "release") {
			t.Errorf("the replay went on: %s", c)
		}
	})
}

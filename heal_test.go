package pirn_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/heedle-ai/pirn"
	"github.com/heedle-ai/reed"
	"github.com/heedle-ai/shuttle/plan"
)

// What an act step's replay does with a page that changed a little
// (roadmap 12.2). The rules themselves are tested in heal_internal_test.go.

// TestInv_ReplayHandOverNamesWhatChanged: a page that gained one line
// since it was recorded hands over naming that line, in the record and in
// what Claude is told, and not the line after it, which only moved down.
// (Roadmap 12.2: line by line, the reason was `"- button \"Next\"" is now
// "- generic: 1"`.)
func TestInv_ReplayHandOverNamesWhatChanged(t *testing.T) {
	prev := recorded(t)
	t.Setenv("FAKE_PAGE_CHANGES", "1")
	api := newActAPI(t, finished)
	a, _ := newAct(t, api)
	a.Script = from(prev, nil)
	res, err := a.Run(context.Background(), signUp)
	if err != nil {
		t.Fatal(err)
	}
	rp := res.Replay
	if rp == nil || !rp.HandedOver || rp.At != 1 || !strings.Contains(rp.Why, `it now has "- generic: 1"`) || strings.Contains(rp.Why, "button") {
		t.Fatalf("replay: %+v", rp)
	}
	if told := toldClaude(api); !strings.Contains(told, `because the page differs from the one recorded: it now has "- generic: 1".`) {
		t.Errorf("Claude was told: %s", told)
	}
}

// toldClaude is the first message Claude was sent.
func toldClaude(api *actAPI) string {
	var told string
	json.Unmarshal(must(json.Marshal(api.reqs[0]["messages"].([]any)[0].(map[string]any)["content"].([]any)[0].(map[string]any)["text"])), &told)
	return told
}

// volunteer is the page of these tests as Playwright MCP's snapshot shows
// a form: the page's body, a headline, and the form in a block of its own,
// each field in its label's.
const volunteer = `- generic [active] [ref=e1]:
  - heading "Volunteer" [level=1] [ref=e2]
  - generic [ref=e3]:
    - generic [ref=e4]:
      - text: Name
      - textbox "Name" [ref=e5]
    - generic [ref=e6]:
      - text: Email
      - textbox "Email" [ref=e7]
    - button "Next" [ref=e8]`

// What can change on it. Somewhere else: a banner with a button of its
// own above the page, and the headline reworded.
var (
	elsewhere = strings.Replace(strings.Replace(volunteer, `  - heading "Volunteer" [level=1] [ref=e2]`,
		"  - region \"Cookies\" [ref=e20]:\n    - paragraph [ref=e21]: We use cookies.\n    - button \"Accept\" [ref=e22]\n  - heading \"Volunteer with us\" [level=1] [ref=e2]", 1), "[ref=e3]", "[ref=e30]", 1)
	// In the form: a field added, two labels swapped, a line of text.
	fieldAdded = strings.Replace(volunteer, "    - button", "    - generic [ref=e40]:\n      - text: Company\n      - textbox \"Company\" [ref=e41]\n    - button", 1)
	swapped    = strings.NewReplacer("text: Name", "text: Email", `textbox "Name" [ref=e5]`, `textbox "Email" [ref=e5]`, "text: Email", "text: Name", `textbox "Email" [ref=e7]`, `textbox "Name" [ref=e7]`).Replace(volunteer)
	formText   = strings.Replace(volunteer, "    - button", "    - paragraph [ref=e42]: We reply within a week.\n    - button", 1)
)

// tolerantSignUp is signUp as a program that says :replay "tolerant".
var tolerantSignUp = func() pirn.ActQuestion { q := signUp; q.Tolerant = true; return q }()

// servePage has the fake browser show snapshot once a page is opened, and
// returns how to change what it shows.
func servePage(t *testing.T, snapshot string) func(string) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "page")
	set := func(s string) {
		if err := os.WriteFile(f, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	set(snapshot)
	t.Setenv("FAKE_PAGE", f)
	return set
}

// recordedAs is a first run, by Claude, of q: open, read, fill, ask, send.
func recordedAs(t *testing.T, q pirn.ActQuestion) pirn.ActResult {
	t.Helper()
	api := newActAPI(t, actTurn("tool_use", navigate), actTurn("tool_use", look), actTurn("tool_use", fillName), actTurn("tool_use", askToSend), actTurn("tool_use", next), finished)
	a, _ := newAct(t, api)
	a.Confirm = func(context.Context, pirn.ActPending) (bool, error) { return true, nil }
	res, err := a.Run(context.Background(), q)
	if err != nil || res.Ended != pirn.EndedFinished || len(res.Script) != 4 {
		t.Fatalf("%v %+v", err, res)
	}
	return roundTrip(t, res)
}

// again runs q with prev as the script the last run kept, Claude playing
// turns (none: Claude must not be asked), and a person who says yes.
func again(t *testing.T, q pirn.ActQuestion, prev pirn.ActResult, turns ...string) (pirn.ActResult, *actAPI, *fakeActBrowser, *int) {
	t.Helper()
	api := noClaude(t)
	if len(turns) > 0 {
		api = newActAPI(t, turns...)
	}
	a, b := newAct(t, api)
	asked := 0
	a.Script = from(prev, nil)
	a.Confirm = func(context.Context, pirn.ActPending) (bool, error) { asked++; return true, nil }
	res, err := a.Run(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	return roundTrip(t, res), api, b, &asked
}

// TestInv_TolerantReplayCarriesOnOverAChangeElsewhere: with
// :replay "tolerant" a recorded action runs although the page changed (a
// banner with a button of its own appeared, the headline was reworded),
// because its element is found by role and name as before, on the same
// line of a form that is, line for line, the one recorded. An exact
// replay, the default, hands the same page to Claude before the first
// action on it, as it always did. A step keeps where its elements sat
// (the form's lines, their SHA-256, the element's line) only when its
// program says tolerant. (Roadmap 12.2.)
func TestInv_TolerantReplayCarriesOnOverAChangeElsewhere(t *testing.T) {
	set := servePage(t, volunteer)
	exact, prev := recordedAs(t, signUp), recordedAs(t, tolerantSignUp)
	form := "- generic:\n  - generic:\n    - text: Name\n    - textbox \"Name\"\n  - generic:\n    - text: Email\n    - textbox \"Email\"\n  - button \"Next\""
	fill, click := prev.Script[1], prev.Script[3]
	if !reflect.DeepEqual(fill.Places, []pirn.Place{{Region: 0, Line: 3}}) || len(fill.Regions) != 1 || fill.Regions[0].Text != form || len(fill.Regions[0].SHA) != 64 ||
		!reflect.DeepEqual(click.Places, []pirn.Place{{Region: 0, Line: 7}}) || click.Regions[0].SHA != fill.Regions[0].SHA {
		t.Fatalf("the script keeps: %+v %+v", fill, click)
	}
	// Opening a page and a confirmation are on no element: they keep none.
	for _, st := range append([]pirn.ScriptStep{prev.Script[0], prev.Script[2]}, exact.Script...) {
		if len(st.Regions)+len(st.Places) != 0 {
			t.Errorf("%s keeps %+v %+v", st.Tool, st.Regions, st.Places)
		}
	}
	set(elsewhere)
	// Exact, the default: nothing is done on the changed page.
	res, _, b, _ := again(t, signUp, exact, finished)
	if rp := res.Replay; rp == nil || rp.Replayed != 1 || rp.At != 2 || !rp.HandedOver || strings.Contains(codes(t, b), "browser_fill_form") {
		t.Errorf("an exact replay: %+v, browser %s", res.Replay, codes(t, b))
	}
	// Tolerant: the form is filled in, and the send is Claude's to ask about.
	res, api, b, asked := again(t, tolerantSignUp, prev, actTurn("tool_use", look), actTurn("tool_use", askToSend), actTurn("tool_use", next), finished)
	rp := res.Replay
	if rp == nil || rp.Replayed != 2 || rp.At != 3 || !rp.HandedOver || !strings.Contains(rp.Why, "a replay never sends over a change") || res.Ended != pirn.EndedFinished || *asked != 1 {
		t.Fatalf("a tolerant replay: %+v, ended %s, asked %d", rp, res.Ended, *asked)
	}
	if c := codes(t, b); strings.Count(c, "browser_fill_form") != 1 || strings.Count(c, "release") != 1 || !res.Calls[1].Replayed || res.Calls[1].Tool != "browser_fill_form" || res.Calls[2].Replayed {
		t.Errorf("browser %s, calls %+v", c, res.Calls)
	}
	if told := toldClaude(api); !strings.Contains(told, "It stopped before action 3 of 4, because the page changed since the recorded run") || !strings.Contains(told, "2. browser_fill_form") {
		t.Errorf("Claude was told: %s", told)
	}
}

// TestInv_TolerantReplayIsExactOnAnUnchangedPage: on the page as it was
// recorded, a tolerant replay does exactly what an exact one does: the
// same calls to the browser in the same order, no call to Claude, the
// same record of the replay, and its own script the one it replayed.
// (Roadmap 12.2: tolerance must cost nothing where nothing changed.)
func TestInv_TolerantReplayIsExactOnAnUnchangedPage(t *testing.T) {
	servePage(t, volunteer)
	var ran []string
	for _, q := range []pirn.ActQuestion{signUp, tolerantSignUp} {
		prev := recordedAs(t, q)
		res, _, b, asked := again(t, q, prev)
		if res.Ended != pirn.EndedFinished || res.Turns != 0 || *asked != 1 || !reflect.DeepEqual(*res.Replay, pirn.ActReplay{From: "r1", Record: strings.Repeat("c", 40), Steps: 4, Replayed: 4}) {
			t.Fatalf("tolerant %v: %+v %+v", q.Tolerant, res, res.Replay)
		}
		for i := range res.Script {
			res.Script[i].Replayed = false
		}
		if !reflect.DeepEqual(res.Script, prev.Script) {
			t.Errorf("tolerant %v: the replay's script differs:\n%+v\n%+v", q.Tolerant, res.Script, prev.Script)
		}
		ran = append(ran, codes(t, b))
	}
	if ran[0] != ran[1] || !strings.Contains(ran[0], "browser_fill_form") {
		t.Errorf("the browser ran, exact:\n%s\ntolerant:\n%s", ran[0], ran[1])
	}
}

// TestInv_TolerantReplayHandsOverWhenItsFormChanged: a tolerant replay
// does nothing on a form that isn't, line for line, the one recorded: a
// field added to it, two of its labels swapped (the recorded name is
// still there, on another box: it is never taken for the recorded one),
// or a line of text in it hands over before the first action on it,
// saying what changed in the form; so does a script that kept no form
// for its elements, as every script recorded before roadmap 12.2 did.
func TestInv_TolerantReplayHandsOverWhenItsFormChanged(t *testing.T) {
	set := servePage(t, volunteer)
	exact, prev := recordedAs(t, signUp), recordedAs(t, tolerantSignUp)
	for name, c := range map[string]struct {
		page, why string
		prev      pirn.ActResult
	}{
		"field added": {fieldAdded, `it now has "- textbox \"Company\""; the replay didn't carry on, because the form around getByRole("textbox", { name: "Name", exact: true }) changed`, prev},
		"swapped":     {swapped, `it now has "- textbox \"Name\""; the replay didn't carry on, because the form around getByRole("textbox", { name: "Name", exact: true }) changed`, prev},
		"form text":   {formText, `it now has "- paragraph: We reply within a week."; the replay didn't carry on, because the form around getByRole("textbox", { name: "Name", exact: true }) changed`, prev},
		"old script":  {elsewhere, "the replay didn't carry on, because the script didn't keep the form its element sat in", exact},
	} {
		t.Run(name, func(t *testing.T) {
			set(c.page)
			res, _, b, asked := again(t, tolerantSignUp, c.prev, finished)
			rp := res.Replay
			if rp == nil || rp.Replayed != 1 || rp.At != 2 || !rp.HandedOver || !strings.HasSuffix(rp.Why, c.why) {
				t.Fatalf("replay: %+v", rp)
			}
			if c := codes(t, b); strings.Contains(c, "browser_fill_form") || strings.Contains(c, "browser_click") || *asked != 0 {
				t.Errorf("it acted on the changed form: %s", c)
			}
		})
	}
}

// TestInv_TolerantReplayNeverSends: a send is never tolerated. A
// confirmation, and the action after one, replay only on exactly the
// recorded page, whatever their own form looks like; and once any action
// ran on a page that differed, the replay hands over at the next
// confirmation without asking the person, so that Claude reads the page
// and says afresh what will be sent. A step that sends without asking has
// no confirmation to hand over at: it always replays exactly, and keeps
// no forms. (Roadmap 12.2.)
func TestInv_TolerantReplayNeverSends(t *testing.T) {
	set := servePage(t, volunteer)
	prev := recordedAs(t, tolerantSignUp)
	replay := func(t *testing.T, change func(a *pirn.Act)) (pirn.ActResult, string, int) {
		set(volunteer)
		a, b := newAct(t, newActAPI(t, finished))
		asked := 0
		a.Script = from(prev, nil)
		a.Confirm = func(context.Context, pirn.ActPending) (bool, error) { asked++; return true, nil }
		change(&a)
		res, err := a.Run(context.Background(), tolerantSignUp)
		if err != nil {
			t.Fatal(err)
		}
		return res, codes(t, b), asked
	}
	t.Run("the confirmation", func(t *testing.T) {
		// The page changes, elsewhere, once the form is filled in.
		res, c, asked := replay(t, func(a *pirn.Act) {
			a.OnProgress = func(r pirn.ActResult, _ reed.Frame) {
				if len(r.Calls) == 2 {
					set(elsewhere)
				}
			}
		})
		if rp := res.Replay; rp.Replayed != 2 || rp.At != 3 || !rp.HandedOver || !strings.Contains(rp.Why, "a send is only replayed on exactly the recorded page") || asked != 0 || strings.Contains(c, "release") {
			t.Errorf("%+v, asked %d, browser %s", rp, asked, c)
		}
	})
	t.Run("after a change that went away", func(t *testing.T) {
		// The form is filled in on a page that differed; by the
		// confirmation the page is the recorded one again. The recorded
		// summary still isn't put to the person: Claude reads the page.
		res, c, asked := replay(t, func(a *pirn.Act) {
			a.OnProgress = func(r pirn.ActResult, _ reed.Frame) {
				switch len(r.Calls) {
				case 1:
					set(elsewhere)
				case 2:
					set(volunteer)
				}
			}
		})
		if rp := res.Replay; rp.Replayed != 2 || rp.At != 3 || !rp.HandedOver || !strings.Contains(rp.Why, "a replay never sends over a change") || asked != 0 || strings.Contains(c, "release") {
			t.Errorf("%+v, asked %d, browser %s", rp, asked, c)
		}
	})
	t.Run("the click that sends", func(t *testing.T) {
		// It changes while the person is asked: their yes is for the page
		// they saw, and the recorded click for the page recorded.
		res, c, asked := replay(t, func(a *pirn.Act) {
			a.Confirm = func(context.Context, pirn.ActPending) (bool, error) { set(elsewhere); return true, nil }
		})
		if rp := res.Replay; rp.Replayed != 3 || rp.At != 4 || !rp.HandedOver || !strings.Contains(rp.Why, "a send is only replayed on exactly the recorded page") || asked != 0 || strings.Contains(c, "release") || strings.Contains(c, "browser_click") {
			t.Errorf("%+v, browser %s", rp, c)
		}
	})
	t.Run("sends without asking", func(t *testing.T) {
		set(volunteer)
		freely := tolerantSignUp
		freely.SendFreely = true
		a, _ := newAct(t, newActAPI(t, actTurn("tool_use", navigate), actTurn("tool_use", fillName), actTurn("tool_use", next), finished))
		first, err := a.Run(context.Background(), freely)
		if err != nil || len(first.Script) != 3 {
			t.Fatalf("%v %+v", err, first.Script)
		}
		first = roundTrip(t, first)
		for _, st := range first.Script {
			if len(st.Regions)+len(st.Places) != 0 {
				t.Errorf("%s keeps %+v", st.Tool, st.Places)
			}
		}
		set(elsewhere)
		a, b := newAct(t, newActAPI(t, finished))
		a.Script = from(first, nil)
		res, err := a.Run(context.Background(), freely)
		if rp := res.Replay; err != nil || rp.Replayed != 1 || rp.At != 2 || !rp.HandedOver || strings.Contains(rp.Why, "carry on") || strings.Contains(codes(t, b), "browser_fill_form") {
			t.Errorf("%v %+v, browser %s", err, res.Replay, codes(t, b))
		}
	})
}

// TestInv_TolerantReplayTrustsNothingBesideAPassword: a tolerant replay
// carries on over nothing on a page with a field for a password, a code
// or a card: one the outline names (Playwright reads every frame), or one
// only the browser can tell (a password field under another label), or
// when the browser can't say; and a page asking for a card stops it
// before anything else, as it stops every replay. (Roadmap 12.2.)
func TestInv_TolerantReplayTrustsNothingBesideAPassword(t *testing.T) {
	set := servePage(t, volunteer)
	prev := recordedAs(t, tolerantSignUp)
	beside := func(label string) string {
		return strings.Replace(elsewhere, "  - heading", fmt.Sprintf("  - generic [ref=e50]:\n    - text: %s\n    - textbox %q [ref=e51]\n  - heading", label, label), 1)
	}
	for name, c := range map[string]struct{ page, browser, why string }{
		"named":     {beside("Password"), "", "a field for a password, a code or a card"},
		"a code":    {beside("One-time code"), "", "a field for a password, a code or a card"},
		"unnamed":   {beside("Member code"), "1", "a field for a password, a code or a card"},
		"can't say": {elsewhere, "error", "a field for a password, a code or a card"},
		"a card":    {beside("Card number"), "", "the page asks for a card, and a replay never pays"},
	} {
		t.Run(name, func(t *testing.T) {
			set(c.page)
			if c.browser != "" {
				t.Setenv("FAKE_HAS_PASSWORD", c.browser)
			}
			res, _, b, _ := again(t, tolerantSignUp, prev, finished)
			if rp := res.Replay; rp.Replayed != 1 || rp.At != 2 || !rp.HandedOver || !strings.Contains(rp.Why, c.why) || strings.Contains(codes(t, b), "browser_fill_form") {
				t.Errorf("%+v, browser %s", rp, codes(t, b))
			}
		})
	}
	// The control: the same page without the field is carried on over.
	set(beside("Member code"))
	if res, _, _, _ := again(t, tolerantSignUp, prev, finished); res.Replay.Replayed != 2 {
		t.Errorf("the control: %+v", res.Replay)
	}
}

// TestInv_TolerantReplayHandsOverAPageTooBigToCompare: when the page and
// the recorded one are too big for an edit script (sley.ErrTooBig), a
// tolerant replay hands over at once rather than carry on over a change
// it can't name, though the action's own form is unchanged. (Roadmap
// 12.2: handed over, never waited on.)
func TestInv_TolerantReplayHandsOverAPageTooBigToCompare(t *testing.T) {
	lines := func(n int, mark string) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "  - text: %s%d\n", mark, i)
		}
		return b.String()
	}
	page := func(news string) string {
		return strings.Replace(volunteer, "  - heading", news+"  - heading", 1)
	}
	set := servePage(t, page(lines(500, "")))
	prev := recordedAs(t, tolerantSignUp)
	if len(prev.Script[1].Outline) >= pirn.MaxOutline-4 {
		t.Fatalf("the recorded outline was cut: %d bytes", len(prev.Script[1].Outline))
	}
	set(page(lines(9000, "x")))
	res, _, b, _ := again(t, tolerantSignUp, prev, finished)
	if rp := res.Replay; rp.Replayed != 1 || rp.At != 2 || !rp.HandedOver || !strings.Contains(rp.Why, "the page is too big to compare with the recorded one") || strings.Contains(codes(t, b), "browser_fill_form") {
		t.Errorf("%+v", rp)
	}
	// The control: as many lines changed, few enough to compare.
	set(page(lines(500, "x")))
	if res, _, _, _ := again(t, tolerantSignUp, prev, finished); res.Replay.Replayed != 2 {
		t.Errorf("the control: %+v", res.Replay)
	}
}

// TestInv_TolerantKeepsFormsWithDetailsAsPlaceholders: the form a step
// keeps hides the person's details as the rest of the record does, and is
// compared the same way: a form showing the person's name is kept with
// its placeholder, and found again. (Roadmap 12.2; review 51.)
func TestInv_TolerantKeepsFormsWithDetailsAsPlaceholders(t *testing.T) {
	signedIn := strings.Replace(volunteer, "    - button", "    - paragraph [ref=e9]: Signed in as Ada Lovelace\n    - button", 1)
	set := servePage(t, signedIn)
	q := tolerantSignUp
	q.Uses = []string{"name"}
	profile := func(context.Context, string) (string, bool, error) { return "Ada Lovelace", true, nil }
	a, _ := newAct(t, newActAPI(t, actTurn("tool_use", navigate), actTurn("tool_use", fillName), finished))
	a.Profile = profile
	first, err := a.Run(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	first = roundTrip(t, first)
	if len(first.Script) != 2 || len(first.Script[1].Regions) != 1 || !strings.Contains(first.Script[1].Regions[0].Text, "Signed in as ⟨name⟩") || strings.Contains(string(must(json.Marshal(first))), "Lovelace") {
		t.Fatalf("script: %+v", first.Script)
	}
	set(strings.Replace(signedIn, `"Volunteer"`, `"Volunteer today"`, 1))
	a, b := newAct(t, noClaude(t))
	a.Profile, a.Script = profile, from(first, nil)
	res, err := a.Run(context.Background(), q)
	if err != nil || res.Replay == nil || res.Replay.Replayed != 2 || res.Replay.HandedOver || strings.Count(codes(t, b), "browser_fill_form") != 1 {
		t.Errorf("%v %+v, browser %s", err, res.Replay, codes(t, b))
	}
}

// TestInv_TolerantReachesTheStep: :replay "tolerant" is an option beside
// "on" and "off", and reaches the step through act's command: its script
// keeps where its elements sat. Without it, exact stays the default: the
// script keeps none. (Roadmap 12.2.)
func TestInv_TolerantReachesTheStep(t *testing.T) {
	servePage(t, volunteer)
	args := []string{"Sign me up.", "https://forms.example.org/volunteer"}
	if _, ok := pirn.ActHosts(append(args, pirn.Replay, pirn.ReplayTolerant)); !ok || pirn.ReplayTolerant != "tolerant" {
		t.Error(`:replay "tolerant" isn't an option`)
	}
	for _, bad := range [][]string{{pirn.Replay, "Tolerant"}, {pirn.Replay, "tolerant", pirn.Replay, "on"}, {pirn.Replay, "lenient"}} {
		if _, ok := pirn.ActHosts(append(args, bad...)); ok {
			t.Errorf("%q accepted", bad)
		}
	}
	for _, c := range []struct {
		opts []string
		kept int
	}{{nil, 0}, {[]string{pirn.Replay, "on"}, 0}, {[]string{pirn.Replay, "tolerant"}, 1}, {[]string{pirn.SendFreely, pirn.Replay, "tolerant"}, 0}} {
		a, _ := newAct(t, newActAPI(t, actTurn("tool_use", navigate), actTurn("tool_use", fillName), finished))
		out, err := pirn.ActCommand(a)(context.Background(), plan.Input{NodeID: "n1", Args: append(args, c.opts...)})
		r, ok := pirn.ParseAct(out)
		if err != nil || !ok || len(r.Script) != 2 || len(r.Script[1].Places) != c.kept {
			t.Errorf("%q: %v %+v", c.opts, err, r.Script)
		}
	}
}

// TestInv_KeptFormsAreStrict: a record whose script keeps a place for
// some of a step's targets but not each, a place in a region it doesn't
// keep or on a line the region doesn't have, a region without its
// SHA-256 or with more text than MaxRegion, isn't an act record, so it is
// never replayed. (Roadmap 12.2.)
func TestInv_KeptFormsAreStrict(t *testing.T) {
	servePage(t, volunteer)
	prev := recordedAs(t, tolerantSignUp)
	for name, change := range map[string]func(*pirn.ScriptStep){
		"no place":     func(st *pirn.ScriptStep) { st.Places = nil },
		"two places":   func(st *pirn.ScriptStep) { st.Places = append(st.Places, st.Places[0]) },
		"no region":    func(st *pirn.ScriptStep) { st.Places[0].Region = 1 },
		"before":       func(st *pirn.ScriptStep) { st.Places[0].Region = -1 },
		"past the end": func(st *pirn.ScriptStep) { st.Places[0].Line = 8 },
		"line -1":      func(st *pirn.ScriptStep) { st.Places[0].Line = -1 },
		"no hash":      func(st *pirn.ScriptStep) { st.Regions[0].SHA = "" },
		"too much":     func(st *pirn.ScriptStep) { st.Regions[0].Text = strings.Repeat("- text: x\n", pirn.MaxRegion/10+1) },
		"spare region": func(st *pirn.ScriptStep) { st.Regions = append(st.Regions, st.Regions[0]) },
	} {
		r := prev
		r.Script = append([]pirn.ScriptStep(nil), prev.Script...)
		st := &r.Script[1]
		st.Places, st.Regions = append([]pirn.Place(nil), st.Places...), append([]pirn.Region(nil), st.Regions...)
		change(st)
		if _, ok := pirn.ParseAct(string(must(json.Marshal(r)))); ok {
			t.Errorf("%s: accepted", name)
		}
	}
	// A region too big to keep as text is kept by its SHA-256 alone.
	r := prev
	r.Script = append([]pirn.ScriptStep(nil), prev.Script...)
	r.Script[1].Regions = []pirn.Region{{SHA: prev.Script[1].Regions[0].SHA}}
	if _, ok := pirn.ParseAct(string(must(json.Marshal(r)))); !ok {
		t.Error("a region kept by its SHA-256 alone isn't accepted")
	}
}

// TestInv_WikiSaysHowAPageMayChange: the wiki's section on a tolerant
// replay shows a program act accepts, the regions and places the fill of
// these tests' page keeps (exactly), and the bounds the code has.
func TestInv_WikiSaysHowAPageMayChange(t *testing.T) {
	page, err := os.ReadFile("docs/wiki/How-It-Works.md")
	if err != nil {
		t.Fatal(err)
	}
	_, sec, _ := strings.Cut(string(page), "### A page that changed a little")
	sec, _, _ = strings.Cut(sec, "\n### ")
	_, program, _ := strings.Cut(sec, "```lisp\n")
	program, _, _ = strings.Cut(program, "\n```")
	var args []string
	for _, m := range regexp.MustCompile(`"((?:[^"\\]|\\.)*)"|(:[a-z-]+)`).FindAllStringSubmatch(program, -1) {
		args = append(args, m[1]+m[2])
	}
	if hosts, ok := pirn.ActHosts(args); !ok || len(hosts) != 1 || !strings.HasPrefix(program, "(act ") || !strings.HasSuffix(program, `:replay "tolerant")`) {
		t.Errorf("the wiki's program: %q %v", args, hosts)
	}
	servePage(t, volunteer)
	fill := recordedAs(t, tolerantSignUp).Script[1]
	_, kept, _ := strings.Cut(sec, "```json\n")
	kept, _, _ = strings.Cut(kept, "\n```")
	var shown struct {
		Regions []pirn.Region `json:"regions"`
		Places  []pirn.Place  `json:"places"`
	}
	d := json.NewDecoder(strings.NewReader(kept))
	d.DisallowUnknownFields()
	if err := d.Decode(&shown); err != nil || !reflect.DeepEqual(shown.Regions, fill.Regions) || !reflect.DeepEqual(shown.Places, fill.Places) {
		t.Errorf("the wiki shows %+v (%v); the step keeps %+v %+v", shown, err, fill.Regions, fill.Places)
	}
	for _, want := range []string{
		fmt.Sprintf("over %d KiB (`MaxRegion`)", pirn.MaxRegion>>10),
		fmt.Sprintf("the %d KiB (`MaxOutline`)", pirn.MaxOutline>>10),
	} {
		if !strings.Contains(sec, want) {
			t.Errorf("the wiki doesn't say %q", want)
		}
	}
}

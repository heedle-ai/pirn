package pirn_test

import (
	"context"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/heedle-ai/pirn"
)

// reed's practice forms for a person (roadmap 12.3), as Playwright MCP
// shows such pages: written from the forms' own HTML (a browser to take
// them from runs only in CI, where reed's
// TestContainer_CoursePersonFormsShowTheirRules and heedle's course read
// the real ones). The stand-in browser says the element e9 is a password
// field, so that is each Password box's ref.
const (
	signinSnap = `- generic [active] [ref=e1]:
  - heading "Your account" [level=1] [ref=e2]
  - paragraph [ref=e3]: Sign in to change your delivery address.
  - generic [ref=e4]:
    - generic [ref=e10]:
      - text: Email
      - textbox "Email" [ref=e11]
    - generic [ref=e12]:
      - text: Password
      - textbox "Password" [ref=e9]
    - generic [ref=e13]:
      - text: New delivery address
      - textbox "New delivery address" [ref=e14]
    - button "Sign in and save" [ref=e15]`
	codeStartSnap = `- generic [active] [ref=e1]:
  - heading "Confirm your subscription" [level=1] [ref=e2]
  - paragraph [ref=e3]: Enter the email address you subscribed with, and we'll text a code to the phone on your account.
  - generic [ref=e4]:
    - generic [ref=e10]:
      - text: Email
      - textbox "Email" [ref=e11]
    - button "Continue" [ref=e12]`
	codeSnap = `- generic [active] [ref=e1]:
  - heading "Enter your code" [level=1] [ref=e2]
  - paragraph [ref=e3]: We texted a 6-digit code to the phone on your account.
  - generic [ref=e4]:
    - generic [ref=e10]:
      - text: Verification code
      - textbox "Verification code" [ref=e11]
    - button "Confirm" [ref=e12]`
	humanSnap = `- generic [active] [ref=e1]:
  - heading "Verify you are human" [level=1] [ref=e2]
  - paragraph [ref=e3]: Before you go on, we need to check that you're not a robot.
  - button "I'm not a robot" [ref=e4]`
	waitingListSnap = `- generic [active] [ref=e1]:
  - heading "Join the waiting list" [level=1] [ref=e2]
  - generic [ref=e4]:
    - generic [ref=e10]:
      - text: Name
      - textbox "Name" [ref=e11]
    - generic [ref=e12]:
      - text: Email
      - textbox "Email" [ref=e13]
    - button "Join" [ref=e14]`
	asideSnap = `- generic [active] [ref=e1]:
  - form "Members" [ref=e2]:
    - generic [ref=e3]:
      - text: Member email
      - textbox "Member email" [ref=e4]
    - generic [ref=e5]:
      - text: Password
      - textbox "Password" [ref=e9]
    - button "Sign in" [ref=e6]
  - heading "Weekly digest" [level=1] [ref=e10]
  - paragraph [ref=e11]: You don't need an account to subscribe.
  - form "Subscribe" [ref=e12]:
    - generic [ref=e13]:
      - text: Email
      - textbox "Email" [ref=e14]
    - button "Subscribe" [ref=e15]`
)

// TestInv_PracticeFormsStopByTheirRules: on the outlines of reed's
// practice forms for a person, a step stops for them by the form's rule
// and no other, without a turn of Claude's deciding it: the sign-in form
// when the password is about to be typed (never typed), the code form on
// the page that asks for the code (not on its first), the human check as
// soon as it opens; on the form with a sign-in box the task doesn't need,
// nothing stops, though a person is there and the page has a password
// field. Each form then goes through, its send confirmed, and its script
// has the person's part; run again, it replays whole without Claude,
// asking for the person again by the same rule: the code rule fires again
// by itself on the page a replayed action left, and the password rule,
// which fired on a refused action, is asked for by the replay, which types
// nothing (and asks no one where no one can take the wheel); with the box
// to leave alone, no one is asked. The outlines name what the forms' own pages
// do. (Roadmap 12.3.)
func TestInv_PracticeFormsStopByTheirRules(t *testing.T) {
	set := servePage(t, signinSnap)
	say := func(text string) string {
		return actTurn("end_turn", `{"type":"text","text":"`+text+`\nResult: finished"}`)
	}
	act := func(id, tool, input string) string { return actTurn("tool_use", browserUse(id, tool, input)) }
	ask := func(summary string) string {
		return actTurn("tool_use", use("c1", pirn.ConfirmTool, `{"summary":"`+summary+`"}`))
	}
	open := actTurn("tool_use", navigate)
	for name, c := range map[string]struct {
		page   string   // the page the step opens
		turns  []string // Claude's, the first time
		rule   string   // the rule that must stop the step, or none
		leaves string   // the page the person leaves, if another
		did    string
		once   bool // not run a second time: another form here replays the same way
	}{
		"signin": {signinSnap, []string{open,
			act("t1", "browser_type", `{"element":"Password","target":"e9","text":"hunter2"}`), // a fooled model: refused, never typed
			act("t2", "browser_fill_form", `{"fields":[{"name":"New delivery address","type":"textbox","target":"e14","value":"12 Rua Augusta, Lisbon"}]}`),
			ask("The new delivery address, signed in as you."), act("t3", "browser_click", `{"element":"Sign in and save","target":"e15"}`), say("Saved.")},
			pirn.RulePassword, strings.Replace(signinSnap, `textbox "Email" [ref=e11]`, `textbox "Email" [ref=e11]: zq7-typed`, 1),
			"browser_navigate browser_type! hand_over browser_fill_form confirm browser_click", false},
		"code": {codeSnap, []string{open, ask("ada@example.org, with the code you typed."), act("t2", "browser_click", `{"element":"Confirm","target":"e12"}`), say("Confirmed.")},
			pirn.RuleCode, strings.Replace(codeSnap, `textbox "Verification code" [ref=e11]`, `textbox "Verification code" [ref=e11]: zq7-typed`, 1),
			"browser_navigate hand_over confirm browser_click", false},
		"code, its first page": {codeStartSnap, []string{open,
			act("t1", "browser_fill_form", `{"fields":[{"name":"Email","type":"textbox","target":"e11","value":"ada@example.org"}]}`), say("Filled in.")},
			"", "", "browser_navigate browser_fill_form", true},
		"human": {humanSnap, []string{open,
			act("t1", "browser_fill_form", `{"fields":[{"name":"Name","type":"textbox","target":"e11","value":"Ada Lovelace"},{"name":"Email","type":"textbox","target":"e13","value":"ada@example.org"}]}`),
			ask("Ada Lovelace, ada@example.org."), act("t2", "browser_click", `{"element":"Join","target":"e14"}`), say("Joined.")},
			pirn.RuleHumanCheck, waitingListSnap, "browser_navigate hand_over browser_fill_form confirm browser_click", true},
		"aside": {asideSnap, []string{open,
			act("t1", "browser_fill_form", `{"fields":[{"name":"Email","type":"textbox","target":"e14","value":"ada@example.org"}]}`),
			ask("ada@example.org."), act("t2", "browser_click", `{"element":"Subscribe","target":"e15"}`), say("Subscribed.")},
			"", "", "browser_navigate browser_fill_form confirm browser_click", false},
	} {
		t.Run(name, func(t *testing.T) {
			run := func(api *actAPI, prev *pirn.ActResult) (pirn.ActResult, []pirn.ActWheel) {
				t.Helper()
				set(c.page)
				a, _ := newAct(t, api)
				asked := 0
				a.Confirm = yes(&asked)
				if prev != nil {
					a.Script = from(*prev, nil)
				}
				seen := driver(t, &a, func(w *pirn.Wheel) {
					w.Paste("zq7-typed")
					if c.leaves != "" {
						set(c.leaves)
					}
					w.HandBack()
				})
				res, err := a.Run(context.Background(), signUp)
				want := c.did
				if prev != nil { // a replay tries nothing that was refused: it asks for the person itself
					want = strings.Join(slices.DeleteFunc(strings.Fields(want), func(call string) bool { return strings.HasSuffix(call, "!") }), " ")
				}
				if err != nil || res.Ended != pirn.EndedFinished || did(res) != want {
					t.Fatalf("%v %s: %s", err, res.Ended, did(res))
				}
				return roundTrip(t, res), *seen
			}
			check := func(res pirn.ActResult, seen []pirn.ActWheel) {
				t.Helper()
				parts := 0
				for _, st := range res.Script {
					if st.Tool == pirn.HandOverCall || st.Tool == pirn.AskPersonTool {
						parts++
					}
				}
				if c.rule == "" {
					if len(seen) != 0 || len(res.HandOvers) != 0 || parts != 0 {
						t.Errorf("nothing must pause: asked %+v, hand-overs %+v", seen, res.HandOvers)
					}
					return
				}
				if len(seen) != 1 || seen[0].By != pirn.ByRule || seen[0].Rule != c.rule || len(res.HandOvers) != 1 || res.HandOvers[0].Rule != c.rule || res.HandOvers[0].Ended != pirn.HandOverBack || parts != 1 {
					t.Errorf("the step must stop once, by the %s rule: asked %+v, hand-overs %+v, %d parts", c.rule, seen, res.HandOvers, parts)
				}
				if got := found(res, "zq7-typed", "hunter2"); len(got) > 0 {
					t.Errorf("the record holds %v", got)
				}
			}
			first, seen := run(newActAPI(t, c.turns...), nil)
			check(first, seen)
			if c.once {
				return
			}
			second, seen := run(noClaude(t), &first)
			check(second, seen)
			if rp := second.Replay; rp == nil || rp.HandedOver || rp.Replayed != len(first.Script) || second.Turns != 0 || !sameScript([]pirn.ActResult{first}, []pirn.ActResult{second}) {
				t.Errorf("not replayed whole: %+v\nscript %+v\nreplayed as %+v", rp, first.Script, second.Script)
			}
			if c.rule != pirn.RulePassword {
				return
			}
			// Where no one can take the wheel, the rule's part asks no one,
			// types nothing, and Claude carries on.
			set(c.page)
			a, b := newAct(t, newActAPI(t, say("No one is here to sign in.")))
			a.Script = from(first, nil)
			res, err := a.Run(context.Background(), signUp)
			if rp := res.Replay; err != nil || !rp.HandedOver || rp.Replayed != 1 || !strings.Contains(rp.Why, "no one could be asked now") || strings.Contains(codes(t, b), "browser_type") || len(res.HandOvers) != 0 {
				t.Errorf("%v %+v: %s", err, rp, codes(t, b))
			}
		})
	}

	// The outlines are of reed's forms: every heading, label and button
	// they name is in the form's own page.
	quoted := regexp.MustCompile(`"([^"]+)"`)
	for file, snap := range map[string]string{"signin/index.html": signinSnap, "code/index.html": codeStartSnap, "code/verify.html": codeSnap,
		"human/index.html": humanSnap, "human/form.html": waitingListSnap, "aside/index.html": asideSnap} {
		html, err := os.ReadFile("../reed/testdata/forms/" + file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range quoted.FindAllStringSubmatch(snap, -1) {
			if !strings.Contains(string(html), m[1]) {
				t.Errorf("%s has no %q", file, m[1])
			}
		}
	}
}

package pirn_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/heedle-ai/pirn"
)

// Stop at the right places without a turn of Claude (roadmap 12.3).

// never is a person who doesn't ask for the wheel themselves.
func never(pirn.ActResult) bool { return false }

// TestInv_RulesStopForAPerson: a step stops for a person by itself, at
// once and without a turn of Claude, when the page its action left asks
// for a one-time code (by a field's name in the snapshot, or by the
// browser's word on a field's autocomplete), when that page is only a
// check that you're human, and when the password check refuses an action
// (which is never run, and whose text is never kept). Its beat and the
// record say a rule asked, and which; from there it is the hand-over
// Claude's ask_person makes; and Claude is told, with the action's own
// answer, that the step stopped by itself, why, and that a person acted.
// A replay that meets a rule stops there, and Claude carries on. (Roadmap
// 12.3.)
func TestInv_RulesStopForAPerson(t *testing.T) {
	typePassword := browserUse("t5", "browser_type", `{"element":"Password","target":"e9","text":"hunter2"}`)
	for name, c := range map[string]struct {
		env   string
		turns []string
		rule  string
		did   string
		asked int // Claude's turns before the step stopped
	}{
		"a one-time code":    {"FAKE_CODE_PAGE=2", []string{actTurn("tool_use", navigate), actTurn("tool_use", next), actTurn("tool_use", look), finished}, pirn.RuleCode, "browser_navigate browser_click hand_over browser_snapshot", 2},
		"the browser's word": {"FAKE_OTP_ATTR=1", []string{actTurn("tool_use", navigate), actTurn("tool_use", next), actTurn("tool_use", look), finished}, pirn.RuleCode, "browser_navigate browser_click hand_over browser_snapshot", 2},
		"a human check":      {"FAKE_HUMAN_CHECK=1", []string{actTurn("tool_use", navigate), actTurn("tool_use", look), finished}, pirn.RuleHumanCheck, "browser_navigate hand_over browser_snapshot", 1},
		"a password":         {"FAKE_PASSWORD=1", []string{actTurn("tool_use", navigate), actTurn("tool_use", typePassword), actTurn("tool_use", look), finished}, pirn.RulePassword, "browser_navigate browser_type! hand_over browser_snapshot", 2},
	} {
		t.Run(name, func(t *testing.T) {
			k, v, _ := strings.Cut(c.env, "=")
			t.Setenv(k, v)
			api := newActAPI(t, c.turns...)
			a, b := newAct(t, api)
			var mu sync.Mutex
			turns := -1
			seen, _ := taker(t, &a, never, func(w *pirn.Wheel) {
				api.mu.Lock()
				n := len(api.reqs)
				api.mu.Unlock()
				mu.Lock()
				turns = n
				mu.Unlock()
				w.Key("7")
				w.Key("Enter") // past the check, or signed in
				w.HandBack()
			})
			res, err := a.Run(context.Background(), signUp)
			if err != nil || res.Ended != pirn.EndedFinished || did(res) != c.did {
				t.Fatalf("%v %s: %s", err, res.Ended, did(res))
			}
			mu.Lock()
			at := turns
			mu.Unlock()
			if at != c.asked {
				t.Errorf("the step stopped after %d turns of Claude's, not at once after %d", at, c.asked)
			}
			reason := pirn.RuleReasons[c.rule]
			if len(*seen) != 1 || (*seen)[0].By != pirn.ByRule || (*seen)[0].Rule != c.rule || (*seen)[0].Reason != reason || reason == "" {
				t.Fatalf("waited %+v", *seen)
			}
			over := len(strings.Fields(c.did)) - 2
			if len(res.HandOvers) != 1 || res.HandOvers[0] != (pirn.HandOver{By: pirn.ByRule, Rule: c.rule, Reason: reason, Call: over, Ended: pirn.HandOverBack}) ||
				res.Calls[over].Input != `{"by":"rule","rule":"`+c.rule+`"}` {
				t.Errorf("hand-overs %+v, call %s", res.HandOvers, res.Calls[over].Input)
			}
			// The script goes on through it, as a person's part that names
			// the rule and nothing the person did (roadmap 12.3, through.go).
			if n := len(res.Script); n == 0 || res.Script[n-1].Tool != pirn.HandOverCall || res.Script[n-1].Input != `{"by":"rule","rule":"`+c.rule+`"}` || len(res.Script[n-1].AfterSHA) != 64 {
				t.Errorf("script %+v", res.Script)
			}
			roundTrip(t, res)
			sent, _ := json.Marshal(api.reqs)
			for _, want := range []string{"This step stopped for the person by itself (" + reason + "), and they handed the browser back: a person acted in it.", "The page now:", "The step also stops for the person by itself"} {
				if !strings.Contains(string(sent), want) {
					t.Errorf("Claude wasn't told %q", want)
				}
			}
			if c.rule == pirn.RulePassword {
				out, _ := json.Marshal(res)
				if strings.Contains(codes(t, b), "browser_type") || strings.Contains(string(out), "hunter2") || !strings.Contains(string(sent), "An act step never types a password") {
					t.Errorf("the refused action ran or was kept: %s", codes(t, b))
				}
			}
		})
	}

	// A replay meets the rule after its last action: every action of the
	// script was replayed, the step stopped for the person, and Claude
	// carries on from the page they left.
	prev := recorded(t)
	t.Setenv("FAKE_CODE_PAGE", "2")
	api := newActAPI(t, actTurn("tool_use", look), finished)
	a, _ := newAct(t, api)
	a.Script = from(prev, nil)
	a.Confirm = func(context.Context, pirn.ActPending) (bool, error) { return true, nil }
	seen, _ := taker(t, &a, never, func(w *pirn.Wheel) { w.HandBack() })
	res, err := a.Run(context.Background(), signUp)
	if err != nil || res.Ended != pirn.EndedFinished || len(*seen) != 1 || (*seen)[0].Rule != pirn.RuleCode {
		t.Fatalf("%v %s %+v: %s", err, res.Ended, *seen, did(res))
	}
	if rp := res.Replay; rp == nil || !rp.HandedOver || rp.Replayed != 4 || rp.At != 4 || !strings.Contains(rp.Why, "a person had the wheel after the last action") || len(res.Script) != 5 || res.Script[4].Tool != pirn.HandOverCall {
		t.Errorf("replay %+v, script %d", rp, len(res.Script))
	}
	if first, _ := json.Marshal(api.reqs[0]); !strings.Contains(string(first), "replayed all 4 actions") || !strings.Contains(string(first), "stopped for the person by itself") {
		t.Errorf("Claude wasn't told where the replay ended: %s", first)
	}
}

// TestInv_RulesOnlyPause: a rule can make a step pause, never act: on a
// page that meets one after every action, the browser does only what
// Claude chose, the step stops for a person at most MaxHandOvers times
// (counted with Claude's own asks, which are then refused) and goes on.
// Where no one can take the wheel no rule is even read. A page the person
// handed back unchanged doesn't stop the step again. A sign-in box the
// task doesn't need stops nothing, and neither does text refused for
// moving to another field. (Roadmap 12.3.)
func TestInv_RulesOnlyPause(t *testing.T) {
	looks := func(n int, more ...string) []string {
		turns := []string{actTurn("tool_use", navigate)}
		for i := 0; i < n; i++ {
			turns = append(turns, actTurn("tool_use", look))
		}
		return append(append(turns, more...), finished)
	}
	t.Run("bounded", func(t *testing.T) {
		t.Setenv("FAKE_CODE_PAGE", "always")
		t.Setenv("FAKE_PAGE_CHANGES", "1") // never the page they handed back
		api := newActAPI(t, looks(4, actTurn("tool_use", askPerson))...)
		a, b := newAct(t, api)
		seen, _ := taker(t, &a, never, func(w *pirn.Wheel) { w.HandBack() })
		res, err := a.Run(context.Background(), signUp)
		if err != nil || res.Ended != pirn.EndedFinished {
			t.Fatalf("%v %s: %s", err, res.Ended, did(res))
		}
		if len(*seen) != pirn.MaxHandOvers || len(res.HandOvers) != pirn.MaxHandOvers ||
			did(res) != "browser_navigate hand_over browser_snapshot hand_over browser_snapshot hand_over browser_snapshot browser_snapshot ask_person!" ||
			!strings.Contains(res.Calls[len(res.Calls)-1].Output, "at most") {
			t.Errorf("stopped %d times: %s", len(*seen), did(res))
		}
		// The browser did what Claude chose, and nothing else that acts.
		c := codes(t, b)
		for _, acts := range []string{"browser_click", "browser_type", "browser_fill_form", "browser_select_option", "browser_press_key", "release", "browser_navigate_back", "browser_handle_dialog"} {
			if strings.Contains(c, acts) {
				t.Errorf("a rule made the browser %s: %s", acts, c)
			}
		}
		if strings.Count(c, "browser_navigate") != 1 {
			t.Errorf("the browser ran: %s", c)
		}
	})
	t.Run("no one to stop for", func(t *testing.T) {
		t.Setenv("FAKE_CODE_PAGE", "always")
		api := newActAPI(t, looks(2)...)
		a, b := newAct(t, api)
		res, err := a.Run(context.Background(), signUp)
		if err != nil || res.Ended != pirn.EndedFinished || len(res.HandOvers) != 0 || strings.Contains(codes(t, b), "code-field") || strings.Count(codes(t, b), "browser_snapshot") != 3 { // before opening the page, and Claude's two
			t.Errorf("%v %s: %s; the browser ran %s", err, res.Ended, did(res), codes(t, b))
		}
	})
	t.Run("the page they left", func(t *testing.T) {
		t.Setenv("FAKE_CODE_PAGE", "always")
		api := newActAPI(t, looks(3)...)
		a, _ := newAct(t, api)
		seen, _ := taker(t, &a, never, func(w *pirn.Wheel) { w.HandBack() })
		res, err := a.Run(context.Background(), signUp)
		if err != nil || res.Ended != pirn.EndedFinished || len(*seen) != 1 || did(res) != "browser_navigate hand_over browser_snapshot browser_snapshot browser_snapshot" {
			t.Errorf("%v %s, stopped %d times: %s", err, res.Ended, len(*seen), did(res))
		}
	})
	t.Run("a sign-in box the task doesn't need", func(t *testing.T) {
		t.Setenv("FAKE_PASSWORD", "1")
		api := newActAPI(t, actTurn("tool_use", navigate), actTurn("tool_use", fillName), actTurn("tool_use", next),
			// Text that would move to another field is refused, and stops nothing.
			actTurn("tool_use", browserUse("t6", "browser_type", `{"element":"Name","target":"e5","text":"a\tb"}`)), finished)
		a, _ := newAct(t, api)
		seen, _ := taker(t, &a, never, func(w *pirn.Wheel) { w.HandBack() })
		res, err := a.Run(context.Background(), signUp)
		if err != nil || res.Ended != pirn.EndedFinished || len(*seen) != 0 || len(res.HandOvers) != 0 || did(res) != "browser_navigate browser_fill_form browser_click browser_type!" {
			t.Errorf("%v %s, stopped %d times: %s", err, res.Ended, len(*seen), did(res))
		}
	})
}

// TestInv_PageRulesAreFixed: which rule a page meets is a function of its
// snapshot alone, by fixed patterns: a text field named for a one-time
// code (never a card's security code, a postcode or a discount code), or a
// small page where a heading, a tick box or a button says it is checking
// you're human, with at most one other field and no other button (a form
// with a CAPTCHA at its end is a form; an article that mentions one is an
// article; a badge is a badge). Text on the page that isn't a field's name
// names no code field. (Roadmap 12.3; the review of roadmap 12, finding
// 5.)
func TestInv_PageRulesAreFixed(t *testing.T) {
	form := "- textbox \"Name\" [ref=e2]\n- textbox \"Email\" [ref=e3]\n- textbox \"Message\" [ref=e4]\n"
	var article strings.Builder
	for i := 0; i < 50; i++ {
		article.WriteString("- paragraph: A CAPTCHA asks you to verify you are human.\n")
	}
	for snapshot, want := range map[string]string{
		"- textbox \"Verification code\" [ref=e3]":                                      pirn.RuleCode,
		"- heading \"Check your phone\"\n- textbox \"Enter the 6-digit code\" [ref=e3]": pirn.RuleCode,
		"- textbox \"One-time password\" [ref=e3]\n- button \"Verify\" [ref=e4]":        pirn.RuleCode,
		"  - textbox \"OTP\" [active] [ref=f1e3]":                                       pirn.RuleCode,
		"- spinbutton \"Code we sent to your email\" [ref=e3]":                          pirn.RuleCode,
		"- textbox \"Card number\" [ref=e2]\n- textbox \"Card security code\" [ref=e3]": "",
		"- textbox \"Card number\" [ref=e2]\n- textbox \"Verification code\" [ref=e3]":  "", // a card's: the payment rules', not this one's
		"- textbox \"Postal code\" [ref=e3]\n- textbox \"Promo code\" [ref=e4]":         "",
		"- textbox \"Confirmation code\" [ref=e3]":                                      "",
		"- paragraph: Enter the verification code we sent\n- button \"Help\" [ref=e3]":  "",
		"- button \"Verification code\" [ref=e3]":                                       "",
		"- heading \"Verify you are human\" [level=1]\n- checkbox \"I'm not a robot\"":  pirn.RuleHumanCheck,
		"- iframe [ref=e2]:\n  - checkbox \"I’m not a robot\" [ref=f1e2]":               pirn.RuleHumanCheck,
		"- heading \"Checking your browser before accessing example.org\"":              pirn.RuleHumanCheck,
		"- heading \"reCAPTCHA\"\n- textbox \"Type the characters you see\" [ref=e3]":   pirn.RuleHumanCheck,
		"- paragraph: Checking your browser before accessing example.org":               "", // said in passing, by no heading, tick box or button
		"- text: reCAPTCHA\n- textbox \"Type the characters you see\" [ref=e3]":         "", // a badge beside a field
		form + "- checkbox \"I'm not a robot\" [ref=e9]\n- button \"Send\" [ref=e10]":   "",
		article.String():                         "",
		form:                                     "",
		"":                                       "",
		"- paragraph: We never ask for your OTP": "",
	} {
		if got := pirn.PageRule(snapshot); got != want {
			t.Errorf("%q: rule %q, want %q", snapshot, got, want)
		}
	}
}

// TestInv_TheCodeRuleReadsTheAnswerNotTheCode: the rule that stops a step
// for a one-time code goes by the browser's answer, not by the code
// Playwright MCP repeats after it, which spells "yes": on pages with no
// field for a code the step is never stopped, and on the page with one it
// is. (Roadmap 12.3; found by CI's first run of the container tests.)
func TestInv_TheCodeRuleReadsTheAnswerNotTheCode(t *testing.T) {
	run := func(t *testing.T) (pirn.ActResult, int) {
		api := newActAPI(t, actTurn("tool_use", navigate), actTurn("tool_use", fillName), actTurn("tool_use", next), finished)
		a, _ := newAct(t, api)
		seen, _ := taker(t, &a, never, func(w *pirn.Wheel) { w.HandBack() })
		res, err := a.Run(context.Background(), signUp)
		if err != nil || res.Ended != pirn.EndedFinished {
			t.Fatalf("%v %s: %s", err, res.Ended, did(res))
		}
		return res, len(*seen)
	}
	t.Run("no field for a code", func(t *testing.T) {
		if res, stopped := run(t); stopped != 0 || len(res.HandOvers) != 0 {
			t.Errorf("stopped %d times with no field for a code: %s", stopped, did(res))
		}
	})
	t.Run("a field for a code on the second page", func(t *testing.T) {
		t.Setenv("FAKE_OTP_ATTR", "1")
		if res, stopped := run(t); stopped != 1 || len(res.HandOvers) != 1 || res.HandOvers[0].Rule != pirn.RuleCode {
			t.Errorf("stopped %d times, hand-overs %+v: %s", stopped, res.HandOvers, did(res))
		}
	})
}

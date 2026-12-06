package pirn

// Rules (roadmap 12.3): an act step stops at the right places by itself,
// without a turn of Claude deciding it. Each rule is fixed: a pattern on
// the page's snapshot (Playwright's own reading of every frame, which a
// page's script can't answer for), a question to the browser through a
// tool Claude isn't given, read outside the page's own script (reed's
// CodeFieldJS), or act's own password check refusing an action. No model
// is asked and nothing is learned or scored (that is roadmap 6.6). A rule
// can only make a step pause for a person: the same hand-over Claude's
// ask_person makes, counted with Claude's (MaxHandOvers), so the most a
// page can do with one is ask for you, a bounded number of times.

import (
	"context"
	"regexp"
	"strings"

	"github.com/heedle-ai/reed"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ByRule: a rule asked for the hand-over (HandOver.Rule says which).
const ByRule = "rule"

// The rules.
const (
	// RulePassword: the password check refused an action, so the page has
	// a password field the step was about to type into.
	RulePassword = "password"
	// RuleCode: the page shows a field for a one-time code.
	RuleCode = "code"
	// RuleHumanCheck: the page is only a check that you're human.
	RuleHumanCheck = "human-check"
)

// RuleReasons are each rule's reason, in heedle's own words: what a wheel
// a rule asked for says, never a page's text or Claude's.
var RuleReasons = map[string]string{
	RulePassword:   "The page asks for a password, and heedle never types one.",
	RuleCode:       "The page asks for a one-time code.",
	RuleHumanCheck: "The page is a check that you're human.",
}

// codeField is a snapshot line naming a field for a one-time code: a text
// field whose name says so. A card's security code is a payment's, never
// this rule's (cardField).
var codeField = regexp.MustCompile(`(?im)^\s*- (?:textbox|spinbutton|combobox)\b[^\n"]*"[^"\n]*(one[- ]time[- ](?:pass)?(?:code|password|pin)|\botp\b|verification code|authentication code|authenticator code|(?:sms|text message|login|log-in|sign-in|2fa|two-factor|two-step|6-digit|six-digit) code|code (?:we|i) (?:sent|texted|emailed)|code from your (?:phone|app|authenticator|email|text))[^"\n]*"`)

// humanCheck is what a check that you're human says of itself, and field
// a snapshot line for anything a form is filled in with, a tick box too;
// button is a line for a button.
var (
	humanCheck = regexp.MustCompile(`(?i)(verify(?:ing)? (?:that )?you(?: are|'re|’re) (?:a )?human|i(?:'m|’m| am) not a robot|are you a robot|prove you(?: are|'re|’re) (?:human|not a robot)|checking (?:if the site connection is secure|your browser)|\bre?captcha\b|\bhcaptcha\b|press (?:and|&) hold|unusual traffic from your)`)
	field      = regexp.MustCompile(`^\s*- '?(?:textbox|searchbox|combobox|spinbutton|listbox|radio|slider|checkbox|switch)\b`)
	button     = regexp.MustCompile(`^\s*- '?button\b`)
	// checkOwn is a line of the check's own: a heading, a tick box or a
	// button whose name says it (humanCheck). The same words in a
	// paragraph, a footer or a link are a badge or a mention, on a page
	// that is something else (review of roadmap 12, finding 5).
	checkOwn = regexp.MustCompile(`^\s*- '?(?:heading|checkbox|button)\b[^"]*"(?:[^"\\]|\\.)*"`)
)

// maxCheckLines and maxCheckFields are how small a page is that is only a
// check that you're human: a form with a CAPTCHA at its end is a form.
const maxCheckLines, maxCheckFields = 40, 1

// onlyHumanCheck says whether a page's snapshot is only a check that
// you're human: small, a heading, tick box or button of it says so, and
// besides those it has at most maxCheckFields fields and no button.
func onlyHumanCheck(snapshot string) bool {
	lines := strings.Split(strings.TrimSpace(snapshot), "\n")
	if len(lines) > maxCheckLines {
		return false
	}
	own, fields := false, 0
	for _, l := range lines {
		switch {
		case humanCheck.MatchString(checkOwn.FindString(l)):
			own = true
		case button.MatchString(l):
			return false
		case field.MatchString(l):
			fields++
		}
	}
	return own && fields <= maxCheckFields
}

// pageRule says which rule a page's snapshot meets, or "": a function of
// the snapshot alone.
func pageRule(snapshot string) string {
	switch {
	case codeField.MatchString(snapshot) && !cardField.MatchString(snapshot):
		return RuleCode
	case onlyHumanCheck(snapshot):
		return RuleHumanCheck
	}
	return ""
}

// stopRule says which rule the page as it is now meets, or "": its
// snapshot (pageRule), then the browser's word on a field for a one-time
// code (reed's CodeFieldJS, read outside the page's own script). A page
// that can't be read meets none: Claude can still ask. quiet is the page a
// person last handed back, its outline's SHA-256: they have seen it, so it
// stops the step again only once it has changed.
func stopRule(ctx context.Context, cs *mcp.ClientSession, quiet string) string {
	snap, ok := snapshotOf(ctx, cs)
	if !ok || sha(outlineOf(snap)) == quiet {
		return ""
	}
	if r := pageRule(snap); r != "" {
		return r
	}
	if !cardField.MatchString(snap) && showsCodeField(ctx, cs) {
		return RuleCode
	}
	return ""
}

// showsCodeField asks the browser whether the page shows a field for a one-time
// code (reed's CodeFieldJS), and reads reed.CodeField's word on the answer:
// the answer's result alone, never the code Playwright MCP repeats after it.
func showsCodeField(ctx context.Context, cs *mcp.ClientSession) bool {
	cctx, cancel := context.WithTimeout(ctx, ActionTimeout)
	defer cancel()
	r, err := cs.CallTool(cctx, &mcp.CallToolParams{Name: "browser_run_code_unsafe", Arguments: map[string]any{"code": reed.CodeFieldJS}})
	return err == nil && !r.IsError && reed.CodeField(contentText(r.Content))
}

// unchanged says whether the page is the one a person last handed back.
func unchanged(ctx context.Context, cs *mcp.ClientSession, quiet string) bool {
	if quiet == "" {
		return false
	}
	snap, ok := snapshotOf(ctx, cs)
	return ok && sha(outlineOf(snap)) == quiet
}

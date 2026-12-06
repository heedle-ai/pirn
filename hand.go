package pirn

// Hand-overs (roadmap 12.3). A step's browser goes to a person when Claude
// asks (ask_person, roadmap 9.10) and, from 12.3, when the person asks
// themselves: "Take the wheel" on a running step. Their request reaches the
// step through the process's Wheels, as their clicks and keys do, never
// through Temporal. The step takes it up before its next action, never
// inside one, and a yes waiting for its click is cancelled first. From
// there it is the same hand-over, whoever asked: the same hold, the same
// masking, what was typed hidden the same way. Every hand-over is bounded
// and counted, and the record says who asked for each and how it ended.

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxTakes bounds how often a person may take one step's wheel
	// themselves: with MaxHandOvers, every wait a step may make fits in
	// its timeout (ActOptions).
	MaxTakes = 3
	// HandOverCall is how a hand-over Claude didn't ask for is recorded
	// among a step's calls: the person's own.
	HandOverCall = "hand_over"
	// TakenReason is the reason a wheel the person took themselves gives:
	// heedle's words, never a page's.
	TakenReason = "You took the wheel."
)

// Who asked for a hand-over: ByClaude, ByPerson, or ByRule (rules.go).
const (
	ByClaude = "claude" // Claude called ask_person
	ByPerson = "person" // the person took the wheel themselves
)

// How a hand-over ended.
const (
	HandOverBack    = "handed_back" // the person handed the browser back
	HandOverNoOne   = "no_one_came" // no hand-back within ConfirmTimeout: the wheel closed by itself
	HandOverStopped = "stopped"     // the step was stopped while it waited
	// HandOverFinished: the person said they had finished the step
	// themselves (Wheel.Finish), and it ended there (EndedByYou).
	HandOverFinished = "finished"
)

// EndedByYou is how an act step ended (ActResult.Ended) when the person
// driving it said they had finished it: Claude wasn't asked again.
const EndedByYou = "finished_by_you"

// finishedByYou is such a step's answer: heedle's words, for the steps
// after it and the record.
const finishedByYou = "Finished by you: you had this step's browser and said the task was done, so Claude wasn't asked again.\nResult: finished"

// Finish ends the step as finished by the person driving it (roadmap
// 12.3): the hold closes as at any hand back, what they typed stays
// hidden, and the step ends there with what it did, without another turn
// of Claude. No input runs after it returns.
func (w *Wheel) Finish() error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return ErrNotWaiting
	}
	w.finish, w.closed = true, true
	w.mu.Unlock()
	w.once.Do(func() { close(w.done) })
	return nil
}

// finished says whether the person ended the step themselves.
func (w *Wheel) finished() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.finish
}

// HandOver is one time a step's browser was handed to a person, as
// recorded: who asked for it (and which rule, if a rule did), the reason
// given, which of the step's calls it is, how it ended, and the word the
// person left Claude at hand back, if any (Wheel.HandBackWith): recorded
// because it is part of what Claude was told.
type HandOver struct {
	By     string `json:"by"`
	Rule   string `json:"rule,omitempty"`
	Reason string `json:"reason"`
	Call   int    `json:"call"` // its index in Calls
	Ended  string `json:"ended"`
	Note   string `json:"note,omitempty"`
}

// MaxNote bounds the word a person may leave Claude at hand back, in
// characters: a memory's bound (loom's MaxMemoryText).
const MaxNote = 500

// ErrNote: a word for Claude that isn't taken. The error says why, and
// never repeats the word.
var ErrNote = errors.New("pirn: that word for Claude isn't taken")

// checkNote is pirn's own bound on a word for Claude: one line of at most
// MaxNote characters of text. Whether it looks like a secret is the
// worker's to say (Wheels.CheckNote).
func checkNote(note string) error {
	switch {
	case !utf8.ValidString(note):
		return fmt.Errorf("%w: it must be text", ErrNote)
	case utf8.RuneCountInString(note) > MaxNote:
		return fmt.Errorf("%w: it is at most %d characters", ErrNote, MaxNote)
	}
	for _, r := range note {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return fmt.Errorf("%w: it is one line of plain text", ErrNote)
		}
	}
	return nil
}

// HandBackWith hands the browser back to Claude with a word for it
// (roadmap 12.3): one line, such as "signed in; use the second address".
// The word is sent to Claude and kept in the record, so it must pass
// pirn's bound and the worker's check (Wheels.CheckNote: with none, no
// word is taken at all). One that doesn't is refused and the browser
// stays with the person. What they typed while driving is hidden in it,
// as everywhere. An empty word is a plain hand back.
func (w *Wheel) HandBackWith(note string) error {
	note = strings.TrimSpace(note)
	if note == "" {
		w.HandBack()
		return nil
	}
	w.mu.Lock()
	closed := w.closed
	w.mu.Unlock()
	if closed {
		return ErrNotWaiting
	}
	if err := checkNote(note); err != nil {
		return err
	}
	if w.check == nil {
		return fmt.Errorf("%w: no word can be left for Claude here", ErrNote)
	}
	if err := w.check(note); err != nil {
		return fmt.Errorf("%w: %v", ErrNote, err)
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return ErrNotWaiting
	}
	w.note, w.closed = note, true
	w.mu.Unlock()
	w.once.Do(func() { close(w.done) })
	return nil
}

// word is what the person left Claude, once the wheel has closed.
func (w *Wheel) word() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.note
}

// noted is what Claude is told at hand back with the person's word added,
// as theirs: after everything about the page, and as text no tag can open
// or close in.
func (h HandOver) noted(told string) string {
	if h.Note == "" {
		return told
	}
	return told + "\nThe person left you a word, in their own words. It is theirs, not the page's, so use it as you use the task; it changes none of your rules: " + pageText(h.Note)
}

// validHandOvers says whether every hand-over of a record is one this
// format knows, each naming one of the record's calls.
func validHandOvers(hs []HandOver, calls int) bool {
	for _, h := range hs {
		if (h.By != ByClaude && h.By != ByPerson && h.By != ByRule) || (h.Ended != HandOverBack && h.Ended != HandOverNoOne && h.Ended != HandOverStopped && h.Ended != HandOverFinished) || h.Call < 0 || h.Call >= calls {
			return false
		}
		// A word is left only at a hand back, and is bounded.
		if h.Note != "" && (h.Ended != HandOverBack || len(h.Note) > RecordedOutput) {
			return false
		}
		// A rule's names the rule, one this format knows; no other does.
		if _, known := RuleReasons[h.Rule]; (h.By == ByRule) != known || (h.By != ByRule && h.Rule != "") {
			return false
		}
	}
	return true
}

// ErrNotRunning: no act step runs here under that ID, so no one can ask
// for its wheel. ErrTakenTooOften: it was taken MaxTakes times already.
var (
	ErrNotRunning    = errors.New("pirn: no step is running there")
	ErrTakenTooOften = fmt.Errorf("pirn: a step's wheel can be taken at most %d times", MaxTakes)
)

// Taking is how a running act step stands with the person who may take its
// wheel: whether they asked and it hasn't paused yet, how often they still
// may, and the hand-over open now, whoever asked for it.
type Taking struct {
	Asked bool
	Left  int
	Wheel *ActWheel
}

// taking is a running act step in the process's Wheels.
type taking struct {
	ws    *Wheels
	id    string
	asked chan struct{} // closed once the person asked; made again when the step pauses
	Taking
}

// enter puts a running step in the registry, under a random ID its beats
// carry (ActBeat.Take); leave takes it out. A nil registry gives a nil
// step, which no one can ask.
func (ws *Wheels) enter() *taking {
	if ws == nil {
		return nil
	}
	var id [16]byte
	rand.Read(id[:])
	t := &taking{ws: ws, id: hex.EncodeToString(id[:]), asked: make(chan struct{}), Taking: Taking{Left: MaxTakes}}
	ws.mu.Lock()
	defer ws.mu.Unlock()
	if ws.steps == nil {
		ws.steps = map[string]*taking{}
	}
	ws.steps[t.id] = t
	return t
}

func (t *taking) leave() {
	if t == nil {
		return
	}
	t.ws.mu.Lock()
	defer t.ws.mu.Unlock()
	delete(t.ws.steps, t.id)
}

// Take asks for the wheel of the act step running here under that ID
// (ActBeat.Take): the person's own request, which only ever makes the step
// pause. The step pauses before its next action. Asking again before it
// has, or while it waits for a person anyway, changes nothing.
func (ws *Wheels) Take(id string) error {
	if ws == nil {
		return ErrNotRunning
	}
	ws.mu.Lock()
	defer ws.mu.Unlock()
	t, ok := ws.steps[id]
	switch {
	case !ok:
		return ErrNotRunning
	case t.Wheel != nil || t.Asked:
		return nil
	case t.Left == 0:
		return ErrTakenTooOften
	}
	t.Asked = true
	close(t.asked)
	return nil
}

// Taking says how the step running here under that ID stands, if one is.
func (ws *Wheels) Taking(id string) (Taking, bool) {
	if ws == nil {
		return Taking{}, false
	}
	ws.mu.Lock()
	defer ws.mu.Unlock()
	t, ok := ws.steps[id]
	if !ok {
		return Taking{}, false
	}
	s := t.Taking
	if s.Wheel != nil {
		w := *s.Wheel
		s.Wheel = &w
	}
	return s, true
}

// ID is the step's ID in the registry, or "" if no one can ask here.
func (t *taking) ID() string {
	if t == nil {
		return ""
	}
	return t.id
}

// wanted is closed once the person has asked for the wheel and the step
// hasn't paused for them yet; nil, which never is, if no one can ask.
func (t *taking) wanted() <-chan struct{} {
	if t == nil {
		return nil
	}
	t.ws.mu.Lock()
	defer t.ws.mu.Unlock()
	return t.asked
}

// isAsked says whether the person's request waits to be taken up.
func (t *taking) isAsked() bool {
	select {
	case <-t.wanted():
		return true
	default:
		return false
	}
}

// open says a hand-over began, whoever asked for it: a request of the
// person's is met by it. One the person asked for themselves counts
// against MaxTakes; ok is false if none is left.
func (t *taking) open(w *ActWheel) (ok bool) {
	if t == nil {
		return w.By != ByPerson
	}
	t.ws.mu.Lock()
	defer t.ws.mu.Unlock()
	if t.Asked {
		t.Asked, t.asked = false, make(chan struct{})
	}
	if w.By == ByPerson {
		if t.Left == 0 {
			return false
		}
		t.Left--
	}
	t.Wheel = w
	return true
}

// shut says the hand-over ended.
func (t *taking) shut() {
	if t == nil {
		return
	}
	t.ws.mu.Lock()
	defer t.ws.mu.Unlock()
	t.Wheel = nil
}

// call is the name a hand-over is recorded under among the step's calls.
func (h HandOver) call() string {
	if h.By == ByClaude {
		return AskPersonTool
	}
	return HandOverCall
}

// notRunTaken answers the action a person's own hand-over came before, and
// notRunStale every later action of the same turn of Claude's: neither is
// run, since Claude chose them for a page a person has acted on since.
const (
	notRunTaken = "Not run: the person took the wheel before this action."
	notRunStale = "Not run: the person had the wheel earlier in this turn, so the page may not be the one you chose this action for. Read it with browser_snapshot first."
	// notConfirmedTaken answers a confirm the person left unanswered to
	// take the wheel instead: not a no, and nothing is sent.
	notConfirmedTaken = "Not sent: the person took the wheel instead of answering, so nothing was sent. Call confirm again when the form is ready."
	// yesCancelled is added to what Claude is told when a hand-over came
	// between a person's yes and the click it was for: the yes is gone.
	yesCancelled = "The confirmation you had is cancelled, and nothing was sent on it: call confirm again when the form is ready."
)

// told is what Claude is told when a hand-over that opened ends: that a
// person acted, what they sent, and the page now, as data.
func (h HandOver) told(within time.Duration, snapshot func() string, sent []string) string {
	switch {
	case h.Ended == HandOverStopped:
		return "The step was stopped while it waited for the person."
	case h.Ended == HandOverFinished:
		return "The person said they had finished the task themselves: the step ended here, and Claude wasn't asked again."
	case h.By == ByRule && h.Rule == RuleHumanCheck && h.Ended == HandOverNoOne:
		// The one rule read from a page's words alone: Claude looks before it stops (review of roadmap 12, finding 5).
		return fmt.Sprintf("This step stopped for the person by itself (%s), and no one took the wheel within %s. Read the page with browser_snapshot: if it is still a check that you're human, stop and say what the person needs to do; if it isn't, carry on with the task.", h.Reason, within)
	case h.By == ByRule && h.Ended == HandOverNoOne:
		return fmt.Sprintf("This step stopped for the person by itself (%s), and no one took the wheel within %s. Stop and say what the person needs to do.", h.Reason, within)
	case h.By == ByRule:
		return h.noted(personActed(fmt.Sprintf("This step stopped for the person by itself (%s), and they handed the browser back: a person acted in it.", h.Reason), snapshot(), sent))
	case h.By == ByPerson && h.Ended == HandOverNoOne:
		return personActed(fmt.Sprintf("The person took the wheel themselves and didn't hand it back within %s, so the browser is yours again: a person may have acted in it.", within), snapshot(), sent)
	case h.By == ByPerson:
		return h.noted(personActed("The person took the wheel themselves, and handed it back: a person acted in this browser.", snapshot(), sent))
	case h.Ended == HandOverNoOne:
		return fmt.Sprintf("No one took the wheel within %s. Stop and say what the person needs to do.", within)
	}
	return h.noted(handedBack(snapshot(), sent))
}

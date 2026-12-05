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
	"time"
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
)

// HandOver is one time a step's browser was handed to a person, as
// recorded: who asked for it (and which rule, if a rule did), the reason
// given, which of the step's calls it is, and how it ended.
type HandOver struct {
	By     string `json:"by"`
	Rule   string `json:"rule,omitempty"`
	Reason string `json:"reason"`
	Call   int    `json:"call"` // its index in Calls
	Ended  string `json:"ended"`
}

// validHandOvers says whether every hand-over of a record is one this
// format knows, each naming one of the record's calls.
func validHandOvers(hs []HandOver, calls int) bool {
	for _, h := range hs {
		if (h.By != ByClaude && h.By != ByPerson && h.By != ByRule) || (h.Ended != HandOverBack && h.Ended != HandOverNoOne && h.Ended != HandOverStopped) || h.Call < 0 || h.Call >= calls {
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
	case h.By == ByRule && h.Ended == HandOverNoOne:
		return fmt.Sprintf("This step stopped for the person by itself (%s), and no one took the wheel within %s. Stop and say what the person needs to do.", h.Reason, within)
	case h.By == ByRule:
		return personActed(fmt.Sprintf("This step stopped for the person by itself (%s), and they handed the browser back: a person acted in it.", h.Reason), snapshot(), sent)
	case h.By == ByPerson && h.Ended == HandOverNoOne:
		return personActed(fmt.Sprintf("The person took the wheel themselves and didn't hand it back within %s, so the browser is yours again: a person may have acted in it.", within), snapshot(), sent)
	case h.By == ByPerson:
		return personActed("The person took the wheel themselves, and handed it back: a person acted in this browser.", snapshot(), sent)
	case h.Ended == HandOverNoOne:
		return fmt.Sprintf("No one took the wheel within %s. Stop and say what the person needs to do.", within)
	}
	return handedBack(snapshot(), sent)
}

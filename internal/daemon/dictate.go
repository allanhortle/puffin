package daemon

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/allanhortle/puffin/internal/api"
	"github.com/allanhortle/puffin/internal/keys"
)

// The new key makes a task by talking. Held, it opens a box to write the
// prompt in (`puffin new --dictate`, in a popup) and holds the dictation
// app's key for as long as it is held itself. Let go, the app types what it
// heard into the box. Held again it adds more; tapped, it starts the task.
//
// dictation is where that has got to. The box says what is in it and is told
// what the key does over the socket, so the daemon never has to read it.
type dictation struct {
	mu       sync.Mutex
	launched bool         // a popup was opened, and has not closed yet
	box      chan api.Box // to the box, while it is there to be told anything
	text     bool         // something is written in it
	mic      string       // api.MicOn, api.MicTyping, or empty
	key      string       // the dictation app's key
	since    time.Time    // when the mic last came on
	pressed  bool         // the new key is down
	presses  int          // counts them, so that a timer knows its own
	start    bool         // tapped while the words were still coming: start once they are here

	hold    func(key string, down bool) // holds the dictation app's key
	open    func()                      // opens the box, and returns once it has gone
	changed func()                      // the key has something new to show
}

const (
	// tapTime is how soon a press must end to be a tap, once the box is
	// open. The microphone waits that long, so that a tap never records.
	tapTime = 250 * time.Millisecond
	// micLeast is as short as the dictation app's key is ever held. Handy
	// takes less than 300ms for a tap, which leaves it recording.
	micLeast = 400 * time.Millisecond
	// typingWait is how long words are waited for. The app says nothing when
	// it heard none.
	typingWait = 8 * time.Second
)

func (d *dictation) press(key string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pressed = true
	d.presses++
	if d.box != nil {
		n := d.presses
		time.AfterFunc(tapTime, func() {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.pressed && d.presses == n && d.box != nil {
				d.listen(key)
			}
		})
		return
	}
	if d.launched {
		return // still opening, or making the task
	}
	// Nothing is open, so there is nothing a tap could mean but this, and
	// the microphone comes on at once so as not to miss the first word.
	d.launch()
	d.listen(key)
}

// launch opens the box. Called with the lock held.
func (d *dictation) launch() {
	d.launched, d.text, d.start = true, false, false
	go func() {
		d.open()
		d.mu.Lock()
		defer d.mu.Unlock()
		d.launched = false
		d.changed()
	}()
}

// listen turns the microphone on. Called with the lock held.
func (d *dictation) listen(key string) {
	if d.mic == api.MicOn {
		return
	}
	d.key, d.mic, d.since, d.start = key, api.MicOn, time.Now(), false
	d.hold(key, true)
	d.tell(false)
}

func (d *dictation) release() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.pressed {
		return
	}
	d.pressed = false
	if d.mic == api.MicOn {
		// Let go sooner than the app would take for holding: it was a tap,
		// with nothing said.
		if left := micLeast - time.Since(d.since); left > 0 {
			time.AfterFunc(left, func() {
				d.mu.Lock()
				defer d.mu.Unlock()
				if !d.pressed { // or it is down again, and still listening
					d.quiet("")
				}
			})
			return
		}
		d.quiet(api.MicTyping)
		return
	}
	d.tapped()
}

// quiet turns the microphone off, on to what comes after. Called with the
// lock held.
func (d *dictation) quiet(next string) {
	if d.mic != api.MicOn {
		return
	}
	d.hold(d.key, false)
	d.mic = next
	d.tell(false)
	if next != api.MicTyping {
		return
	}
	since := d.since
	time.AfterFunc(typingWait, func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.mic == api.MicTyping && d.since.Equal(since) {
			d.typed()
		}
	})
}

// typed is the end of the wait for words, whether or not any came. Called
// with the lock held.
func (d *dictation) typed() {
	d.mic = ""
	start := d.start && d.text
	d.start = false
	d.tell(start)
}

// tapped is a tap of the key, to start the task. Called with the lock held.
func (d *dictation) tapped() {
	switch {
	case d.box == nil:
	case d.mic == api.MicTyping:
		d.start = true
	case d.text:
		d.tell(true)
	}
}

// tap is a press from something that does not say when it ends: it opens the
// box to type in, or starts what is in it.
func (d *dictation) tap() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.box == nil && !d.launched {
		d.launch()
		d.changed()
		return
	}
	d.tapped()
}

// tell says how things are to the box and the key. Called with the lock
// held.
func (d *dictation) tell(start bool) {
	if d.box != nil {
		select {
		case d.box <- api.Box{Mic: d.mic, Start: start}:
		default: // it has stopped reading, and is on its way out
		}
	}
	d.changed()
}

// wrote is the box saying what is in it: whether there is anything, and
// whether some of it has just been put there all at once, as the dictation
// app does.
func (d *dictation) wrote(text, pasted bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.text = text
	if pasted && d.mic == api.MicTyping {
		d.typed()
		return
	}
	d.changed()
}

// join is a box arriving, and what it is to be told from then on.
func (d *dictation) join() chan api.Box {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.box, d.text = make(chan api.Box, 16), false
	d.tell(false)
	return d.box
}

func (d *dictation) leave(box chan api.Box) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.box != box {
		return // another has taken its place
	}
	d.box, d.text, d.start = nil, false, false
	if d.mic == api.MicTyping {
		d.mic = ""
	}
	d.changed()
}

// shows is what the key is: new, or while the box is open what it is doing,
// or what a tap would do.
func (d *dictation) shows() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch {
	case d.mic == api.MicOn:
		return "listening"
	case d.mic == api.MicTyping:
		return "typing"
	case d.box == nil && d.launched:
		return "making" // or, for a moment, opening
	case d.text:
		return "start"
	}
	return "new"
}

// boxOpen serves a box for as long as it is open: a line for each thing it
// is told.
func (d *daemon) boxOpen(w http.ResponseWriter, r *http.Request) {
	if d.companion == nil {
		reply(w, http.StatusNotFound, api.Error{Error: "no Stream Deck is set up"})
		return
	}
	say := d.companion.dictation
	box := say.join()
	defer say.leave(box)
	w.Header().Set("Content-Type", "application/x-ndjson")
	out := json.NewEncoder(w)
	for {
		select {
		case <-r.Context().Done():
			return
		case <-d.ctx.Done():
			return
		case b := <-box:
			if out.Encode(b) != nil {
				return
			}
			w.(http.Flusher).Flush()
		}
	}
}

func (d *daemon) boxWrote(w http.ResponseWriter, r *http.Request) {
	if d.companion != nil {
		q := r.URL.Query()
		d.companion.dictation.wrote(q.Get("text") != "", q.Get("pasted") != "")
	}
	reply(w, http.StatusOK, struct{}{})
}

func (c *companion) newDictation() *dictation {
	return &dictation{open: c.openBox, changed: c.refresh, hold: c.holdOrSay}
}

// newKey is the new key: ?state=down&key=right_cmd as it goes down and
// ?state=up as it comes up, or neither for a button that only taps.
func (c *companion) newKey(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	switch q.Get("state") {
	case "down":
		if !keys.Holds(q.Get("key")) {
			http.Error(w, "new needs the dictation app's ?key=, one of "+keys.Names(), http.StatusBadRequest)
			return
		}
		c.dictation.press(q.Get("key"))
	case "up":
		c.dictation.release()
	default:
		c.dictation.tap()
	}
	w.WriteHeader(http.StatusNoContent)
}

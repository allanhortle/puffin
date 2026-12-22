package daemon

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/allanhortle/puffin/internal/api"
)

// deck is a dictation with a pretend microphone and popup.
type deck struct {
	*dictation
	t     *testing.T
	mic   []string      // what was done to the dictation app's key
	shut  chan struct{} // closes the popup
	opens int
}

func newDeck(t *testing.T) *deck {
	d := &deck{t: t, shut: make(chan struct{})}
	d.dictation = &dictation{changed: func() {}, open: func() { d.opens++; <-d.shut },
		hold: func(_ string, down bool) { d.mic = append(d.mic, map[bool]string{true: "down", false: "up"}[down]) }}
	return d
}

func (d *deck) is(want string) {
	d.t.Helper()
	synctest.Wait()
	if got := d.shows(); got != want {
		d.t.Errorf("the key shows %q, want %q", got, want)
	}
}

func (d *deck) hold(t time.Duration) {
	d.press("right_cmd")
	time.Sleep(t)
	d.release()
	synctest.Wait()
}

// started reads what the box was told, and says whether it was to start.
func started(box chan api.Box) bool {
	synctest.Wait()
	for start := false; ; {
		select {
		case b := <-box:
			start = start || b.Start
		default:
			return start
		}
	}
}

func TestHoldToTalkTapToGo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDeck(t)
		d.is("new")
		d.press("right_cmd")
		d.is("listening") // at once: the first word is not to be missed
		time.Sleep(100 * time.Millisecond)
		box := d.join()
		time.Sleep(2 * time.Second)
		d.release()
		d.is("typing")
		d.wrote(true, true)
		d.is("start")

		// Held again, it adds more and does not start.
		d.hold(time.Second)
		d.wrote(true, true)
		if started(box) {
			t.Error("holding the key started the task")
		}
		if want := []string{"down", "up", "down", "up"}; !slices.Equal(d.mic, want) {
			t.Errorf("the microphone went %v, want %v", d.mic, want)
		}

		// A tap starts it, and never records.
		d.hold(100 * time.Millisecond)
		if went := started(box); !went || len(d.mic) != 4 {
			t.Errorf("a tap: started %v, microphone %v", went, d.mic)
		}
		d.leave(box)
		d.is("making")
		d.press("right_cmd") // does nothing meanwhile
		d.release()
		close(d.shut)
		d.is("new")
		if d.opens != 1 || len(d.mic) != 4 {
			t.Errorf("opened %d times, microphone %v", d.opens, d.mic)
		}
	})
}

// The first tap opens the box empty. The app's key is held long enough not to
// be taken for a tap, which would leave it recording.
func TestTapOpensTheBox(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDeck(t)
		began := time.Now()
		d.hold(50 * time.Millisecond)
		box := d.join()
		d.is("listening")
		time.Sleep(micLeast - time.Since(began) - time.Millisecond)
		d.is("listening")
		time.Sleep(2 * time.Millisecond)
		d.is("new")
		d.hold(50 * time.Millisecond)
		if started(box) {
			t.Error("an empty box was started")
		}
		close(d.shut)
	})
}

func TestTapWhileTheWordsAreComing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDeck(t)
		box := d.join()
		d.hold(time.Second)
		d.hold(50 * time.Millisecond)
		if started(box) {
			t.Error("started before the words came")
		}
		d.wrote(true, true)
		if !started(box) {
			t.Error("not started once they had")
		}
	})
}

// When nothing was heard the app says nothing, so the wait has to end.
func TestNothingHeard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDeck(t)
		box := d.join()
		d.hold(time.Second)
		d.is("typing")
		time.Sleep(typingWait)
		d.is("new")
		if started(box) {
			t.Error("started with nothing said")
		}
	})
}

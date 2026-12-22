package daemon

import (
	"sync"
	"time"
)

// talk is one Stream Deck key that is two: held, it holds the dictation app's
// key, and tapped, it taps another, such as enter to send what was said. It is
// the new key's way of working, for whatever app is in front.
//
// Nothing says when the app has typed its words there, so a tap goes at once,
// and one made before they arrive is ahead of them.
type talk struct {
	mu      sync.Mutex
	pressed bool      // the button is down
	presses int       // counts them, so that a timer knows its own
	on      bool      // the dictation app's key is down
	since   time.Time // when it went down

	hold func(key string, down bool)
	tap  func(key string)
}

// press waits to see that it is no tap before the microphone comes on: a
// dictation key let go too soon is left recording, and enter pressed with it
// down is another key altogether.
func (t *talk) press(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pressed = true
	t.presses++
	if t.on && time.Since(t.since) < holdLimit {
		return // pressed again before it was let go of: it listens on
	}
	t.on = false
	n := t.presses
	time.AfterFunc(tapTime, func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.pressed && t.presses == n {
			t.on, t.since = true, time.Now()
			t.hold(key, true)
		}
	})
}

func (t *talk) release(key, tap string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.pressed {
		return
	}
	t.pressed = false
	if !t.on {
		t.tap(tap)
		return
	}
	off := func() {
		if t.on && !t.pressed {
			t.on = false
			t.hold(key, false)
		}
	}
	if left := micLeast - time.Since(t.since); left > 0 {
		time.AfterFunc(left, func() {
			t.mu.Lock()
			defer t.mu.Unlock()
			off()
		})
		return
	}
	off()
}

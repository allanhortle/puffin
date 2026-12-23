// Package meet reads and presses the microphone button of the Google Meet
// call in front, as a screen reader would, so that the call shows me muted
// or not as if I had clicked it myself.
package meet

import "strings"

// Mic is the microphone in the call in front.
type Mic int

const (
	None  Mic = iota // no call is in front
	Muted            // in one, and not heard
	Live             // in one, and heard
)

// micOf reads the button's label, which says what a press would do. The rest
// of the page has other buttons about microphones: other people's.
func micOf(label string) Mic {
	switch {
	case strings.HasPrefix(label, "Turn on microphone"):
		return Muted
	case strings.HasPrefix(label, "Turn off microphone"):
		return Live
	}
	return None
}

// isMeet is whether a window of that title is showing Meet: a browser names
// its window for the tab in front, and a tab behind another is not in it.
func isMeet(title string) bool {
	for _, start := range []string{"Meet - ", "Meet – ", "Google Meet"} {
		if strings.HasPrefix(title, start) {
			return true
		}
	}
	return false
}

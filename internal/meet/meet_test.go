package meet

import "testing"

func TestMicOf(t *testing.T) {
	for label, want := range map[string]Mic{
		"Turn on microphone (⌘ + d)": Muted,
		"Turn off microphone":        Live,
		"Mute Sam's microphone":      None,
		"Turn off camera":            None,
		"":                           None,
	} {
		if got := micOf(label); got != want {
			t.Errorf("%q: %v, want %v", label, got, want)
		}
	}
}

func TestIsMeet(t *testing.T) {
	for title, want := range map[string]bool{
		"Meet - Planning - Google Chrome": true,
		"Meet – abc-defg-hij":             true,
		"Meeting notes - Google Docs":     false,
		"Meet the team - Google Chrome":   false,
		"":                                false,
	} {
		if got := isMeet(title); got != want {
			t.Errorf("%q: %v, want %v", title, got, want)
		}
	}
}

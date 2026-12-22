package daemon

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func TestTalkKey(t *testing.T) {
	const ms = time.Millisecond
	for name, test := range map[string]struct {
		holds []time.Duration // how long each press lasts, 50ms apart
		want  []string
	}{
		"a tap is enter, and never the microphone": {[]time.Duration{100 * ms}, []string{"enter"}},
		"a hold is the microphone, and no enter":   {[]time.Duration{time.Second}, []string{"down", "up"}},
		"two taps are two enters":                  {[]time.Duration{100 * ms, 100 * ms}, []string{"enter", "enter"}},
		"held, then tapped to send":                {[]time.Duration{time.Second, 100 * ms}, []string{"down", "up", "enter"}},
		"pressed again before it is let go of":     {[]time.Duration{300 * ms, time.Second}, []string{"down", "up"}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var did []string
				var downAt time.Time
				k := &talk{tap: func(key string) { did = append(did, key) }, hold: func(_ string, down bool) {
					if down {
						downAt = time.Now()
						did = append(did, "down")
						return
					}
					if held := time.Since(downAt); held < micLeast {
						t.Errorf("held for only %v", held)
					}
					did = append(did, "up")
				}}
				for _, d := range test.holds {
					k.press("right_cmd")
					time.Sleep(d)
					k.release("right_cmd", "enter")
					time.Sleep(50 * ms)
				}
				time.Sleep(time.Second)
				synctest.Wait()
				if !slices.Equal(did, test.want) {
					t.Errorf("%v, want %v", did, test.want)
				}
			})
		})
	}
}

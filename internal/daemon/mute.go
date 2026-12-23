package daemon

import (
	"context"
	"log/slog"
	"time"

	"github.com/allanhortle/puffin/internal/meet"
)

// The mute key is Meet's own microphone button: what it shows is what the
// call shows, however that came about. It is only for the call in front, as
// anywhere else it would be muting something out of sight.

// callInterval is how often the call in front is looked at. A look takes a
// few hundredths of a second in a call, and next to nothing out of one.
const callInterval = 500 * time.Millisecond

// watchCall keeps the mute key up to date until ctx ends. It is apart from
// the board's own round so that a slow browser holds up nothing else.
func (c *companion) watchCall(ctx context.Context) {
	tick := time.NewTicker(callInterval)
	defer tick.Stop()
	for {
		c.callIs(meet.Read())
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (c *companion) callIs(mic meet.Mic) {
	c.mu.Lock()
	changed := c.call != mic
	c.call = mic
	c.mu.Unlock()
	if changed {
		c.refresh()
	}
}

func (c *companion) mute() {
	if _, err := meet.Toggle(); err != nil {
		slog.Warn("companion: muting failed", "err", err)
		c.report(func(context.Context) (string, error) { return "", err })
	}
}

// muteKey is the key as the call is.
func (c *companion) muteKey(mic meet.Mic, fixed func(name, icon string, active bool) Key) Key {
	switch mic {
	case meet.Live:
		return fixed("mute", "key-mic", true)
	case meet.Muted:
		k := fixed("unmute", "key-muted", true)
		k.Colour = keyColours["red"]
		k.Icon = c.icons.of("key-muted", k.Colour)
		return k
	}
	return fixed("no call", "key-mic", false)
}

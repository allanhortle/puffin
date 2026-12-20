// Package keys holds a modifier key down and lets it go, as if a finger did:
// for a Stream Deck key held to talk to a dictation app that listens for one.
package keys

import (
	"fmt"
	"sort"
	"strings"
)

// modifier is a modifier key: its key code, and the flags that say it is
// down, both the kind (any Command) and the side (the right one).
type modifier struct {
	code  uint16
	flags uint64
}

const (
	maskShift   = 0x20000
	maskControl = 0x40000
	maskOption  = 0x80000
	maskCommand = 0x100000
	maskFn      = 0x800000
)

var modifiers = map[string]modifier{
	"left_shift":    {56, maskShift | 0x02},
	"right_shift":   {60, maskShift | 0x04},
	"left_control":  {59, maskControl | 0x01},
	"right_control": {62, maskControl | 0x2000},
	"left_option":   {58, maskOption | 0x20},
	"right_option":  {61, maskOption | 0x40},
	"left_cmd":      {55, maskCommand | 0x08},
	"right_cmd":     {54, maskCommand | 0x10},
	"fn":            {63, maskFn},
}

// Names is every key that can be held.
func Names() string {
	var names []string
	for n := range modifiers {
		names = append(names, n)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// Press holds a key down, or lets it go.
func Press(name string, down bool) error {
	m, ok := modifiers[name]
	if !ok {
		return fmt.Errorf("%q is no key puffin can hold: one of %s", name, Names())
	}
	return post(m, down)
}

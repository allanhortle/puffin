//go:build !darwin

package meet

import "errors"

func Read() Mic { return None }

func Toggle() (Mic, error) { return None, errors.New("muting a call is only done on macOS") }

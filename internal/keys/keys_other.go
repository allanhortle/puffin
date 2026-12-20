//go:build !darwin

package keys

import "errors"

func post(modifier, bool) error { return errors.New("holding a key is only done on macOS") }

func tap(uint16) error { return errors.New("pressing a key is only done on macOS") }

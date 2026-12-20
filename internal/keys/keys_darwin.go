package keys

/*
#cgo LDFLAGS: -framework ApplicationServices
#include <ApplicationServices/ApplicationServices.h>

static int post_modifier(int code, unsigned long long flags, int down) {
	CGEventRef e = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)code, down ? true : false);
	if (e == NULL) {
		return -1;
	}
	CGEventSetType(e, kCGEventFlagsChanged);
	CGEventSetFlags(e, down ? (CGEventFlags)flags : 0);
	CGEventPost(kCGHIDEventTap, e);
	CFRelease(e);
	return 0;
}

static int tap_key(int code) {
	for (int down = 1; down >= 0; down--) {
		CGEventRef e = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)code, down ? true : false);
		if (e == NULL) {
			return -1;
		}
		// Whatever modifier a finger happens to be on is not part of it.
		CGEventSetFlags(e, 0);
		CGEventPost(kCGHIDEventTap, e);
		CFRelease(e);
	}
	return 0;
}

static int trusted(void) {
	return AXIsProcessTrusted() ? 1 : 0;
}
*/
import "C"

import "errors"

// A modifier is down and up as macOS's own keyboard says it: a change of
// flags, not a key press. Posting one needs Accessibility access, which
// macOS grants to the app puffin was started from.
func post(m modifier, down bool) error {
	if C.trusted() == 0 {
		return errors.New("macOS has not let puffin press keys: allow it under System Settings, Privacy & Security, Accessibility")
	}
	d := C.int(0)
	if down {
		d = 1
	}
	if C.post_modifier(C.int(m.code), C.ulonglong(m.flags), d) != 0 {
		return errors.New("macOS would not make the key event")
	}
	return nil
}

func tap(code uint16) error {
	if C.trusted() == 0 {
		return errors.New("macOS has not let puffin press keys: allow it under System Settings, Privacy & Security, Accessibility")
	}
	if C.tap_key(C.int(code)) != 0 {
		return errors.New("macOS would not make the key event")
	}
	return nil
}

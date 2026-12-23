package meet

/*
#cgo LDFLAGS: -framework ApplicationServices
#include <ApplicationServices/ApplicationServices.h>
#include <stdlib.h>
#include <string.h>

// The app whose window is on top. Asked of the window server, since the
// usual way to ask is only kept up to date in a program with an event loop.
static pid_t front_pid(void) {
	pid_t pid = 0;
	CFArrayRef all = CGWindowListCopyWindowInfo(kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID);
	if (all == NULL) return 0;
	for (CFIndex i = 0; i < CFArrayGetCount(all) && pid == 0; i++) {
		CFDictionaryRef w = CFArrayGetValueAtIndex(all, i);
		int layer = -1;
		CFNumberRef n = CFDictionaryGetValue(w, kCGWindowLayer);
		if (n == NULL || !CFNumberGetValue(n, kCFNumberIntType, &layer) || layer != 0) continue;
		n = CFDictionaryGetValue(w, kCGWindowOwnerPID);
		if (n != NULL) CFNumberGetValue(n, kCFNumberIntType, &pid);
	}
	CFRelease(all);
	return pid;
}

static CFTypeRef attr(AXUIElementRef e, CFStringRef name) {
	CFTypeRef v = NULL;
	return AXUIElementCopyAttributeValue(e, name, &v) == kAXErrorSuccess ? v : NULL;
}

// text is an attribute as a C string, to be freed, or NULL.
static char *text(AXUIElementRef e, CFStringRef name) {
	CFTypeRef v = attr(e, name);
	if (v == NULL) return NULL;
	char *out = NULL;
	if (CFGetTypeID(v) == CFStringGetTypeID()) {
		CFIndex size = CFStringGetMaximumSizeForEncoding(CFStringGetLength(v), kCFStringEncodingUTF8) + 1;
		out = malloc(size);
		if (out != NULL && !CFStringGetCString(v, out, size, kCFStringEncodingUTF8)) {
			free(out);
			out = NULL;
		}
	}
	CFRelease(v);
	return out;
}

// front_window is the focused window of the app on top, to be released.
static AXUIElementRef front_window(void) {
	pid_t pid = front_pid();
	if (pid == 0) return NULL;
	AXUIElementRef app = AXUIElementCreateApplication(pid);
	AXUIElementSetMessagingTimeout(app, 0.5);
	CFTypeRef w = attr(app, kAXFocusedWindowAttribute);
	CFRelease(app);
	if (w != NULL && CFGetTypeID(w) != AXUIElementGetTypeID()) {
		CFRelease(w);
		return NULL;
	}
	return (AXUIElementRef)w;
}

// find is the button under e whose label starts "Turn on microphone" or
// "Turn off microphone", to be released, with its label, to be freed. left is
// how many more elements to look at before giving up.
static AXUIElementRef find(AXUIElementRef e, int *left, char **label) {
	if ((*left)-- <= 0) return NULL;
	char *role = text(e, kAXRoleAttribute);
	int button = role != NULL && strcmp(role, "AXButton") == 0;
	free(role);
	if (button) {
		char *l = text(e, kAXDescriptionAttribute);
		if (l == NULL || *l == 0) {
			free(l);
			l = text(e, kAXTitleAttribute);
		}
		if (l != NULL && (strncmp(l, "Turn on microphone", 18) == 0 || strncmp(l, "Turn off microphone", 19) == 0)) {
			*label = l;
			return (AXUIElementRef)CFRetain(e);
		}
		free(l);
		return NULL;
	}
	CFTypeRef kids = attr(e, kAXChildrenAttribute);
	if (kids == NULL) return NULL;
	AXUIElementRef found = NULL;
	if (CFGetTypeID(kids) == CFArrayGetTypeID()) {
		for (CFIndex i = 0; i < CFArrayGetCount(kids) && found == NULL; i++) {
			found = find(CFArrayGetValueAtIndex(kids, i), left, label);
		}
	}
	CFRelease(kids);
	return found;
}

static int trusted(void) { return AXIsProcessTrusted() ? 1 : 0; }
static int press(AXUIElementRef e) { return AXUIElementPerformAction(e, kAXPressAction); }
static void release(AXUIElementRef e) { CFRelease(e); }
static char *title(AXUIElementRef e) { return text(e, kAXTitleAttribute); }
static int none(AXUIElementRef e) { return e == NULL; }
*/
import "C"

import (
	"errors"
	"fmt"
	"unsafe"
)

// elementLimit is how much of a page is looked through. A call is a few
// hundred elements.
const elementLimit = 5000

// Read is the microphone of the call in front.
func Read() Mic {
	mic, _ := button(false)
	return mic
}

// Toggle presses the microphone's button, and returns what it was before.
func Toggle() (Mic, error) {
	if C.trusted() == 0 {
		return None, errors.New("macOS has not let puffin press buttons: allow it under System Settings, Privacy & Security, Accessibility")
	}
	return button(true)
}

func button(press bool) (Mic, error) {
	w := C.front_window()
	if C.none(w) != 0 {
		return None, nil
	}
	defer C.release(w)
	title := C.title(w)
	defer C.free(unsafe.Pointer(title))
	if title == nil || !isMeet(C.GoString(title)) {
		return None, nil
	}
	left := C.int(elementLimit)
	var label *C.char
	b := C.find(w, &left, &label)
	if C.none(b) != 0 {
		return None, nil
	}
	defer C.release(b)
	defer C.free(unsafe.Pointer(label))
	mic := micOf(C.GoString(label))
	if press && mic != None {
		if code := C.press(b); code != 0 {
			return mic, fmt.Errorf("Meet's microphone button would not be pressed (%d)", int(code))
		}
	}
	return mic, nil
}

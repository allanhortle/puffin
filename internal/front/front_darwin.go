package front

/*
#cgo LDFLAGS: -framework ApplicationServices
#include <ApplicationServices/ApplicationServices.h>

// front is the app whose window is on top, with its name. Asked of the window
// server, since the usual way to ask is only kept up to date in a program
// with an event loop.
static int front(char *name, int size) {
	int pid = 0;
	name[0] = 0;
	CFArrayRef all = CGWindowListCopyWindowInfo(kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID);
	if (all == NULL) return 0;
	for (CFIndex i = 0; i < CFArrayGetCount(all) && pid == 0; i++) {
		CFDictionaryRef w = CFArrayGetValueAtIndex(all, i);
		int layer = -1;
		CFNumberRef n = CFDictionaryGetValue(w, kCGWindowLayer);
		if (n == NULL || !CFNumberGetValue(n, kCFNumberIntType, &layer) || layer != 0) continue;
		n = CFDictionaryGetValue(w, kCGWindowOwnerPID);
		if (n != NULL) CFNumberGetValue(n, kCFNumberIntType, &pid);
		CFStringRef owner = CFDictionaryGetValue(w, kCGWindowOwnerName);
		if (owner != NULL && !CFStringGetCString(owner, name, size, kCFStringEncodingUTF8)) name[0] = 0;
	}
	CFRelease(all);
	return pid;
}
*/
import "C"

// App is the app in front: its process and its name, or 0 and empty if there
// is no telling.
func App() (pid int, name string) {
	var buf [256]C.char
	pid = int(C.front(&buf[0], C.int(len(buf))))
	return pid, C.GoString(&buf[0])
}

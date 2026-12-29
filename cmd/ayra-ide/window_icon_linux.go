//go:build linux && !android

package main

/*
#cgo pkg-config: x11
#include <stdint.h>
#include <stdlib.h>
#include <X11/Xatom.h>
#include <X11/Xlib.h>

static void ayra_set_net_wm_icon(void *dpy, unsigned long win, const uint32_t *words, size_t n) {
	if (!dpy || win == 0 || !words || n == 0) {
		return;
	}
	Display *display = (Display *)dpy;
	Atom atom = XInternAtom(display, "_NET_WM_ICON", False);
	if (atom == None) {
		return;
	}
	unsigned long *buf = (unsigned long *)malloc(n * sizeof(unsigned long));
	if (!buf) {
		return;
	}
	for (size_t i = 0; i < n; i++) {
		buf[i] = (unsigned long)words[i];
	}
	XChangeProperty(display, (Window)win, atom, XA_CARDINAL, 32, PropModeReplace, (const unsigned char *)buf, (int)n);
	XFlush(display);
	free(buf);
}
*/
import "C"

import (
	"unsafe"

	"github.com/arthurdm10/ayra-ide/internal/ui/appicon"

	gioapp "gioui.org/app"
)

type windowIconSetter struct {
	lastWindow uintptr
}

func (s *windowIconSetter) apply(e gioapp.ViewEvent) {
	x11, ok := e.(gioapp.X11ViewEvent)
	if !ok || !x11.Valid() || x11.Window == s.lastWindow {
		return
	}
	words := appicon.EncodeNetWMIcon(appicon.WindowIcons())
	if len(words) == 0 {
		return
	}
	C.ayra_set_net_wm_icon(
		x11.Display,
		C.ulong(x11.Window),
		(*C.uint32_t)(unsafe.Pointer(unsafe.SliceData(words))),
		C.size_t(len(words)),
	)
	s.lastWindow = x11.Window
}

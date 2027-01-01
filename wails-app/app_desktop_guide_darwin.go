//go:build darwin && cgo

// wails-app/app_desktop_guide_darwin.go
//
// Go's side of the card in app_desktop_guide_darwin.m.
package main

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework QuartzCore
#include <stdlib.h>
void monoGuideShow(const char *app, const char *title, const char *body, const char *chip);
void monoGuideClose(void);
*/
import "C"
import "unsafe"

func nativeShowGuide(app, title, body, chip string) {
	args := []*C.char{C.CString(app), C.CString(title), C.CString(body), C.CString(chip)}
	C.monoGuideShow(args[0], args[1], args[2], args[3]) // copies before returning
	for _, s := range args {
		C.free(unsafe.Pointer(s))
	}
}

func nativeCloseGuide() { C.monoGuideClose() }

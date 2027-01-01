//go:build !darwin || !cgo

// wails-app/app_desktop_guide_other.go
//
// Only macOS has permission lists to drag into.
package main

func nativeShowGuide(app, title, body, chip string) {}
func nativeCloseGuide()                             {}

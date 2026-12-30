//go:build production

// wails-app/app_desktop_preview_production.go
//
// Release builds have no preview.
package main

func newDesktopHelper() desktopHelper { return realDesktopHelper{} }

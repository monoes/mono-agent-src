//go:build production

// wails-app/app_desktop_preview_production.go
//
// Release builds have no preview. The real helper integration replaces this.
package main

func newDesktopHelper() desktopHelper { return noDesktopHelper{} }

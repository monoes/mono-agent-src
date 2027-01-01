package main

import "testing"

// The native binding, against the real library. Preflight never prompts; the
// key is read only when this process already may.
func TestCoreGraphicsBinds(t *testing.T) {
	k := openKeys()
	if k == nil {
		t.Fatal("CoreGraphics symbols did not load")
	}
	if k.Allowed() {
		k.EscDown()
	} else {
		t.Log("this process has no Input Monitoring: the key was not read")
	}
}

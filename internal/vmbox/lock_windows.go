package vmbox

import "os"

import "errors"

// There is no `container` on Windows; refusing keeps every path closed.
func tryLock(string) (func(), error) { return nil, errors.New("the desktop VM only runs on macOS") }

func ownedByRoot(os.FileInfo) bool { return false }

// UNTESTED: compile-checked only, never run on a Windows machine.

package desktopctl

import (
	"context"
	"errors"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32                = windows.NewLazySystemDLL("user32.dll")
	kernel32              = windows.NewLazySystemDLL("kernel32.dll")
	procGetLastInputInfo  = user32.NewProc("GetLastInputInfo")
	procOpenInputDesktop  = user32.NewProc("OpenInputDesktop")
	procCloseDesktop      = user32.NewProc("CloseDesktop")
	procGetUserObjectInfo = user32.NewProc("GetUserObjectInformationW")
	procGetTickCount      = kernel32.NewProc("GetTickCount")
)

type windowsSystem struct{}

// NewSystem reads idle time and the lock state from user32.
func NewSystem() System { return windowsSystem{} }

func (windowsSystem) IdleFor(context.Context) (time.Duration, error) {
	info := struct{ size, tick uint32 }{size: 8}
	if ok, _, err := procGetLastInputInfo.Call(uintptr(unsafe.Pointer(&info))); ok == 0 {
		return 0, err
	}
	now, _, _ := procGetTickCount.Call()
	return time.Duration(uint32(now)-info.tick) * time.Millisecond, nil
}

// ScreenLocked: the desktop receiving input is not the user's own while the
// lock screen or an elevation prompt is up.
func (windowsSystem) ScreenLocked(context.Context) (bool, error) {
	const desktopReadObjects, uoiName = 0x0001, 2
	desk, _, _ := procOpenInputDesktop.Call(0, 0, desktopReadObjects)
	if desk == 0 {
		return true, nil
	}
	defer procCloseDesktop.Call(desk)
	var name [64]uint16
	var n uint32
	if ok, _, err := procGetUserObjectInfo.Call(desk, uoiName, uintptr(unsafe.Pointer(&name[0])), unsafe.Sizeof(name), uintptr(unsafe.Pointer(&n))); ok == 0 {
		return false, err
	}
	return windows.UTF16ToString(name[:]) != "Default", nil
}

type boxAsker struct{}

// NewAsker shows message boxes whose default is No. Another process of the
// user can answer them: they are not a boundary against one. A typed phrase
// cannot be asked for, so grants that need one are not available.
func NewAsker() Asker { return boxAsker{} }

func (boxAsker) Ask(ctx context.Context, p Prompt) (bool, error) {
	if p.Phrase != "" {
		return false, errors.New(Unsupported)
	}
	title, err := windows.UTF16PtrFromString(p.Title)
	if err != nil {
		return false, err
	}
	text, err := windows.UTF16PtrFromString(p.Message + "\n\n" + p.Allow + "?")
	if err != nil {
		return false, err
	}
	answer := make(chan bool, 1)
	go func() {
		const idYes = 6
		r, err := windows.MessageBox(0, text, title, windows.MB_YESNO|windows.MB_ICONWARNING|windows.MB_DEFBUTTON2|windows.MB_SYSTEMMODAL|windows.MB_SETFOREGROUND)
		answer <- err == nil && r == idYes
	}()
	select {
	case yes := <-answer:
		return yes, nil
	case <-ctx.Done(): // the box stays up; its answer no longer counts
		return false, ctx.Err()
	}
}

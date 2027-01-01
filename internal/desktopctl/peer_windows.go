// UNTESTED: compile-checked only, never run on a Windows machine.

package desktopctl

import (
	"errors"
	"net"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// sioUnixPeerPID is SIO_AF_UNIX_GETPEERPID.
const sioUnixPeerPID = 0x58000100

// peerOf asks the kernel which process is on the other end, and accepts it
// only when it runs as the same user as the helper.
func peerOf(conn net.Conn) (Caller, error) {
	u, ok := conn.(*net.UnixConn)
	if !ok {
		return Caller{}, errors.New("not a unix socket")
	}
	raw, err := u.SyscallConn()
	if err != nil {
		return Caller{}, err
	}
	var pid, n uint32
	var cerr error
	if err := raw.Control(func(fd uintptr) {
		cerr = windows.WSAIoctl(windows.Handle(fd), sioUnixPeerPID, nil, 0, (*byte)(unsafe.Pointer(&pid)), 4, &n, nil, 0)
	}); err != nil {
		return Caller{}, err
	}
	if cerr != nil {
		return Caller{}, cerr
	}
	proc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return Caller{}, err
	}
	defer windows.CloseHandle(proc)
	var token windows.Token
	if err := windows.OpenProcessToken(proc, windows.TOKEN_QUERY, &token); err != nil {
		return Caller{}, err
	}
	defer token.Close()
	theirs, err := token.GetTokenUser()
	if err != nil {
		return Caller{}, err
	}
	ours, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return Caller{}, err
	}
	if !theirs.User.Sid.Equals(ours.User.Sid) {
		return Caller{}, errors.New("the caller is another user")
	}
	// The server compares with os.Getuid, which is -1 here.
	return Caller{PID: int(pid), UID: os.Getuid()}, nil
}

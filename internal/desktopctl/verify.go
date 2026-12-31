package desktopctl

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
)

// verifyInstalled checks that the process on the socket runs the installed
// helper's executable, and that a system install is root's. It stops another
// program from simply listening on the socket. It is not proof against a
// process that opens the socket and then turns itself into the helper.
func verifyInstalled(home string) func(net.Conn) error {
	return func(conn net.Conn) error {
		app, dev, ok := InstalledApp(home)
		if !ok {
			return errors.New("no helper is installed")
		}
		return verifyPeer(conn, filepath.Join(app, "Contents", "MacOS", HelperExe), !dev)
	}
}

func verifyPeer(conn net.Conn, exe string, rootOwned bool) error {
	peer, err := peerOf(conn)
	if err != nil {
		return err
	}
	got, err := exeOf(peer.PID)
	if err != nil {
		return fmt.Errorf("process %d cannot be read: %w", peer.PID, err)
	}
	want, err := os.Stat(exe)
	if err != nil {
		return err
	}
	have, err := os.Stat(got)
	if err != nil {
		return err
	}
	if !os.SameFile(want, have) {
		return fmt.Errorf("process %d runs %s", peer.PID, got)
	}
	if rootOwned && !ownedBy(want, 0) {
		return fmt.Errorf("%s is not owned by root", exe)
	}
	return nil
}

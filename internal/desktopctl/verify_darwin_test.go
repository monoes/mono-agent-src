package desktopctl

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestTheClientChecksWhoAnswers(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "dv") // socket paths are short
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	l, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	conn, err := net.Dial("unix", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyPeer(conn, self, false); err != nil {
		t.Fatalf("this process runs its own executable: %v", err)
	}
	if err := verifyPeer(conn, "/bin/ls", false); err == nil {
		t.Fatal("another program passed")
	}
	if os.Getuid() != 0 {
		if err := verifyPeer(conn, self, true); err == nil {
			t.Fatal("a user-owned file passed as a system install")
		}
	}
}

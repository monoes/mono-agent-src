package httpnodes

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/monoes/mono-agent/internal/workflow"
)

// A test server on a port that an earlier test server in this package had is
// the same host to the node: the node's remembered key for 127.0.0.1 and that
// port must still match.
func TestSSHTestServerOnAReusedPortIsTheSameHost(t *testing.T) {
	port, _ := startExecServer(t, envAccept)
	path, err := tofuKnownHostsPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	// what an earlier test server on this port left there
	line := knownhosts.Line([]string{knownhosts.Normalize(net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))}, testHostSigner(t).PublicKey())
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(line + "\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := (&SSHNode{}).Execute(context.Background(), workflow.NodeInput{ExecutionID: "exec-7"}, sshNodeConfig(port, 10)); err != nil {
		t.Fatal(err)
	}
}

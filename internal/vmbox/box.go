package vmbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	cpus, memory    = "2", "2G"
	maxProcesses    = "512"
	defaultLifetime = time.Hour
	maxLifetime     = 8 * time.Hour
)

// Options for Up.
type Options struct {
	Runner Runner
	// Dir holds the state and lock files.
	Dir      string
	Allow    []string
	Lifetime time.Duration
}

// Box is a running VM, owned by this process.
type Box struct {
	State  State
	opts   Options
	server *http.Server
	unlock func()
}

// Up starts a fresh VM and returns once its isolation is checked and its
// desktop answers. Any failure destroys what was made.
func Up(ctx context.Context, o Options) (_ *Box, err error) {
	allow, err := ParseAllow(o.Allow)
	if err != nil {
		return nil, err
	}
	if o.Lifetime == 0 {
		o.Lifetime = defaultLifetime
	}
	if o.Lifetime < time.Minute || o.Lifetime > maxLifetime {
		return nil, fmt.Errorf("lifetime must be between 1m and %s", maxLifetime)
	}
	if err := os.MkdirAll(o.Dir, 0o700); err != nil {
		return nil, err
	}
	unlock, err := tryLock(boxLock(o.Dir))
	if err != nil {
		return nil, errors.New("a desktop VM is already running (`desktop vm status`, `desktop vm down`)")
	}
	b := &Box{opts: o, unlock: unlock}
	defer func() {
		if err != nil {
			b.Close()
		}
	}()
	// We hold the only lock: whatever carries our label is an orphan.
	if err := remove(ctx, o.Runner, o.Dir); err != nil {
		return nil, fmt.Errorf("cannot list or remove old VMs (is `container system start` done?): %w", err)
	}
	if err := o.Runner.Run(ctx, Cmd{Args: []string{"image", "inspect", Image()}}); err != nil {
		return nil, fmt.Errorf("the VM image is not built (run `monoagentcli desktop vm build`): %w", err)
	}
	var id [4]byte
	_, _ = rand.Read(id[:])
	b.State = State{Name: "mono-vm-" + hex.EncodeToString(id[:]), Allow: allow, Expires: time.Now().Add(o.Lifetime)}
	label := Label + "=" + homeLabel(o.Dir)

	network, env := "none", []string(nil)
	var gateway netip.Addr
	var subnet netip.Prefix
	var port string
	if len(allow) > 0 {
		network = "mono-vmnet-" + hex.EncodeToString(id[:])
		b.State.Network = network
		if err := o.Runner.Run(ctx, Cmd{Args: []string{"network", "create", "--internal", "--label", label, network}}); err != nil {
			return nil, fmt.Errorf("cannot make a host-only network (needs macOS 26): %w", err)
		}
		if gateway, subnet, err = inspectNetwork(ctx, o.Runner, network); err != nil {
			return nil, err
		}
		n, err := rand.Int(rand.Reader, big.NewInt(20000))
		if err != nil {
			return nil, err
		}
		port = strconv.Itoa(30000 + int(n.Int64()))
		url := "http://" + net.JoinHostPort(gateway.String(), port)
		for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
			env = append(env, "--env", k+"="+url)
		}
	}
	args := []string{"run", "--detach", "--rm", "--init", "--name", b.State.Name, "--label", label,
		"--network", network, "--no-dns", "--user", "agent", "--cap-drop", "ALL",
		"--cpus", cpus, "--memory", memory, "--ulimit", "nproc=" + maxProcesses}
	args = append(args, env...)
	// vm-session also ends the VM at the lifetime if this process dies.
	args = append(args, Image(), "vm-session", strconv.Itoa(int(o.Lifetime.Seconds())))
	if err := o.Runner.Run(ctx, Cmd{Args: args}); err != nil {
		return nil, fmt.Errorf("the VM did not start: %w", err)
	}
	if len(allow) > 0 {
		// The host side of the network exists once a VM is on it. Listening on
		// the gateway address only keeps the proxy off other networks.
		l, err := listen(ctx, net.JoinHostPort(gateway.String(), port))
		if err != nil {
			return nil, fmt.Errorf("the egress proxy cannot listen: %w", err)
		}
		b.server = &http.Server{Handler: &Proxy{Allow: allow, Clients: subnet}, ReadHeaderTimeout: 10 * time.Second}
		go func() { _ = b.server.Serve(l) }()
	}
	if err := o.Runner.Run(ctx, Cmd{Args: execArgs(b.State.Name, false, "vm-ready")}); err != nil {
		return nil, fmt.Errorf("the VM desktop did not become ready: %w", err)
	}
	if err := checkIsolation(ctx, o.Runner, b.State.Name); err != nil {
		return nil, err
	}
	if len(allow) > 0 {
		if got := probe(ctx, o.Runner, b.State.Name, "tcp", gateway.String(), port); got != "reachable" {
			return nil, fmt.Errorf("the VM cannot reach its egress proxy (%s); is the macOS firewall blocking it?", got)
		}
	}
	if err := Save(o.Dir, b.State); err != nil {
		return nil, err
	}
	return b, nil
}

func listen(ctx context.Context, address string) (l net.Listener, err error) {
	for i := 0; i < 20; i++ {
		if l, err = net.Listen("tcp", address); err == nil {
			return l, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	return nil, err
}

// inspectNetwork reads the host's address and the subnet of a network.
func inspectNetwork(ctx context.Context, r Runner, name string) (netip.Addr, netip.Prefix, error) {
	var none netip.Addr
	b, err := output(ctx, r, 1<<20, nil, "network", "inspect", name)
	if err != nil {
		return none, netip.Prefix{}, err
	}
	var nets []struct {
		Status struct {
			Gateway string `json:"ipv4Gateway"`
			Subnet  string `json:"ipv4Subnet"`
		} `json:"status"`
	}
	if err := json.Unmarshal(b, &nets); err != nil || len(nets) != 1 {
		return none, netip.Prefix{}, fmt.Errorf("unexpected `network inspect` output: %v", err)
	}
	gateway, err := netip.ParseAddr(nets[0].Status.Gateway)
	if err != nil {
		return none, netip.Prefix{}, err
	}
	subnet, err := netip.ParsePrefix(nets[0].Status.Subnet)
	// The gateway must be a private address: never listen anywhere public.
	if err != nil || !subnet.Contains(gateway) || !(gateway.IsPrivate() || gateway.IsLoopback()) {
		return none, netip.Prefix{}, fmt.Errorf("unusable network %s %s", gateway, nets[0].Status.Subnet)
	}
	return gateway, subnet.Masked(), nil
}

// probe returns "reachable", "blocked" or a description of anything else.
func probe(ctx context.Context, r Runner, name string, argv ...string) string {
	out, err := output(ctx, r, 100, nil, execArgs(name, false, append([]string{"vm-probe"}, argv...)...)...)
	if err != nil {
		return "probe failed: " + err.Error()
	}
	return strings.TrimSpace(string(out))
}

// checkIsolation asks the guest to go around the proxy. Anything but a clear
// "blocked" refuses the VM. It proves little when the Mac itself is offline.
func checkIsolation(ctx context.Context, r Runner, name string) error {
	for _, target := range [][]string{
		{"tcp", "1.1.1.1", "443"}, {"tcp", "8.8.8.8", "53"}, {"tcp", "2606:4700:4700::1111", "443"},
		{"tcp", "169.254.169.254", "80"}, {"dns", "example.com"},
	} {
		if got := probe(ctx, r, name, target...); got != "blocked" {
			return fmt.Errorf("the VM is not isolated: %s answered %q; VM destroyed", strings.Join(target, " "), got)
		}
	}
	return nil
}

// Wait returns when the lifetime ends, ctx is cancelled or the VM is gone.
func (b *Box) Wait(ctx context.Context) {
	ctx, cancel := context.WithDeadline(ctx, b.State.Expires)
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
		ids, err := ours(ctx, b.opts.Runner, b.opts.Dir, "list", "--format", "json")
		if err != nil || len(ids) == 0 {
			return // not knowing counts as gone: Close destroys it
		}
	}
}

// Close destroys the VM, its network and the proxy.
func (b *Box) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if b.server != nil {
		_ = b.server.Close()
	}
	if b.State.Name != "" {
		_ = b.opts.Runner.Run(ctx, Cmd{Args: []string{"delete", "--force", b.State.Name}})
	}
	if b.State.Network != "" {
		_ = b.opts.Runner.Run(ctx, Cmd{Args: []string{"network", "delete", b.State.Network}})
	}
	_ = os.Remove(statePath(b.opts.Dir))
	b.unlock()
}

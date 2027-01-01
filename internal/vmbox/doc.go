// Package vmbox is desktop control inside a disposable Linux VM, run with
// Apple's `container` CLI (github.com/apple/container, checked against 1.8.0).
//
// The VM has no host mounts, published ports or host sockets. Everything goes
// through `container exec` with an argument vector: no host shell, and text on
// stdin. With no listed domains it has no network at all; with domains it is on
// a host-only network and reaches them only through Proxy. Every failure ends
// with the VM destroyed or an error: nothing here ever acts on the host.
// What the guest says (screen text, patches) is untrusted data.
package vmbox

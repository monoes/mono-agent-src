# Desktop VM

`monoagentcli desktop vm` runs a disposable Linux desktop with Apple's
[`container`](https://github.com/apple/container) tool (flags checked against
release 1.8.0). monoagent installs nothing.

## Install and first run

1. Apple silicon Mac. macOS 26 or later for `--allow` (isolated networks).
2. Download the signed installer package from
   <https://github.com/apple/container/releases> and open it (admin password).
3. `container system start` and accept the Linux kernel download.
4. `monoagentcli desktop vm build` (Debian by digest, packages from a dated
   snapshot.debian.org).
5. `monoagentcli desktop vm up` in one terminal. The VM lives as long as that
   command.

## Use

```bash
monoagentcli desktop vm up --repo . --allow example.com   # --allow: only you, not an agent
monoagentcli desktop vm request mousepad          # dialog on your screen
monoagentcli desktop vm act open --app mousepad
monoagentcli desktop vm see mousepad               # prints observation and element ids
monoagentcli desktop vm act type --observation o1-ab12cd --element e3 --text hello
monoagentcli desktop vm watch          # view only
monoagentcli desktop vm take           # you drive; agent actions are refused meanwhile
monoagentcli desktop vm patch out.patch   # never applied for you
monoagentcli desktop vm down
```

## What protects what

- No host folders, published ports or host sockets. Files go in as a git bundle
  of `HEAD` and come out as a patch.
- Without `--allow` the VM has no network (`--network none`).
- With `--allow` it is on a host-only network. A proxy in the `up` process serves
  HTTP (port 80) and CONNECT (port 443) for the listed domains, and refuses any
  that resolve to a private, link-local or reserved address.
- At start the VM tries to go around the proxy; if anything answers, or a probe
  fails, it is destroyed.
- The desktop's `stop` switch also stops actions in the VM.

## Limits

- A host-only network lets the VM reach services on your Mac that listen on all
  interfaces. Only the proxy's own address is meant to be used; nothing blocks
  the others.
- The proxy does not look inside TLS, so a listed domain that shares a CDN can
  front for another, and anything copied in can be sent to a listed domain.
- `desktop vm apps|request|see|act` go through the desktop helper, so it has to be
  installed (`desktop setup`, or `setup --dev`). The same rules, one-time
  approvals, record, limits, lease and stop apply as on the real desktop. A rule
  or an allowance for a VM app never applies to an app of this Mac, vault secrets
  are not typed into the VM, and `--screenshot` (the whole VM screen) is refused
  while a browser or an app you have not allowed is on it. The helper runs
  `/usr/local/bin/container` only if it is a plain file that only root can change.
- `up`, `down`, `copy-in`, `patch`, `watch` and `take` go to `container`
  directly. A shell of yours can run `container exec` too: the helper's rules are
  the route monoagent offers, not a wall around the VM.
- None of this has been run against a real `container` yet, network isolation
  included.

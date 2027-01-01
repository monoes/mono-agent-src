package agentdesktop

// Version is the pinned agent-desktop release (Apache-2.0, vercel-labs).
const Version = "1.4.1"

// Pin is one platform's release: the tarball's digest (from the release's
// checksums.txt) and the digest of each file taken from it, computed from the
// tarball after its digest was checked. The Linux and Windows pins have never
// been run.
type Pin struct {
	Target, Tarball string
	Files           map[string]string
}

// Pins by GOOS/GOARCH.
var Pins = map[string]Pin{
	"darwin/arm64": {Target: "aarch64-apple-darwin", Tarball: "2954c39e95c9091092f3a7422be3c996cb272022dcc4e1bbe4ebb2263f61c038", Files: map[string]string{
		"agent-desktop":              "be27bc095b059e6214b17eb81f0caac1547ff6a523a805dd6c98117b273696ca",
		"agent-desktop-macos-helper": "e140f59473406a56dda02a81921171df4b8b7cd49bb1b983f38e95eeae32d30d",
	}},
	"darwin/amd64": {Target: "x86_64-apple-darwin", Tarball: "d8d0b4705f353ac666c4ce775c72d2d196c16d63514aa75a36b6a903b9f77710", Files: map[string]string{
		"agent-desktop":              "76649153d05146e70ba6237b1ead598a94a8901b34b4ea5a140cd74d01a10ea8",
		"agent-desktop-macos-helper": "44179e85d401e902031bc316e0d11711ab7bc7273f4f8e3b63235d73e799c140",
	}},
	"linux/arm64": {Target: "aarch64-unknown-linux-gnu", Tarball: "f249f9fe0ed4018eca51803b10d59a97daf9187c18c86d6b7d395b39f7dadc06", Files: map[string]string{
		"agent-desktop":                       "95559a1c18bd18a6b7474e057c90182eef3bc69ab623f21b8642e324751a7f7a",
		"agent-desktop-linux-clipboard-owner": "b21bcff8474dc74861ce8f66aecbc8c5b6b8b9b7639fa21a2e462fff6ed2df5e",
	}},
	"linux/amd64": {Target: "x86_64-unknown-linux-gnu", Tarball: "c23fe4e4bcc59dc3775482a623c73c7984c62b2f8dd0ffdec0a92e6bebff6605", Files: map[string]string{
		"agent-desktop":                       "61f4dd15c39f6532d4ae3eba46b36d8d98b3c910f9d0343533283697691180fb",
		"agent-desktop-linux-clipboard-owner": "0c4fc0496ecd38701068edc269b4438e64611ca60316f006006b048aa4057da3",
	}},
	"windows/arm64": {Target: "aarch64-pc-windows-msvc", Tarball: "7e8962f55c58cd52e21363bd3b45cf41073bdc53f80df59ce340a3d8c6e6c1b2", Files: map[string]string{
		"agent-desktop.exe": "20c929c511868b163767cc45fa8f7ba4a4bcf4ca5b30f0fcb985b304f1959c33",
	}},
	"windows/amd64": {Target: "x86_64-pc-windows-msvc", Tarball: "6eedf935ad62b73bd8fe2ce029d870694455f9a0b26bc5a548d4e0eebf8a0f7d", Files: map[string]string{
		"agent-desktop.exe": "48a53a92809ea506985ae67d3961327474670964899307e0657ca65ae811192c",
	}},
}

package apipkg

import "github.com/monoes/mono-agent/internal/connections"

// takesPlatform is whether a connection of platform is one of the package's
// credentials.
func (p *Package) takesPlatform(platform string) bool {
	for i := range p.Credentials {
		if connections.Serves(platform, p.Credentials[i].EffectivePlatform()) {
			return true
		}
	}
	return false
}

// TakesCredentialPlatform implements workflow.CredentialPlatforms for the
// package's webhook registrar.
func (w webhookRegistrar) TakesCredentialPlatform(_ map[string]any, platform string) bool {
	p, err := w.pkg()
	return err == nil && p.takesPlatform(platform)
}

// TakesCredentialPlatform implements workflow.CredentialPlatforms: an app
// node takes the connections its package declares.
func (n *Node) TakesCredentialPlatform(_ map[string]any, platform string) bool {
	return n.pkg.takesPlatform(platform)
}

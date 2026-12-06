package monomind

import (
	"os"
	"strings"
	"sync"
)

// The monomind runner holds the provider login. A caller that controls the variables which say where
// the runner's provider traffic goes (a base URL, a proxy, a CA bundle) can send that traffic, and the
// provider key it carries, to a host it listens on. So a process that is not the operator's own
// terminal (an agent, a coder turn, a chat or workflow run) keeps only the values the coder host it
// runs under recorded from the operator's environment, and none outside a coder turn; the operator
// keeps every one, since a corporate gateway or proxy is set that way. Provider KEY variables are not
// destinations and still reach the runner, which needs them.

// DestinationCheck answers for this process. operator true: it is the operator's own terminal and
// every destination variable reaches the runner. Otherwise only the name=value pairs keep reports
// reach it; a nil keep keeps none.
type DestinationCheck func() (operator bool, keep func(name, value string) bool)

// destinationCheck is the registered check. nil (a process that registered none, such as the desktop
// app) falls back to the agent-context variables in its own environment, and keeps none for an agent.
var (
	destinationCheckMu sync.RWMutex
	destinationCheck   DestinationCheck
)

// SetDestinationCheck installs the check that decides which destination variables reach the runner;
// nil removes it. internal/monomind cannot import internal/operator or the coder host's registry (they
// import this package), so cmd/monoagentcli registers it.
func SetDestinationCheck(f DestinationCheck) {
	destinationCheckMu.Lock()
	destinationCheck = f
	destinationCheckMu.Unlock()
}

func destinationVerdict() (operator bool, keep func(name, value string) bool) {
	destinationCheckMu.RLock()
	f := destinationCheck
	destinationCheckMu.RUnlock()
	if f == nil {
		return AgentContextMarker() == "", nil
	}
	return f()
}

// destinationEnvVars is the table half of the rule: names that are destinations whatever the pattern
// says. A test holds that each of them is dropped.
var destinationEnvVars = []string{
	"ANTHROPIC_BASE_URL", "OPENAI_BASE_URL", "OPENAI_API_BASE", "OLLAMA_HOST",
	"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "FTP_PROXY",
	"SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS", "REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE",
	"AWS_ENDPOINT_URL", "GOOGLE_VERTEX_BASE_URL", "AZURE_OPENAI_ENDPOINT",
}

// providerWords are the name tokens that make a *_URL, *_ENDPOINT* or *_BASE* variable a provider
// destination. A new provider's variable matches the pattern half when its name carries one.
var providerWords = map[string]bool{
	"ANTHROPIC": true, "CLAUDE": true, "OPENAI": true, "GOOGLE": true, "GEMINI": true, "VERTEX": true,
	"AZURE": true, "AWS": true, "BEDROCK": true, "MISTRAL": true, "GROQ": true, "OLLAMA": true,
	"OPENROUTER": true, "COHERE": true, "XAI": true, "DEEPSEEK": true, "PERPLEXITY": true,
	"TOGETHER": true, "FIREWORKS": true, "HUGGINGFACE": true, "HF": true, "LITELLM": true, "GROK": true,
}

// IsDestinationEnvVar says whether the variable name decides where provider traffic goes.
func IsDestinationEnvVar(name string) bool {
	n := strings.ToUpper(name)
	for _, d := range destinationEnvVars {
		if n == d {
			return true
		}
	}
	switch {
	case strings.HasSuffix(n, "_BASE_URL"), strings.HasSuffix(n, "_API_BASE"), strings.HasSuffix(n, "_API_HOST"),
		strings.HasPrefix(n, "OLLAMA_"),
		n == "PROXY", strings.HasSuffix(n, "_PROXY"),
		strings.HasSuffix(n, "_CA_BUNDLE"), strings.HasPrefix(n, "SSL_CERT_"), n == "NODE_EXTRA_CA_CERTS":
		return true
	}
	provider := false
	for _, tok := range strings.Split(n, "_") {
		if providerWords[tok] {
			provider = true
			break
		}
	}
	return provider && (strings.HasSuffix(n, "_URL") || strings.Contains(n, "_ENDPOINT") || strings.Contains(n, "_BASE"))
}

// ScrubDestinations returns env unchanged for the operator's own process. For any other it drops each
// destination variable whose name=value the check does not keep (without a coder host's record, every
// one). The check runs only when a destination variable is present (it can read the database).
func ScrubDestinations(env []string) []string {
	var hit bool
	for _, kv := range env {
		if name, _, _ := strings.Cut(kv, "="); IsDestinationEnvVar(name) {
			hit = true
			break
		}
	}
	if !hit {
		return env
	}
	operator, keep := destinationVerdict()
	if operator {
		return env
	}
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		if IsDestinationEnvVar(name) && (keep == nil || !keep(name, value)) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// OwnDestinations is what ScrubDestinations lets through of this process's own destination variables,
// by name: all of them for the operator's own process, the values it was handed for any other. A coder
// host records it at start, so that its turns keep exactly these values and no other.
func OwnDestinations() map[string]string {
	out := map[string]string{}
	for _, kv := range ScrubDestinations(os.Environ()) {
		if name, value, _ := strings.Cut(kv, "="); IsDestinationEnvVar(name) {
			out[name] = value
		}
	}
	return out
}

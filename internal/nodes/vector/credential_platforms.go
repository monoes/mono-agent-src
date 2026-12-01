package vector

import (
	"slices"
	"strings"

	"github.com/monoes/mono-agent/internal/connections"
)

// Which saved connections the vector nodes take: those of the provider their
// config names (workflow.CredentialPlatforms).

var embedPlatforms = map[string][]string{
	ProviderOpenAICompatible: {"openai"},
	ProviderAzureOpenAI:      {"azure_openai"},
	ProviderOllama:           {"ollama"},
	ProviderCohere:           {"cohere"},
	ProviderGemini:           {"gemini_api"},
	ProviderMistral:          {"mistral"},
	ProviderHuggingFace:      {"huggingface"},
	ProviderBedrock:          {"aws"},
	ProviderDatabricks:       {"databricks", "databricks_sp"},
	ProviderVertex:           {"google_service_account"},
	ProviderOracle:           {"oracle"},
}

var storePlatforms = map[string][]string{
	StoreQdrant:       {"qdrant"},
	StorePinecone:     {"pinecone"},
	StorePGVector:     {"postgresql", "supabase"},
	StoreSupabase:     {"supabase"},
	StoreWeaviate:     {"weaviate"},
	StoreMilvus:       {"milvus"},
	StoreMongoDBAtlas: {"mongodb"},
	StoreRedis:        {"redis"},
	StoreChroma:       {"chroma"},
	StoreAzureSearch:  {"azure_ai_search"},
	StoreDatabricks:   {"databricks", "databricks_sp"},
	StoreOracle:       {"oracle"},
}

func takes(platforms []string, platform string) bool {
	return slices.ContainsFunc(platforms, func(p string) bool { return connections.Serves(platform, p) })
}

// takesEmbed is whether an embedding config's provider takes platform's
// connection.
func takesEmbed(config map[string]interface{}, platform string) bool {
	return takes(embedPlatforms[strings.ToLower(strOr(config, ProviderOpenAICompatible, "provider"))], platform)
}

// TakesCredentialPlatform implements workflow.CredentialPlatforms.
func (n *EmbedNode) TakesCredentialPlatform(config map[string]interface{}, platform string) bool {
	return takesEmbed(config, platform)
}

// TakesCredentialPlatform implements workflow.CredentialPlatforms: the
// store's own connection, by its provider.
func (n *StoreNode) TakesCredentialPlatform(config map[string]interface{}, platform string) bool {
	return takes(storePlatforms[strings.ToLower(str(config, "provider"))], platform)
}

// TakesCredentialPlatform implements workflow.CredentialPlatforms: an
// embeddings sub-node's connection is its provider's; the others take none.
func (n *subNode) TakesCredentialPlatform(config map[string]interface{}, platform string) bool {
	return n.typ == TypeEmbeddings && takesEmbed(config, platform)
}

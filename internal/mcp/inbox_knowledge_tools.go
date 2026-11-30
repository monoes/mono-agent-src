package mcp

// inboxKnowledgeTools are the tools that close the loop on what agents write:
// the approval items of their sends, and the documents and knowledge a
// profile holds.
func inboxKnowledgeTools() []tool {
	return append(hilReadTools(), knowledgeTools()...)
}

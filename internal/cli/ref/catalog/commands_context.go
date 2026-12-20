package catalog

var contextCommandDocs = []cmdDoc{
	{
		Name:     "instructions",
		Short:    "Read or set the instructions every chat starts with: global, or one profile's with --profile",
		Usage:    "monoagentcli instructions get|set [--profile P] [--text T | --file F]",
		Flags:    "  --text string  the instructions text (empty clears it)\n  --file string  read the text from a file (set reads standard input otherwise)",
		Examples: []string{"monoagentcli instructions get", "monoagentcli --profile work instructions set --text \"Answer in Spanish.\""},
	},
	{
		Name:     "context show",
		Short:    "Print the context a chat of this kind starts with: App map, global and profile instructions, kind addendum (read only)",
		Usage:    "monoagentcli --profile P context show [--kind default|coder|org] [--repo DIR]",
		Flags:    "  --kind string  chat kind (default \"default\")\n  --repo string  coder chats: folder whose AGENTS.md / CLAUDE.md is read",
		Examples: []string{"monoagentcli --profile work context show --kind coder --repo . --json"},
	},
}

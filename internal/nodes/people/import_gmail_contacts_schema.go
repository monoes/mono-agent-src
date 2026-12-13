package peoplenodes

// ImportGmailContactsNodeSchema documents the config keys
// ImportGmailContactsNode.Execute reads out of its map[string]interface{}
// config — see internal/nodes/control.SetNodeSchema's doc comment for why
// this is a companion struct rather than the runtime config, and
// internal/tools/schemagen for the tag grammar.
//
// credential_platform: gmail
type ImportGmailContactsNodeSchema struct {
	CredentialID string `json:"credential_id" schema:"label=Gmail Account,type=credential_picker,required"`

	Query string `json:"query" schema:"label=Search Query,type=text,placeholder=newer_than:1y -category:promotions,help=Optional Gmail search that selects the messages whose senders are imported."`

	Label string `json:"label" schema:"label=Label,type=text,placeholder=INBOX,help=Optional. Only messages with this label (its name or id)."`

	MaxMessages float64 `json:"max_messages" schema:"label=Max Messages,type=number,default=500,help=Most messages to read (newest first)， at most 5000."`

	DryRun bool `json:"dry_run" schema:"label=Dry Run,type=boolean,default=false,help=Report what would be created or merged and change nothing."`

	ProfileID string `json:"profile_id" schema:"label=Profile ID,type=text,help=Optional. Must match the workflow's profile (leave blank to use it)."`
}

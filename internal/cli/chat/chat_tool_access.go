package chat

// The desktop app's tool-access setting, named exactly as the UI shows it so
// an assistant's message leads to a real place. The labels are the English
// strings of wails-app/frontend/src/locales/en.json (settingsPage.assistantToolAccess,
// ui6SetPage.tools_enable); TestToolAccessTextMatchesUI keeps them equal.
const (
	AssistantToolsSettingLabel = "Assistant Tool Access"
	AssistantToolsOptionLabel  = "Enable monoagent tools (workflows, people, vault metadata)"

	// AssistantToolsSettingPath is the navigable path: the app's Settings page,
	// its "Assistant Tool Access" section, the checkbox below.
	AssistantToolsSettingPath = `Settings (sidebar) → section "` + AssistantToolsSettingLabel + `" → checkbox "` + AssistantToolsOptionLabel + `"`

	// AssistantToolsScopeNote is what the setting does not cover. It is the
	// desktop assistant chat's setting only; a coder conversation or an
	// open-ended run takes no monoagent tools from it, and the model can never
	// change it.
	AssistantToolsScopeNote = `This setting belongs to assistant chats in the desktop app; the person changes it themselves (you cannot), and it does not apply to a coder conversation or an open-ended run, whose tools come from that conversation's own access level. If this is one of those, do not send them to this setting.`
)

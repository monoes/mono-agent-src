package n8nimport

import (
	"strings"

	dbnodes "github.com/monoes/mono-agent/internal/nodes/db"
)

// dbCredentialPlatform overrides the credential platform name when it differs
// from the suffix of the mono node type (e.g. db.postgres -> postgresql).
var dbCredentialPlatform = map[string]string{
	"db.postgres": "postgresql",
}

// n8n database and queue nodes converted through internal/nodes/db's
// parameter tables (Postgres, MySQL, Oracle, SQL Server, Snowflake,
// TimescaleDB, CrateDB, QuestDB, MongoDB, Redis, Kafka, RabbitMQ, AMQP,
// MQTT, LDAP). The queue triggers are left unmapped until the engine
// registers those trigger types.
func init() {
	for n8nType, m := range dbnodes.N8nNodeMappings {
		if m.Trigger {
			continue
		}
		spec, defaults := dbParamSpec(m.MonoType, m.Params, m.Operations), m.Defaults
		var v1Spec paramSpec
		hasV1 := len(m.V1Params) > 0
		if hasV1 {
			v1Spec = dbParamSpec(m.MonoType, m.V1Params, m.Operations)
		}
		platform := m.MonoType[strings.Index(m.MonoType, ".")+1:]
		if p, ok := dbCredentialPlatform[m.MonoType]; ok {
			platform = p
		}
		Register(n8nType, func(c *MapContext) Mapping {
			c.Ignore("resource") // MongoDB's; its operations are unique without it
			useV1 := hasV1 && !c.version(2)
			curSpec := spec
			if useV1 {
				curSpec = v1Spec
			}
			mp := mapWithParams(c, curSpec)
			if mp.Config == nil {
				return mp
			}
			// Our defaults fill only what the node didn't set (n8n leaves
			// defaults out of exports); set values win.
			for k, v := range defaults {
				if _, set := mp.Config[k]; !set {
					mp.Config[k] = v
				}
			}
			if useV1 {
				// n8n v1 columns may include ":type" suffixes (e.g. "name:text,email").
				if cols, ok := mp.Config["columns"].(string); ok && strings.Contains(cols, ":") {
					parts := strings.Split(cols, ",")
					for i, p := range parts {
						parts[i] = strings.TrimSpace(strings.Split(p, ":")[0])
					}
					mp.Config["columns"] = strings.Join(parts, ",")
				}
				// n8n v1 update defaults updateKey to "id".
				if mp.Config["operation"] == "update" {
					if _, set := mp.Config["match_columns"]; !set {
						mp.Config["match_columns"] = "id"
					}
				}
			}
			if len(c.Credentials) > 0 {
				mp.Config["credential_id"] = c.Credential(platform)
			}
			return mp
		})
	}
}

// dbParamSpec turns a db mapping into the importer's parameter spec; its
// operation renames and data_mode values are option-value rewrites (defaults
// are filled in by the mapper, after the node's own values).
func dbParamSpec(monoType string, params, ops map[string]string) paramSpec {
	spec := paramSpec{
		Type:   monoType,
		Params: params,
		Values: map[string]map[string]string{
			"data_mode": {
				"autoMapInputData": "auto_map",
				"defineBelow":      "define",
			},
		},
	}
	if len(ops) > 0 {
		spec.Values["operation"] = ops
	}
	return spec
}

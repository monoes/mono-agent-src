package dbnodes

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"sort"
	"strings"

	_ "github.com/lib/pq"
	"github.com/monoes/mono-agent/internal/workflow"
)

var validIdentifier = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_.]*$`)

func validateIdentifier(name string) error {
	if !validIdentifier.MatchString(name) {
		return fmt.Errorf("invalid SQL identifier: %q", name)
	}
	return nil
}

// validateWhereClause rejects a WHERE expression that tries to break out of the
// single statement it belongs to. The clause is still raw SQL (that flexibility
// is the point of the node), but a shared or generated workflow must not be able
// to append a second statement or comment-truncate the query — the escalation
// vectors that turn a filter into "; DROP TABLE ...". A bare ';' or '--'/'/*'
// comment sequence is never needed in a legitimate boolean WHERE expression.
func validateWhereClause(where string) error {
	if strings.Contains(where, ";") {
		return fmt.Errorf("where clause may not contain ';' (stacked statements are not allowed)")
	}
	if strings.Contains(where, "--") || strings.Contains(where, "/*") || strings.Contains(where, "*/") {
		return fmt.Errorf("where clause may not contain SQL comment sequences")
	}
	return nil
}

// PostgresNode executes PostgreSQL queries.
// Type: "db.postgres"
type PostgresNode struct{}

func (n *PostgresNode) Type() string { return "db.postgres" }

// PerItemConfigFields declares sqlPerItemFields (see its doc comment).
func (n *PostgresNode) PerItemConfigFields() []string { return sqlPerItemFields }

// openSQL opens a database/sql handle; tests swap it for sqlmock.
var openSQL = sql.Open

// openPingedSQL opens driver/dsn and checks the server answers.
func openPingedSQL(ctx context.Context, nodeType, driver, dsn string) (*sql.DB, error) {
	db, err := openSQL(driver, dsn)
	if err != nil {
		return nil, fmt.Errorf("%s: open failed: %w", nodeType, err)
	}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("%s: ping failed: %w", nodeType, err)
	}
	return db, nil
}

func (n *PostgresNode) Execute(ctx context.Context, input workflow.NodeInput, config map[string]interface{}) ([]workflow.NodeOutput, error) {
	return executePostgresFamily(ctx, "db.postgres", postgresDialect, input, config)
}

// executePostgresFamily runs db.postgres and the Postgres-wire nodes
// (TimescaleDB, CrateDB, QuestDB) that share its driver.
func executePostgresFamily(ctx context.Context, nodeType string, d *sqlDialect, input workflow.NodeInput, config map[string]interface{}) ([]workflow.NodeOutput, error) {
	dsn, _ := config["connection_string"].(string)
	if dsn == "" {
		return nil, fmt.Errorf("%s: 'connection_string' is required", nodeType)
	}
	if nodeType != "db.postgres" || isN8nSQLConfig(config) {
		db, err := openPingedSQL(ctx, nodeType, "postgres", dsn)
		if err != nil {
			return nil, err
		}
		defer db.Close()
		return runSQLOps(ctx, nodeType, d, dbRunner{db}, input, config)
	}

	config, err := resolveForItem(ctx, config, sqlPerItemFields, firstItem(input), input)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", nodeType, err)
	}
	operation, _ := config["operation"].(string)
	if operation == "" {
		operation = "select"
	}

	db, err := openPingedSQL(ctx, nodeType, "postgres", dsn)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	query, _ := config["query"].(string)
	var params []interface{}
	if rawParams, ok := config["params"].([]interface{}); ok {
		params = rawParams
	}

	table, _ := config["table"].(string)
	dataMap, _ := config["data"].(map[string]interface{})

	if query == "" && table != "" {
		var buildErr error
		query, params, buildErr = buildPostgresQuery(operation, table, dataMap, params, config)
		if buildErr != nil {
			return nil, fmt.Errorf("db.postgres: %w", buildErr)
		}
	}
	if query == "" {
		return nil, fmt.Errorf("db.postgres: 'query' or 'table' is required")
	}

	switch operation {
	case "select":
		rows, err := db.QueryContext(ctx, query, params...)
		if err != nil {
			return nil, fmt.Errorf("db.postgres: query failed: %w", err)
		}
		defer rows.Close()

		cols, err := rows.Columns()
		if err != nil {
			return nil, fmt.Errorf("db.postgres: columns failed: %w", err)
		}

		var items []workflow.Item
		for rows.Next() {
			values := make([]interface{}, len(cols))
			valuePtrs := make([]interface{}, len(cols))
			for i := range values {
				valuePtrs[i] = &values[i]
			}
			if err := rows.Scan(valuePtrs...); err != nil {
				return nil, fmt.Errorf("db.postgres: scan failed: %w", err)
			}
			rowData := make(map[string]interface{}, len(cols))
			for i, col := range cols {
				v := values[i]
				if b, ok := v.([]byte); ok {
					rowData[col] = string(b)
				} else {
					rowData[col] = v
				}
			}
			items = append(items, workflow.NewItem(rowData))
		}
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("db.postgres: rows error: %w", err)
		}
		return []workflow.NodeOutput{{Handle: "main", Items: items}}, nil

	default: // insert, update, delete, execute
		result, err := db.ExecContext(ctx, query, params...)
		if err != nil {
			return nil, fmt.Errorf("db.postgres: exec failed: %w", err)
		}
		rowsAffected, _ := result.RowsAffected()
		// Postgres driver doesn't support LastInsertId — use 0
		item := workflow.NewItem(map[string]interface{}{
			"rows_affected":  rowsAffected,
			"last_insert_id": int64(0),
		})
		return []workflow.NodeOutput{{Handle: "main", Items: []workflow.Item{item}}}, nil
	}
}

// buildPostgresQuery constructs a simple SQL query for the given operation.
// Uses $1, $2, ... placeholders for PostgreSQL.
func buildPostgresQuery(operation, table string, data map[string]interface{}, existingParams []interface{}, config map[string]interface{}) (string, []interface{}, error) {
	if err := validateIdentifier(table); err != nil {
		return "", nil, fmt.Errorf("invalid table name: %w", err)
	}
	keys := make([]string, 0, len(data))
	for k := range data {
		if err := validateIdentifier(k); err != nil {
			return "", nil, fmt.Errorf("invalid column name: %w", err)
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)

	whereClause, _ := config["where"].(string)
	if whereClause != "" {
		if err := validateWhereClause(whereClause); err != nil {
			return "", nil, err
		}
	}

	switch operation {
	case "insert":
		if len(data) == 0 {
			return "", nil, fmt.Errorf("insert requires 'data'")
		}
		cols := make([]string, 0, len(data))
		placeholders := make([]string, 0, len(data))
		params := make([]interface{}, 0, len(data))
		idx := 1
		for _, k := range keys {
			cols = append(cols, `"`+k+`"`)
			placeholders = append(placeholders, fmt.Sprintf("$%d", idx))
			params = append(params, data[k])
			idx++
		}
		q := fmt.Sprintf(`INSERT INTO "%s" (%s) VALUES (%s)`, table, strings.Join(cols, ", "), strings.Join(placeholders, ", "))
		return q, params, nil

	case "update":
		if len(data) == 0 {
			return "", nil, fmt.Errorf("update requires 'data'")
		}
		if whereClause == "" && len(existingParams) == 0 {
			return "", nil, fmt.Errorf("UPDATE requires a WHERE clause")
		}
		sets := make([]string, 0, len(data))
		params := make([]interface{}, 0, len(data)+len(existingParams))
		idx := 1
		for _, k := range keys {
			sets = append(sets, fmt.Sprintf(`"%s" = $%d`, k, idx))
			params = append(params, data[k])
			idx++
		}
		params = append(params, existingParams...)
		q := fmt.Sprintf(`UPDATE "%s" SET %s`, table, strings.Join(sets, ", "))
		if whereClause != "" {
			q += " WHERE " + whereClause
		}
		return q, params, nil

	case "delete":
		if whereClause == "" {
			return "", nil, fmt.Errorf("DELETE requires a WHERE clause")
		}
		q := fmt.Sprintf(`DELETE FROM "%s" WHERE %s`, table, whereClause)
		return q, existingParams, nil

	case "select":
		q := fmt.Sprintf(`SELECT * FROM "%s"`, table)
		if whereClause != "" {
			q += " WHERE " + whereClause
		}
		return q, existingParams, nil

	default:
		return "", nil, fmt.Errorf("cannot auto-build query for operation %q", operation)
	}
}

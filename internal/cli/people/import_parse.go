package people

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

// customPrefix starts a CSV column that holds one custom field.
const customPrefix = "custom."

// importFormat is the format of an import file: --format when given, else
// the file's extension (.csv is CSV, anything else JSON).
func importFormat(flag, path string) (string, error) {
	switch f := strings.ToLower(strings.TrimSpace(flag)); f {
	case "json", "csv":
		return f, nil
	case "":
		if strings.EqualFold(filepath.Ext(path), ".csv") {
			return "csv", nil
		}
		return "json", nil
	default:
		return "", fmt.Errorf("--format %q: use json or csv", flag)
	}
}

// parseImportRows returns the rows of an import file as JSON-shaped maps. A
// key a row names is present in its map; a key it leaves out is absent.
func parseImportRows(data []byte, format string) ([]map[string]interface{}, error) {
	if format == "csv" {
		return parseCSVRows(data)
	}
	var rows []map[string]interface{}
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, fmt.Errorf("parsing JSON array: %w", err)
	}
	return rows, nil
}

// parseCSVRows reads a CSV file with a header row. An empty cell is left out
// of its row (so it keeps the stored value); a column named custom.<key>
// goes into the row's custom_fields.
func parseCSVRows(data []byte) ([]map[string]interface{}, error) {
	r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	records, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("parsing CSV: %w", err)
	}
	if len(records) == 0 {
		return nil, nil
	}
	header := make([]string, len(records[0]))
	for i, h := range records[0] {
		h = strings.TrimSpace(h)
		if len(h) > len(customPrefix) && strings.EqualFold(h[:len(customPrefix)], customPrefix) {
			header[i] = customPrefix + strings.TrimSpace(h[len(customPrefix):])
		} else {
			header[i] = strings.ToLower(h)
		}
	}
	rows := make([]map[string]interface{}, 0, len(records)-1)
	for _, rec := range records[1:] {
		row := map[string]interface{}{}
		for i, cell := range rec {
			cell = strings.TrimSpace(cell)
			if cell == "" || header[i] == "" {
				continue
			}
			if key, ok := strings.CutPrefix(header[i], customPrefix); ok {
				custom, _ := row["custom_fields"].(map[string]interface{})
				if custom == nil {
					custom = map[string]interface{}{}
					row["custom_fields"] = custom
				}
				custom[key] = cell
				continue
			}
			row[header[i]] = cell
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// splitMulti splits a cell holding several values on ";" or "|".
func splitMulti(s string) []string {
	var out []string
	for _, v := range strings.FieldsFunc(s, func(r rune) bool { return r == ';' || r == '|' }) {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// stringList reads the values of a multi-valued field: a JSON array of
// strings, or one string that may hold several separated by ";" or "|".
func stringList(v interface{}, key string, row int) ([]string, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case string:
		return splitMulti(x), nil
	case []interface{}:
		var out []string
		for _, e := range x {
			s, ok := e.(string)
			if !ok {
				return nil, fmt.Errorf("row %d: %s holds a value that is not text", row, key)
			}
			out = append(out, splitMulti(s)...)
		}
		return out, nil
	}
	return nil, fmt.Errorf("row %d: %s is neither text nor a list of text", row, key)
}

// boolField reads a yes/no field: a JSON boolean, 0 or 1, or text such as
// true/false, yes/no, 1/0. ok is false when the row leaves it out.
func boolField(raw map[string]interface{}, key string, row int) (val, ok bool, err error) {
	switch x := raw[key].(type) {
	case nil:
		return false, false, nil
	case bool:
		return x, true, nil
	case float64:
		if x == 0 || x == 1 {
			return x == 1, true, nil
		}
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "yes", "y":
			return true, true, nil
		case "no", "n", "":
			return false, true, nil
		}
		if b, perr := strconv.ParseBool(strings.TrimSpace(x)); perr == nil {
			return b, true, nil
		}
	}
	return false, false, fmt.Errorf("row %d: %s %v is not true or false", row, key, raw[key])
}

// mergeList is stored followed by the values of add it does not hold yet;
// two values are the same when key gives them the same non-empty key.
func mergeList(stored, add []string, key func(string) string) []string {
	out := append([]string(nil), stored...)
	seen := make(map[string]bool, len(out)+len(add))
	for _, v := range out {
		seen[key(v)] = true
	}
	for _, v := range add {
		if k := key(v); k != "" && !seen[k] {
			seen[k] = true
			out = append(out, v)
		}
	}
	return out
}

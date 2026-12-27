package data

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"

	"github.com/monoes/mono-agent/internal/fsconfine"
	"github.com/monoes/mono-agent/internal/workflow"
)

// WriteBinaryFileNode writes binary or text content from an item field to a file.
// Type: "data.write_binary_file"
type WriteBinaryFileNode struct{}

func (n *WriteBinaryFileNode) Type() string { return "data.write_binary_file" }

// PublishesToThirdParty: data.write_binary_file sends nothing off this machine (issue #1418).
func (WriteBinaryFileNode) PublishesToThirdParty() bool { return false }

// WritesLocalStore: data.write_binary_file puts what it is given where another run can read it back (issue #1418).
func (WriteBinaryFileNode) WritesLocalStore() bool { return true }

// PerItemConfigFields declares that "file_path" must be resolved fresh per
// item rather than pre-resolved once against input.Items[0].
func (n *WriteBinaryFileNode) PerItemConfigFields() []string { return []string{"file_path"} }

func (n *WriteBinaryFileNode) Execute(ctx context.Context, input workflow.NodeInput, config map[string]interface{}) ([]workflow.NodeOutput, error) {
	filePathTmpl, _ := config["file_path"].(string)
	if filePathTmpl == "" {
		return nil, fmt.Errorf("data.write_binary_file: file_path is required")
	}

	field, _ := config["field"].(string)
	encoding, _ := config["encoding"].(string)
	if encoding == "" {
		encoding = "base64"
	}
	if encoding != "base64" && encoding != "utf8" {
		return nil, fmt.Errorf("data.write_binary_file: unknown encoding %q", encoding)
	}

	createDirs := true
	if v, ok := config["create_dirs"].(bool); ok {
		createDirs = v
	}

	engine := workflow.NewExpressionEngine()
	outItems := make([]workflow.Item, 0, len(input.Items))

	for i, item := range input.Items {
		filePath, err := engine.EvaluateString(filePathTmpl, input.ItemContext(item.JSON))
		if err != nil {
			return nil, fmt.Errorf("data.write_binary_file: item %d: resolve file_path: %w", i, err)
		}
		if filePath == "" {
			return nil, fmt.Errorf("data.write_binary_file: item %d: file_path is required", i)
		}
		filePath, err = fsconfine.WritePath(ctx, filePath)
		if err != nil {
			return nil, fmt.Errorf("data.write_binary_file: %w", err)
		}

		rawVal, exists := item.JSON[field]
		if !exists {
			return nil, fmt.Errorf("data.write_binary_file: item %d: field %q is missing", i, field)
		}
		src, ok := rawVal.(string)
		if !ok {
			return nil, fmt.Errorf("data.write_binary_file: item %d: field %q must be a string (got %T)", i, field, rawVal)
		}

		var content []byte
		switch encoding {
		case "base64":
			content, err = base64.StdEncoding.DecodeString(src)
			if err != nil {
				return nil, fmt.Errorf("data.write_binary_file: base64 decode field %q: %w", field, err)
			}
		case "utf8":
			content = []byte(src)
		}

		if createDirs {
			dir := filepath.Dir(filePath)
			if err := os.MkdirAll(dir, 0755); err != nil {
				return nil, fmt.Errorf("data.write_binary_file: create dirs for %q: %w", filePath, err)
			}
		}

		if err := writeFileAtomic(filePath, content); err != nil {
			return nil, fmt.Errorf("data.write_binary_file: write %q: %w", filePath, err)
		}

		outItems = append(outItems, workflow.NewItem(map[string]interface{}{
			"bytes_written": len(content),
			"file_path":     filePath,
		}))
	}

	return []workflow.NodeOutput{{Handle: "main", Items: outItems}}, nil
}

// writeFileAtomic writes content to a temporary file in the destination
// directory and atomically renames it into place so a failure never leaves a
// truncated or half-written file behind.
func writeFileAtomic(filePath string, content []byte) error {
	dir := filepath.Dir(filePath)
	tmp, err := os.CreateTemp(dir, ".monoagent-write-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0644); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, filePath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

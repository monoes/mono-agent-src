// Package agent provides workflow nodes backed by locally-installed AI
// agent runtimes, delegated through monomind's Agent Exec Protocol. This is
// the local-agent replacement for the deprecated ai.* provider nodes
// (docs/plans/local-agent-monomind-delegation.md D5).
package agent

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/monoes/mono-agent/internal/agentusage"
	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/nodes/aisub"
	"github.com/monoes/mono-agent/internal/vault"
	"github.com/monoes/mono-agent/internal/workflow"
)

// templatePattern matches {{$json.FIELD}} placeholders in prompt templates —
// same syntax as the deprecated ai.* nodes so migrated prompts keep working.
var templatePattern = regexp.MustCompile(`\{\{\$json\.(\w+)\}\}`)

// AskNode sends each input item through one local AI agent turn.
//
// Config fields:
//
//	"runtime" (string, required): agent runtime id — claude, codex, kimicode, …
//	  (list with `monoagentcli agent scan --installed`), or "auto" to pick a
//	  validated one from the agent roster (pickAuto).
//	"prompt" (string, required): user prompt template. Supports {{$json.FIELD}} placeholders.
//	"model" (string): model override for the runtime.
//	"system_prompt" (string): optional system prompt.
//	"output_key" (string): key to store the agent's answer under (default "agent_response").
//	"timeout" (number): overall per-item timeout in seconds (default 300).
//	"output_schema" (object or JSON string): ask for JSON matching this JSON
//	  Schema; the parsed value is stored under output_key, re-asked once on a
//	  mismatch.
//	"merge_output" (bool): with output_schema and an object answer, also
//	  merge its fields into the item.
//	"concurrency" (number): items run in parallel, up to this many (default 1).
//	"memory" (object): conversation memory {session_key, window, enabled} —
//	  see ask_memory.go.
type AskNode struct{}

// Seams for tests.
var (
	ensureMonomind = monomind.Ensure
	execTurn       = monomind.Exec
)

// askConfig is a node execution's parsed config.
type askConfig struct {
	runtime, model, systemPrompt, promptTemplate, outputKey string
	timeout                                                 time.Duration
	schema                                                  map[string]interface{}
	merge, auto                                             bool
	memory                                                  *memoryOption
	env                                                     map[string]string // a model vendor's turn setup
}

func (n *AskNode) Type() string { return "agent.ask" }

// CredentialDestinationKeys: the vendor whose host gets the connection's
// key is credential_platform's (vendorFor), so it is the connection's own
// (workflow.CheckCredentialDestinations).
func (n *AskNode) CredentialDestinationKeys() [][]string { return [][]string{{"credential_platform"}} }

// PerItemConfigFields holds the prompts back from the engine's one-pass
// config resolution, which uses only the first item: each item's prompt is
// resolved against that item in ask.
func (n *AskNode) PerItemConfigFields() []string {
	return []string{"prompt", "system_prompt", "memory"}
}

func (n *AskNode) Execute(ctx context.Context, input workflow.NodeInput, config map[string]interface{}) ([]workflow.NodeOutput, error) {
	config, err := withSubNodes(input, config)
	if err != nil {
		return nil, err
	}
	vend, err := vendorFor(config, configString(config, "model", ""))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", workflow.ErrInvalidConfig, err)
	}
	if vend != nil {
		config["runtime"], config["model"] = vend.runtime, vend.model
	}
	runtime := configString(config, "runtime", "")
	if runtime == "" {
		return nil, fmt.Errorf("%w: agent.ask node requires \"runtime\" (see `monoagentcli agent scan --installed`, or use \"auto\")", workflow.ErrInvalidConfig)
	}
	promptTemplate := configString(config, "prompt", "")
	if promptTemplate == "" {
		return nil, fmt.Errorf("%w: agent.ask node requires \"prompt\"", workflow.ErrInvalidConfig)
	}
	timeoutSec := configInt(config, "timeout", 300)
	if timeoutSec <= 0 {
		timeoutSec = 300
	}
	schema, err := parseOutputSchema(config["output_schema"])
	if err != nil {
		return nil, fmt.Errorf("%w: agent.ask: %v", workflow.ErrInvalidConfig, err)
	}
	merge, _ := config["merge_output"].(bool)
	memory, err := parseMemoryOption(config["memory"])
	if err != nil {
		return nil, fmt.Errorf("%w: agent.ask: %v", workflow.ErrInvalidConfig, err)
	}
	cfg := askConfig{
		runtime:        runtime,
		model:          configString(config, "model", ""),
		systemPrompt:   configString(config, "system_prompt", ""),
		promptTemplate: promptTemplate,
		outputKey:      configString(config, "output_key", "agent_response"),
		timeout:        time.Duration(timeoutSec) * time.Second,
		schema:         schema,
		merge:          merge,
		memory:         memory,
	}
	if vend != nil {
		cfg.env = vend.env
	}
	concurrency := configInt(config, "concurrency", 1)
	if concurrency < 1 {
		concurrency = 1
	}

	// Handshake once per node execution — catches a missing or
	// protocol-incompatible monomind up front with an actionable error,
	// instead of every item silently returning an empty answer.
	// A failure because the agent is not set up is marked
	// (monomind.MarkNotSetup), so the run's stored error still says so.
	bin, _, err := ensureMonomind(ctx)
	if err != nil {
		return nil, fmt.Errorf("agent.ask: %w", monomind.MarkNotSetup(err))
	}

	db := vault.DBFromContext(ctx)
	if runtime == RuntimeAuto {
		choice, err := pickAuto(ctx, db, cfg.model)
		if err != nil {
			return nil, fmt.Errorf("agent.ask: %w", monomind.MarkNotSetup(err))
		}
		cfg.runtime, cfg.model, cfg.auto = choice.Runtime, choice.Model, true
	}

	t := &asker{bin: bin, cfg: cfg, input: input, db: db, tools: buildTools(input)}
	items := make([]workflow.Item, len(input.Items))
	errs := make([]error, len(input.Items))
	if concurrency == 1 || len(input.Items) <= 1 {
		for i, item := range input.Items {
			if ctx.Err() != nil {
				for j := i; j < len(input.Items); j++ {
					errs[j] = ctx.Err()
				}
				break
			}
			out, err := t.ask(ctx, item)
			if err != nil {
				errs[i] = err
				if isFatalItemErr(ctx, err) {
					for j := i + 1; j < len(input.Items); j++ {
						errs[j] = err
					}
					break
				}
				continue
			}
			items[i] = out
		}
	} else {
		t.askAll(ctx, input.Items, items, errs, concurrency)
	}

	var succeeded []workflow.Item
	var failedIdx []int
	var failedErrs []error
	for i := range input.Items {
		if errs[i] != nil {
			failedIdx = append(failedIdx, i)
			failedErrs = append(failedErrs, errs[i])
		} else {
			succeeded = append(succeeded, items[i])
		}
	}
	if len(failedIdx) == 0 {
		return []workflow.NodeOutput{
			{Handle: "main", Items: items},
		}, nil
	}
	if len(succeeded) == 0 {
		return nil, failedErrs[0]
	}
	outs := []workflow.NodeOutput{
		{Handle: "main", Items: succeeded},
	}
	return outs, &workflow.PartialItemsError{
		Succeeded:     outs,
		FailedIndexes: failedIdx,
		Errs:          failedErrs,
	}
}

// withSubNodes applies the AI sub-nodes attached to the node over its own
// config: a chat model sets runtime and model, a memory the memory option,
// an output parser output_schema. Without any the config is returned as is.
func withSubNodes(input workflow.NodeInput, config map[string]interface{}) (map[string]interface{}, error) {
	if len(input.SubNodes) == 0 {
		return config, nil
	}
	out := make(map[string]interface{}, len(config)+3)
	for k, v := range config {
		out[k] = v
	}
	if m, ok := aisub.ModelOf(input); ok {
		if m.Platform != "" {
			out["credential_platform"], out["credential"] = m.Platform, m.Credential
		}
		if _, vendor := vendors[m.Platform]; vendor && m.Runtime == "" {
			m.Runtime = "opencode" // set by the vendor connection
		}
		if m.Runtime == "" {
			return nil, fmt.Errorf("%w: agent.ask: the attached chat model %q has no runtime (see `monoagentcli agent scan --installed`, or use \"auto\")", workflow.ErrInvalidConfig, m.Name)
		}
		out["runtime"], out["model"] = m.Runtime, m.Model
	}
	if mem, ok := aisub.MemoryOf(input); ok {
		out["memory"] = mem
	}
	schema, ok, err := aisub.OutputSchemaOf(input)
	if err != nil {
		return nil, fmt.Errorf("%w: agent.ask: %v", workflow.ErrInvalidConfig, err)
	}
	if ok {
		out["output_schema"] = schema
	}
	return out, nil
}

// asker runs one node execution's turns.
type asker struct {
	bin   string
	cfg   askConfig
	input workflow.NodeInput
	db    *sql.DB
	tools *agentTools // ai_tool sub-nodes; nil = no tools
}

// isFatalItemErr reports whether an item error is a cancellation or a setup/config
// failure that would fail every remaining item, so the batch should stop early.
func isFatalItemErr(ctx context.Context, err error) bool {
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return true
	}
	return monomind.IsAgentNotSetup(err) || errors.Is(err, workflow.ErrInvalidConfig)
}

// askAll runs items up to n at a time into out (same order), recording per-item
// errors in errs. Non-fatal item failures do not cancel sibling turns so completed
// answers are kept for PartialItemsError; cancellation and setup errors stop early.
func (t *asker) askAll(ctx context.Context, items, out []workflow.Item, errs []error, n int) {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		fatalErr error
		sem      = make(chan struct{}, n)
	)
	waits, dones := t.sessionOrder(items)
	for i, item := range items {
		select {
		case sem <- struct{}{}:
		case <-runCtx.Done():
		}
		if runCtx.Err() != nil {
			mu.Lock()
			fe := fatalErr
			mu.Unlock()
			if fe == nil {
				fe = runCtx.Err()
			}
			errs[i] = fe
			if dones != nil {
				close(dones[i])
			}
			continue
		}
		wg.Add(1)
		go func(i int, item workflow.Item) {
			defer wg.Done()
			defer func() { <-sem }()
			if dones != nil {
				defer close(dones[i])
				if waits[i] != nil {
					select {
					case <-waits[i]:
					case <-runCtx.Done():
						mu.Lock()
						fe := fatalErr
						mu.Unlock()
						if fe == nil {
							fe = runCtx.Err()
						}
						errs[i] = fe
						return
					}
				}
			}
			res, err := t.ask(runCtx, item)
			if err != nil {
				errs[i] = err
				if isFatalItemErr(ctx, err) {
					mu.Lock()
					if fatalErr == nil {
						fatalErr = err
					}
					mu.Unlock()
					cancel()
				}
				return
			}
			out[i] = res
		}(i, item)
	}
	wg.Wait()
}

// ask runs one item: a turn, and with output_schema one re-ask on a mismatch.
func (t *asker) ask(ctx context.Context, item workflow.Item) (workflow.Item, error) {
	cfg := t.cfg
	calls := &toolCallLog{}
	ctx = context.WithValue(ctx, toolCallKey{}, calls)
	prompt, err := t.resolve(cfg.promptTemplate, item)
	if err != nil {
		return workflow.Item{}, fmt.Errorf("agent.ask: prompt: %w", err)
	}
	system, err := t.resolve(cfg.systemPrompt, item)
	if err != nil {
		return workflow.Item{}, fmt.Errorf("agent.ask: system_prompt: %w", err)
	}
	userPrompt := prompt
	var mem *memoryTurn
	if cfg.memory != nil {
		if mem, err = t.memoryStart(ctx, item); err != nil {
			return workflow.Item{}, err
		}
		defer mem.release()
		if mem != nil {
			prompt = mem.wrap(prompt)
		}
	}
	if cfg.schema != nil {
		prompt += schemaInstruction(cfg.schema)
	}
	res, err := t.turn(ctx, prompt, system, "")
	if err != nil {
		return workflow.Item{}, err
	}

	outJSON := copyItemJSON(item)
	if cfg.schema == nil {
		outJSON[cfg.outputKey] = strings.TrimSpace(res.ResultText)
	} else {
		value, verr := parseAgainst(cfg.schema, res.ResultText)
		if verr != nil {
			res, value, err = t.reask(ctx, prompt, system, res.SessionID, verr)
			if err != nil {
				return workflow.Item{}, err
			}
		}
		outJSON[cfg.outputKey] = value
		if obj, ok := value.(map[string]interface{}); ok && cfg.merge {
			for k, v := range obj {
				outJSON[k] = v
			}
		}
	}
	if mem != nil {
		if err := mem.finish(ctx, t.db, userPrompt, outJSON[cfg.outputKey]); err != nil {
			return workflow.Item{}, fmt.Errorf("agent.ask: %w", err)
		}
	}
	outJSON["_agent_session_id"] = res.SessionID
	if len(calls.calls) > 0 {
		outJSON["_agent_tool_calls"] = calls.calls
	}
	if res.SandboxStatus != "" {
		outJSON["_agent_sandbox"] = res.SandboxStatus
	} else {
		delete(outJSON, "_agent_sandbox") // the incoming item's was another turn's
	}
	if cfg.auto {
		outJSON["_agent_runtime"] = cfg.runtime
		if cfg.model != "" {
			outJSON["_agent_model"] = cfg.model
		}
	}
	return workflow.Item{JSON: outJSON}, nil
}

// reask asks once more after a reply that did not match the schema: in the
// same session when there is one, else (or when resuming fails) in a fresh
// turn that carries the original prompt.
func (t *asker) reask(ctx context.Context, prompt, system, sessionID string, verr error) (*monomind.TurnResult, interface{}, error) {
	var res *monomind.TurnResult
	if sessionID != "" {
		r, err := t.turn(ctx, fmt.Sprintf("Your reply did not match the required JSON Schema: %v.%s", verr, schemaInstruction(t.cfg.schema)), system, sessionID)
		if err == nil {
			res = r
		} else if ctx.Err() != nil {
			return nil, nil, err
		}
	}
	if res == nil {
		r, err := t.turn(ctx, prompt+fmt.Sprintf("\n\nA previous reply was rejected: %v.", verr), system, "")
		if err != nil {
			return nil, nil, err
		}
		res = r
	}
	value, err := parseAgainst(t.cfg.schema, res.ResultText)
	if err != nil {
		return nil, nil, fmt.Errorf("agent.ask (%s): the reply did not match output_schema after one retry: %w", t.cfg.runtime, err)
	}
	return res, value, nil
}

// parseAgainst extracts the JSON in reply and validates it.
func parseAgainst(schema map[string]interface{}, reply string) (interface{}, error) {
	v, err := extractJSON(reply)
	if err != nil {
		return nil, err
	}
	if err := validateSchema(schema, v); err != nil {
		return nil, err
	}
	return v, nil
}

// turn runs one agent turn and records its usage.
func (t *asker) turn(ctx context.Context, prompt, system, resume string) (*monomind.TurnResult, error) {
	cfg := t.cfg
	model := cfg.model
	// ResultText holds the reply even when the result event has no text:
	// monomind.ApplyEventToResult assembles it from the assistant events.
	res, err := execTurn(ctx, monomind.ExecOptions{
		Bin:          t.bin,
		Runtime:      cfg.runtime,
		Model:        cfg.model,
		Prompt:       prompt,
		SystemPrompt: system,
		Resume:       resume,
		Timeout:      cfg.timeout,
		// The item travels in the prompt; one shared empty folder
		// for every agent.ask turn, whichever workflow runs it.
		Sandbox:          monomind.TurnSandboxMode,
		WorkspacePurpose: monomind.WorkspaceAgentAsk,
		Env:              cfg.env,
		Tools:            t.toolSpecs(),
		OnToolCall:       t.toolHandler(ctx),
	}, func(ev monomind.Event) {
		if ev.Type == monomind.EventStart && ev.Model != "" {
			model = ev.Model
		}
	})
	if err != nil {
		return nil, fmt.Errorf("agent.ask (%s): %w", cfg.runtime, monomind.MarkNotSetup(err))
	}
	t.record(ctx, model, res)
	if res.Err != nil {
		monomind.ReclassifyMissingRuntime(ctx, cfg.runtime, res)
		return nil, fmt.Errorf("agent.ask (%s) turn failed: %w", cfg.runtime, monomind.MarkNotSetup(res.Err))
	}
	return res, nil
}

// record stores a turn's usage; a failure to store it never fails the turn.
func (t *asker) record(ctx context.Context, model string, res *monomind.TurnResult) {
	if t.db == nil || res == nil {
		return
	}
	wfID, execID := t.input.WorkflowID, t.input.ExecutionID
	if wfID == "" && execID == "" {
		wfID, execID = vault.ExecIDsFromContext(ctx)
	}
	profile, perr := vault.ProfileIDFromContext(ctx)
	if perr != nil {
		return // no profile: nothing to attribute the usage to
	}
	_ = agentusage.RecordTurn(context.WithoutCancel(ctx), t.db, agentusage.Turn{
		ProfileID:   profile,
		Source:      agentusage.SourceAgentAsk,
		WorkflowID:  wfID,
		ExecutionID: execID,
		NodeID:      t.input.NodeID,
		Runtime:     t.cfg.runtime,
		Model:       model,
	}, res)
}

// RegisterAll registers the agent node types into the given registry.
func RegisterAll(r *workflow.NodeTypeRegistry) {
	r.Register("agent.ask", func() workflow.NodeExecutor { return &AskNode{} })
	r.Register("agent.memory", func() workflow.NodeExecutor { return &MemoryNode{} })
}

// expandTemplate replaces {{$json.KEY}} placeholders in template with values from item.JSON.
func expandTemplate(template string, item workflow.Item) string {
	return templatePattern.ReplaceAllStringFunc(template, func(match string) string {
		parts := templatePattern.FindStringSubmatch(match)
		if len(parts) < 2 {
			return match
		}
		key := parts[1]
		if item.JSON == nil {
			return match
		}
		val, ok := item.JSON[key]
		if !ok {
			return match
		}
		return fmt.Sprintf("%v", val)
	})
}

// configString extracts a non-empty string value from config.
func configString(config map[string]interface{}, key, defaultVal string) string {
	if v, ok := config[key]; ok {
		if s, ok := v.(string); ok && s != "" {
			return s
		}
	}
	return defaultVal
}

// configInt extracts an int value from config (JSON numbers arrive as float64).
func configInt(config map[string]interface{}, key string, defaultVal int) int {
	if v, ok := config[key]; ok {
		switch n := v.(type) {
		case float64:
			return int(n)
		case int:
			return n
		}
	}
	return defaultVal
}

// copyItemJSON creates a shallow copy of an item's JSON map.
func copyItemJSON(item workflow.Item) map[string]interface{} {
	m := make(map[string]interface{}, len(item.JSON)+2)
	for k, v := range item.JSON {
		m[k] = v
	}
	return m
}

// resolve evaluates a prompt template ({{ }} expressions, as in any other
// config field) against one item in a single pass so template syntax inside
// item values is never evaluated. Legacy {{$json.FIELD}} placeholders whose
// field is absent from item.JSON are kept literally, as before.
func (t *asker) resolve(tmpl string, item workflow.Item) (string, error) {
	if !strings.Contains(tmpl, "{{") {
		return tmpl, nil
	}
	tmpl = templatePattern.ReplaceAllStringFunc(tmpl, func(match string) string {
		parts := templatePattern.FindStringSubmatch(match)
		if len(parts) < 2 {
			return match
		}
		if item.JSON != nil {
			if _, ok := item.JSON[parts[1]]; ok {
				return match
			}
		}
		return fmt.Sprintf("{{ %q }}", match)
	})
	return workflow.NewExpressionEngine().EvaluateString(tmpl, workflow.ExpressionContext{
		JSON:        item.JSON,
		Node:        t.input.NodeOutputs,
		WorkflowID:  t.input.WorkflowID,
		ExecutionID: t.input.ExecutionID,
		Location:    t.input.Location,
	})
}

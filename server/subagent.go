package server

import (
	"context"
	"encoding/json"
	"strings"

	"neochat/conversation"
	"neochat/provider"
	"neochat/router"
)

const maxSubagents = 3

var subagentTool = provider.FunctionTool{
	Name:        "subagent",
	Description: "Delegate an independent reasoning or review task to another instance of this model only when the user requests delegation. Include the necessary context in task. It has no chat history, tools or files. Each call costs a separate generation. Up to three per answer.",
	Parameters:  map[string]any{"type": "object", "properties": map[string]any{"task": map[string]any{"type": "string", "maxLength": 16000}}, "required": []string{"task"}, "additionalProperties": false},
}

// Use the existing parallel tool queue. A direct, isolated call cannot recurse,
// access the terminal, or emit its own text into the parent's response stream.
func (r *webRun) planSubagent(call provider.ToolCall) (string, func(context.Context) string) {
	var input struct {
		Task string `json:"task"`
	}
	if !r.model.ToolCalling || json.Unmarshal([]byte(call.Arguments), &input) != nil || strings.TrimSpace(input.Task) == "" || len([]rune(input.Task)) > 16000 {
		return "Error: supply a self-contained task of up to 16000 characters.", nil
	}
	gen := r.s.Generators[r.model.Provider]
	if gen == nil {
		return "Error: model unavailable.", nil
	}
	if !r.take(&r.agents, maxSubagents) {
		return "Error: subagent limit for this answer reached.", nil
	}
	index := r.start(conversation.ToolActivity{Tool: call.Name, Title: modelName(r.model), Purpose: clipRunes(input.Task, 160)})
	return "", func(ctx context.Context) string {
		m := r.model
		id := m.ResolveAPIModelID()
		messages := []provider.Message{{Role: "system", Content: "Complete the delegated task independently. You have no tools. Return your findings and any uncertainty to the parent."}, {Role: "user", Content: input.Task}}
		ctx = provider.WithFunctionTools(ctx, nil)
		if r.req.providerKey != "" {
			ctx = provider.WithAPIKey(ctx, r.req.providerKey)
		}
		limit := 4096
		if m.MaxOutputTokens > 0 {
			limit = min(limit, m.MaxOutputTokens)
		}
		res, err := r.s.billedCall(ctx, r.req, r.prepared.plan, generationPool(router.RouteResult{SelectedMode: r.req.RequestedMode}, m), m.CostInputPerMTok, m.CostOutputPerMTok, limit, gen, id, messages, directGenerate)
		if err == nil {
			r.s.recordAuxCostLog(ctx, r.req.UserID, r.prepared.requestID, "subagent", id, m.CostInputPerMTok, m.CostOutputPerMTok, &res)
		}
		result := res.Text
		r.finish(index, func(a *conversation.ToolActivity) {
			if err != nil || strings.TrimSpace(result) == "" {
				a.Error = "Subagent failed"
				result = "Error: subagent returned no usable answer."
				return
			}
			if res.Truncated() {
				result += "\n[Subagent output truncated.]"
			}
			a.Output = clipRunes(result, 4000)
		})
		return result
	}
}

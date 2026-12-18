package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"neochat/conversation"
	"neochat/provider"
	"neochat/terminal"
)

var openWorkspaceTool = provider.FunctionTool{
	Name:        "open_workspace",
	Description: "Open the workspace to run commands, test code or process data. Use Python for complex calculations, large numbers, statistics, financial calculations or whenever accuracy matters. Simple arithmetic usually needs no tool. Open it whenever you need to create or convert a file, draw images, charts or diagrams programmatically, synthesize or edit audio, or generate animations or video with code. Wait for the workspace instructions before proceeding.",
	Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
}

const workspaceOpened = "Workspace tools enabled. "

func (r *webRun) workspaceReady() bool {
	return r.terminalAllowed() && (r.s.WorkspaceGuide == "" || r.workspaceOpen)
}

// CloudTerminal connects only to the private SDK bridge started by the function.
type CloudTerminal struct{ URL, Secret, Guide string }
type cloudStepKey struct{}

func (r *webRun) cloudName() string {
	id := r.prepared.conversationID
	if id == "" || r.req.Incognito {
		id = conversation.NewID()
	}
	return fmt.Sprintf("neo-%x", sha256.Sum256([]byte(r.req.UserID+"\x00"+id)))[:36]
}

type cloudFrame struct {
	Phase, Error string
	Data         []byte
	Result       terminal.Result
}

func (r *webRun) cloudCall(ctx context.Context, payload map[string]any) (cloudFrame, error) {
	var empty cloudFrame
	payload["name"] = r.sandboxName
	payload["temporary"] = r.req.Incognito || r.prepared.conversationID == ""
	data, err := json.Marshal(payload)
	if err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, 230*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", r.s.Cloud.URL, bytes.NewReader(data))
	if err != nil {
		return empty, err
	}
	req.Header.Set("Authorization", "Bearer "+r.s.Cloud.Secret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return empty, &terminal.Error{Message: "sandbox connection interrupted"}
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return empty, &terminal.Error{Message: "sandbox bridge unavailable"}
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, 36<<20))
	for {
		var event cloudFrame
		if err := dec.Decode(&event); err != nil {
			return empty, &terminal.Error{Message: "sandbox response interrupted"}
		}
		if event.Error != "" {
			return empty, &terminal.Error{Message: event.Error}
		}
		switch event.Phase {
		case "allocating", "running":
			if idx, ok := ctx.Value(cloudStepKey{}).(int); ok {
				r.update(idx, func(a *conversation.ToolActivity) { a.Phase = event.Phase })
			}
		case "done":
			return event, nil
		default:
			return empty, &terminal.Error{Message: "invalid sandbox response"}
		}
	}
}

func (r *webRun) cloudRun(ctx context.Context, args terminalArgs, timeout time.Duration) (terminal.Result, error) {
	if timeout <= 0 {
		timeout = time.Minute
	}
	event, err := r.cloudCall(ctx, map[string]any{"op": "run", "command": args.Command, "code": args.Code, "language": args.Language, "timeout": min(timeout, 180*time.Second).Milliseconds()})
	if err != nil {
		return terminal.Result{ExitCode: -1}, err
	}
	return event.Result, nil
}
func (r *webRun) cloudRead(ctx context.Context, path string) ([]byte, string, error) {
	path = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(path), "sandbox:"), "file://")
	event, err := r.cloudCall(ctx, map[string]any{"op": "read", "path": path})
	if err != nil {
		return nil, "", err
	}
	if len(event.Data) == 0 || len(event.Data) > maxSentFileBytes {
		return nil, "", fmt.Errorf("file is empty or too large")
	}
	return event.Data, fileName("", path), nil
}

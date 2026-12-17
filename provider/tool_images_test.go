package provider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"testing"
)

func toolImageFixture() ([]Message, []byte) {
	data := []byte("rendered-png-bytes")
	return []Message{{Role: "user", Content: "inspect"}, {Role: "assistant", ToolCalls: []ToolCall{{ID: "view", Name: "view_image", Arguments: `{"path":"plot.png"}`}, {ID: "other", Name: "run_command", Arguments: `{"command":"true"}`}}}, {Role: "tool", ToolCallID: "view", Content: "Opened plot.png", Parts: []Part{{Type: PartText, Text: "Opened plot.png"}, {Type: PartImage, Name: "plot.png", MIME: "image/png", Data: data}}}, {Role: "tool", ToolCallID: "other", Content: "done"}}, data
}

func TestToolImagesCompatibilityTransports(t *testing.T) {
	messages, data := toolImageFixture()
	ctx := context.Background()
	for name, req := range map[string]any{"chat": (&PolzaClient{}).buildRequest(ctx, "model", messages, false)} {
		t.Run(name, func(t *testing.T) {
			b, err := json.Marshal(req)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(b, []byte(base64.StdEncoding.EncodeToString(data))) || !bytes.Contains(b, []byte("Opened plot.png")) || !bytes.Contains(b, []byte("other")) {
				t.Fatalf("lost image or tool results: %s", b)
			}
		})
	}
	expanded := toolImageMessages(messages)
	if len(expanded) != 5 || expanded[2].Role != "tool" || expanded[3].ToolCallID != "other" || expanded[4].Role != "user" || len(expanded[4].Parts) != 2 {
		t.Fatalf("image interrupted parallel results: %+v", expanded)
	}
	if len(messages[2].Parts) != 2 {
		t.Fatal("mutated original context")
	}
	// Later tool rounds must retain the picture from the earlier inspection.
	messages = append(messages, Message{Role: "assistant", ToolCalls: []ToolCall{{ID: "next", Name: "run_command", Arguments: `{}`}}}, Message{Role: "tool", ToolCallID: "next", Content: "fixed"})
	if len(toolImageMessages(messages)[4].Parts) != 2 {
		t.Fatal("lost previous round image")
	}
}

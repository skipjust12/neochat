package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"neochat/provider"
	"neochat/router"
)

func TestPolzaCatalogOrderAndCapabilities(t *testing.T) {
	c, err := router.LoadCatalog("../configs/models.json")
	if err != nil {
		t.Fatal(err)
	}
	first := map[string]string{"openai": "gpt-6.3-astra", "anthropic": "claude-fable-5.2", "google": "gemini-4-argon", "deepseek": "deepseek-v4-pro-0813", "moonshot": "kimi-k3.1-pro", "spacexai": "grok-4.7"}
	seen := map[string]bool{}
	images := 0
	for _, m := range c.Models {
		if id, ok := first[m.Provider]; ok {
			if m.ID != id {
				t.Errorf("%s first: %s", m.Provider, m.ID)
			}
			delete(first, m.Provider)
		}
		if seen[m.APIModelID] || !strings.Contains(m.APIModelID, "/") {
			t.Fatal(m.APIModelID)
		}
		seen[m.APIModelID] = true
		if m.Kind == "image" {
			images++
			if m.MaxReferenceImages < 1 {
				t.Error(m.ID)
			}
		} else if !m.ToolCalling {
			t.Errorf("missing tools %s", m.ID)
		}
	}
	if len(first) > 0 || images != 5 || len(seen) != 40 {
		t.Fatal(first, images, len(seen))
	}
}

func TestPolzaStreamSubagentAndFlex(t *testing.T) {
	var calls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model    string
			Stream   bool
			Tools    []any
			Messages []struct{ Role, Content, ToolCallID string }
			Provider struct {
				Only  []string
				Allow bool `json:"allow_fallbacks"`
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		if r.Header.Get("Authorization") != "Bearer pza_test" || r.URL.Path != "/chat/completions" || body.Model != "openai/gpt-6-luna" || strings.Join(body.Provider.Only, ",") != "openai/flex" || body.Provider.Allow {
			t.Error("wrong route, model or key")
		}
		switch calls.Add(1) {
		case 1:
			if !body.Stream || !strings.Contains(fmt.Sprint(body.Tools), "subagent") {
				t.Error("missing tool")
			}
			fmt.Fprintln(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"review","function":{"name":"subagent","arguments":"{\"task\":"}}]}}]}`)
			fmt.Fprintln(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"check math\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":42,"completion_tokens":12}}`)
		case 2:
			if body.Stream || len(body.Tools) > 0 || len(body.Messages) != 2 || body.Messages[1].Content != "check math" {
				t.Error("subagent was not isolated")
			}
			fmt.Fprint(w, `{"choices":[{"message":{"content":"checked"}}],"usage":{"prompt_tokens":18,"completion_tokens":2}}`)
			return
		case 3:
			last := body.Messages[len(body.Messages)-1]
			if !body.Stream || last.Role != "tool" || last.Content != "checked" {
				t.Errorf("missing tool continuation: %+v", last)
			}
			fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"Verified"},"finish_reason":"stop"}],"usage":{"prompt_tokens":65,"completion_tokens":3,"prompt_tokens_details":{"cached_tokens":30}}}`)
		default:
			t.Error("unexpected extra request")
		}
		fmt.Fprintln(w, "data: [DONE]")
	}))
	defer api.Close()
	s := newDirectServer(t, &polzaStandIn{})
	c := provider.NewPolzaClient("")
	c.BaseURL = api.URL
	s.Generators["openai"] = c
	s.Router.Catalog.Models[0].FlexRoutes = []string{"openai/flex"}
	events, err := collectStream(s, context.Background(), chatRequest{UserID: "u1", PlanID: "pro", RequestedMode: "manual", ManualModelID: "gpt-6-luna", Message: "delegate", providerKey: "pza_test", Flex: true, WebSearch: "off"})
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 || len(events["activity"]) < 2 || events["done"][0].(chatResponse).ResponseText != "Verified" {
		t.Fatal(calls.Load(), events)
	}
}

func TestPolzaAutoSearchDoesNotBuySearchOnPlainTurn(t *testing.T) {
	vendor := &scriptedPolza{reply: func(map[string]any) (int, []string) { return 200, []string{textChunk("hello"), usageChunk} }}
	s := newWebServer(t, vendor)
	sonar := &provider.FakeClient{}
	s.SonarSearch = sonar
	_, err := collectStream(s, context.Background(), chatRequest{UserID: "u1", PlanID: "pro", RequestedMode: "manual", ManualModelID: "gpt-6-luna", Message: "hello", WebSearch: "auto", SearchProvider: "google", providerKey: "pza_test"})
	if err != nil {
		t.Fatal(err)
	}
	calls := vendor.calls()
	if len(calls) != 1 || len(sonar.Requests) != 0 || calls[0]["plugins"] != nil || !strings.Contains(strings.Join(toolNames(calls[0]), ","), "web_search") {
		t.Fatalf("auto search sent unexpected requests: %v", calls)
	}
}

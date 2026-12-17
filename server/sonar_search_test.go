package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"neochat/router"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"neochat/costlog"
	"neochat/provider"
)

func TestSonarSearchMergesSingletonsAndKeepsSearching(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{}, 4)
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/chat/completions" || req.Header.Get("Authorization") != "Bearer user-polza-key" {
			t.Errorf("route/auth %s", req.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		query := body["messages"].([]any)
		if len(query) != 1 || body["tools"] != nil {
			t.Error("search received chat history/tools")
		}
		turn := query[0].(map[string]any)
		multi := strings.SplitN(turn["content"].(string), "\n", 2)[1]
		n := calls.Add(1)
		if body["model"] != "perplexity/sonar-pro" || n <= 2 && len(strings.Split(multi, "\n")) != map[bool]int{true: 5, false: 2}[strings.HasPrefix(multi, "q0")] {
			t.Errorf("unexpected Sonar batch %q", multi)
		}
		started <- struct{}{}
		select {
		case <-release:
		case <-req.Context().Done():
			return
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"Verified search evidence [OpenAI](https://openai.com/)"},"finish_reason":"stop"}],"citations":["https://openai.com/"],"usage":{"cost_rub":"1.0"}}`)
	}))
	defer upstream.Close()
	r := newBatchRun(t)
	r.req.SearchProvider = "sonar-pro"
	r.req.providerKey = "user-polza-key"
	r.prepared.plan = r.s.Plans["pro"]
	client := provider.NewPolzaClient("")
	client.BaseURL = upstream.URL
	r.s.SonarSearch = client
	var operations []provider.ToolCall
	for i := 0; i < 7; i++ {
		operations = append(operations, batchTool(fmt.Sprint(i), "web_search", map[string]any{"query": fmt.Sprintf("q%d", i)}))
	}
	operations = append(operations, batchTool("duplicate", "web_search", map[string]any{"queries": []string{"q0", "q1"}}))
	finished := make(chan []string, 1)
	go func() { finished <- r.runTools(context.Background(), operations, nil) }()
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("native batches did not start")
		}
	}
	pending := r.snapshot()
	if len(pending) != 7 {
		t.Fatal("lost query records", len(pending))
	}
	// snapshot marks unfinished work as stopped for persistence; live activity
	// must remain pending until the real provider response, never Thinking.
	r.mu.Lock()
	for _, step := range r.activity {
		if !step.Pending || step.Tool != "web_search" {
			t.Error("search state ended before upstream reply")
		}
	}
	r.mu.Unlock()
	close(release)
	results := <-finished
	if calls.Load() != 2 || r.searches != 7 {
		t.Fatalf("calls=%d queries=%d", calls.Load(), r.searches)
	}
	for _, step := range r.snapshot() {
		if step.Error != "" || len(step.Results) != 1 || step.Output == "" {
			t.Fatalf("lost output/sources: %+v", step)
		}
	}
	if !strings.Contains(results[0], "Verified search evidence") {
		t.Fatal("model lost raw evidence")
	}
	r.runTools(context.Background(), []provider.ToolCall{batchTool("later", "web_search", map[string]any{"queries": []string{"follow-up"}})}, nil)
	if calls.Load() != 3 {
		t.Fatal("later searches were blocked")
	}
	entries := r.s.CostLog.(*costlog.InMemoryStore).Entries()
	if len(entries) != 3 {
		t.Fatalf("accounting must be per provider request: %+v", entries)
	}
	r.runTools(context.Background(), []provider.ToolCall{batchTool("cached", "web_search", map[string]any{"query": "q0"})}, nil)
	if calls.Load() != 3 {
		t.Fatal("cache reissued paid search")
	}
}

func TestSonarSearchEvidenceFormats(t *testing.T) {
	for _, raw := range []string{`{"results":[{"url":"https://openai.com/","title":"OpenAI"}]}`, "```json\n{\"queries\":[{\"results\":[{\"url\":\"https://openai.com/\",\"title\":\"OpenAI\"}]}]}\n```", "[OpenAI](https://openai.com/)", "Source: https://openai.com/"} {
		links := parseSonarSearchLinks(raw, nil)
		if len(links) != 1 || links[0].URL != "https://openai.com/" {
			t.Fatalf("parse failed: %s %+v", raw, links)
		}
	}
	if len(parseSonarSearchLinks(`{"results":[{"url":"file:///secret"}]}`, nil)) != 0 {
		t.Fatal("unsafe source URL accepted")
	}
}

func TestSonarSearchRefusalIsNotRetriedOrReplaced(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(403)
		fmt.Fprint(w, `{"error":"denied"}`)
	}))
	defer upstream.Close()
	r := newBatchRun(t)
	r.req.SearchProvider = "sonar-pro"
	r.req.providerKey = "key"
	r.prepared.plan = r.s.Plans["pro"]
	client := provider.NewPolzaClient("")
	client.BaseURL = upstream.URL
	r.s.SonarSearch = client
	result := r.runTools(context.Background(), []provider.ToolCall{batchTool("s", "web_search", map[string]any{"queries": []string{"one", "two"}})}, nil)
	if calls.Load() != 1 || !strings.Contains(result[0], "Error:") {
		t.Fatal("unexpected retry or silent fallback", calls.Load(), result)
	}
	if len(r.s.CostLog.(*costlog.InMemoryStore).Entries()) != 0 {
		t.Fatal("known refusal was charged")
	}
}

func TestSearchProviderSelectionAndForcedSearch(t *testing.T) {
	for _, engine := range []string{"sonar-pro", "google", "sonar"} {
		for _, available := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/available=%t", engine, available), func(t *testing.T) {
				r := newBatchRun(t)
				r.req.SearchProvider = engine
				r.req.WebSearch = webSearchOn
				r.req.Message = "What does this mean?"
				r.req.Quote = "Company X revenue fell by 15 percent"
				r.model = router.Model{ID: "test", ToolCalling: true}
				r.prepared.plan = r.s.Plans["pro"]
				searchResult := provider.GenerateResult{Text: `{"results":[{"url":"https://example.com/report","snippet":"The value is 123"}]}`}
				search := &provider.FakeClient{Responses: []provider.GenerateResult{searchResult}}
				if !available {
					search.Err = errors.New("search rejected")
				}
				r.s.SonarSearch = search
				calls := 0
				generate := func(ctx context.Context, messages []provider.Message) (provider.GenerateResult, error) {
					calls++
					plugin, gotPlugin := provider.WebPluginFromContext(ctx)
					if polzaEngine(engine) {
						if !gotPlugin || plugin.Engine != engine || plugin.MaxResults == 0 || !plugin.Required {
							t.Error("did not force Polza's built-in search")
						}
						if available {
							return provider.GenerateResult{Text: "Found", WebSearches: 1, Citations: []provider.WebResult{{URL: "https://example.com/report"}}}, nil
						}
						return provider.GenerateResult{Text: "Unsearched answer"}, nil
					}
					if gotPlugin || len(search.Requests) != 1 || !strings.Contains(fmt.Sprint(messages), "The value is 123") {
						t.Error("Perplexity evidence was missing before model generation")
					}
					if len(search.Requests) == 1 && !strings.Contains(search.Requests[0].Messages[0].Content, r.req.Quote) {
						t.Error("search discarded the selected quote")
					}
					return provider.GenerateResult{Text: "Found"}, nil
				}
				answer, err := r.s.answer(context.Background(), r.req, r.prepared, r.model, nil, generate, nil)
				if available && (err != nil || answer.Text != "Found" || len(answer.Activity) != 1 || len(answer.Activity[0].Results) == 0) {
					t.Fatalf("lost searched answer or activity: %+v %v", answer, err)
				}
				if !available && (err == nil || answer.Text != "" || len(answer.Activity) != 1 || answer.Activity[0].Error == "") {
					t.Fatalf("accepted an unsearched answer: %+v %v", answer, err)
				}
				if sonarEngine(engine) && (len(search.Requests) != 1 || search.Requests[0].APIModelID != "perplexity/"+engine) {
					t.Fatal("wrong Sonar route", search.Requests)
				}
				if polzaEngine(engine) && (calls != 1 || len(search.Requests) != 0) {
					t.Fatal("used the alternate search provider or retried an unsearched answer")
				}
				if sonarEngine(engine) && !available && calls != 0 {
					t.Fatal("generated an answer after a mandatory search failed")
				}
			})
		}
	}
}

func TestMissingEngineDoesNotPickAnother(t *testing.T) {
	s := &Server{}
	for _, id := range []string{"", "polza", "native", "sonar", "sonar-pro", "unsupported"} {
		req := chatRequest{SearchProvider: id, WebSearch: "auto"}
		if err := s.validateRequest(req); err == nil {
			t.Errorf("accepted missing or unavailable engine %q", id)
		}
	}
}

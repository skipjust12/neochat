package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"neochat/conversation"
)

func TestCloudWorkspaceLazyStream(t *testing.T) {
	bridge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var in map[string]any
		if req.Header.Get("Authorization") != "Bearer test" || json.NewDecoder(req.Body).Decode(&in) != nil || in["op"] != "run" || in["code"] != "print(42)" || in["timeout"] != float64(60000) {
			t.Error("wrong SDK request")
		}
		fmt.Fprintln(w, `{"phase":"allocating"}`)
		w.(http.Flusher).Flush()
		fmt.Fprintln(w, `{"phase":"running"}`)
		fmt.Fprintln(w, `{"phase":"done","result":{"output":"42","exitCode":0}}`)
	}))
	defer bridge.Close()
	vendor := &scriptedPolza{reply: func(body map[string]any) (int, []string) {
		names := strings.Join(toolNames(body), ",")
		data, _ := json.Marshal(body)
		switch len(toolMessages(body)) {
		case 0:
			if !strings.Contains(names, "open_workspace") || strings.Contains(string(data), "run_script") || strings.Contains(string(data), "Vercel Sandbox") {
				t.Error("eager tools or guide", names)
			}
			return 200, []string{toolCallChunk([3]string{"a", "open_workspace", "{}"}), usageChunk}
		case 1:
			if !strings.Contains(names, "run_script") || !strings.Contains(string(data), "Vercel Sandbox") || !strings.Contains(string(data), "guide marker") {
				t.Error("missing guide or tools", names)
			}
			return 200, []string{toolCallChunk([3]string{"b", "run_script", `{"about":"checking","language":"python","code":"print(42)"}`}), usageChunk}
		}
		return 200, []string{textChunk("42"), usageChunk}
	}}
	s := newWebServer(t, vendor)
	s.Cloud = &CloudTerminal{URL: bridge.URL, Secret: "test", Guide: "Vercel Sandbox"}
	s.WorkspaceGuide = "guide marker"
	events, err := collectStream(s, context.Background(), chatRequest{UserID: "u1", PlanID: "pro", Message: "run it", RequestedMode: "manual", ManualModelID: "gpt-6-luna", providerKey: "pza_test", WebSearch: "off"})
	if err != nil {
		t.Fatal(err)
	}
	var phases []string
	for _, e := range events["activity"] {
		for _, a := range e.(map[string]any)["activity"].([]conversation.ToolActivity) {
			if a.Pending {
				phases = append(phases, a.Phase)
			}
		}
	}
	if !strings.Contains(strings.Join(phases, ","), "allocating,running") {
		t.Fatalf("phases %v", phases)
	}
	done := events["done"][0].(chatResponse)
	if len(done.Activity) != 1 || done.Activity[0].Output != "42" {
		t.Fatalf("activity %+v", done.Activity)
	}
}

func TestCloudFileNeverReadsHost(t *testing.T) {
	bridge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		fmt.Fprintln(w, `{"phase":"done","data":"cmVtb3Rl"}`)
	}))
	defer bridge.Close()
	r := webRun{s: &Server{Cloud: &CloudTerminal{URL: bridge.URL}}, req: chatRequest{UserID: "x"}, prepared: preparedRequest{conversationID: "chat1"}}
	r.resolveTarget()
	data, _, err := r.readImageFile(context.Background(), "/etc/hosts")
	if err != nil || string(data) != "remote" {
		t.Fatal("read outside sandbox")
	}
	name := r.cloudName()
	if name != r.sandboxName {
		t.Error("not stable")
	}
	r.req.UserID = "other"
	if r.cloudName() == name {
		t.Error("not scoped")
	}
	r.req.Incognito = true
	if r.cloudName() == r.cloudName() {
		t.Error("reused private workspace")
	}
}

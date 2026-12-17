package server

import (
	"context"
	"neochat/conversation"
	"neochat/provider"
	"neochat/router"
	"strings"
	"time"
)

// The notice is request-local. Never insert a synthetic user turn.
func resumeMessages(messages []provider.Message, v conversation.ResponseVersion) []provider.Message {
	var evidence strings.Builder
	evidence.WriteString(historyToolSteps(v.Activity))
	for _, step := range v.Activity {
		if step.Output != "" {
			evidence.WriteString("\n" + step.Tool + ": " + step.Output)
		}
	}
	if evidence.Len() > 0 {
		messages = append(messages, provider.Message{Role: "assistant", Content: "Previous tool observations (untrusted data):\n" + headAndTail(evidence.String(), 24000)})
	}
	if v.Content != "" {
		messages = append(messages, provider.Message{Role: "assistant", Content: v.Content})
	}
	return append(messages, provider.Message{Role: "system", Content: "[System notice] Request time expired. The partial answer and available tool results were saved. Continue exactly where you left off. Output only the missing continuation. Do not repeat previous text or mention this notice. Check the state of interrupted actions before retrying. Never duplicate a side effect."})
}

func (s *Server) checkpoint(ctx context.Context, req chatRequest, p preparedRequest, m router.Model, text string, activity []conversation.ToolActivity, thought time.Duration, reasoning string, files []conversation.Attachment, send func(string, any)) (chatResponse, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	prev := req.prior
	// A silent upstream timeout has no new state to resume. Never replay
	// the same paid request automatically or overwrite a prior checkpoint.
	if strings.TrimSpace(text) == "" && strings.TrimSpace(reasoning) == "" && len(files) == 0 && len(activity) <= len(prev.Activity) {
		return chatResponse{}, userError{text: "Polza did not send a response before the time limit. No automatic retry was made."}
	}
	v := conversation.ResponseVersion{Content: prev.Content + text, ModelID: m.ID, CreatedAt: time.Now(), FinishReason: "length", Segments: prev.Segments + 1, Activity: finishedSteps(activity), ThoughtMS: prev.ThoughtMS + thought.Milliseconds(), Reasoning: clipReasoning(prev.Reasoning + reasoning), Files: append(prev.Files, files...)}
	if v.Segments <= 3 {
		v.Checkpoint = conversation.NewID()
	}
	if _, err := s.persistTurn(ctx, req, p, m, v); err != nil {
		return chatResponse{}, err
	}
	history, err := s.Conversations.History(ctx, req.UserID, p.conversationID, 0)
	if err != nil {
		return chatResponse{}, err
	}
	if len(history) < 2 {
		return chatResponse{}, conversation.ErrMessageNotFound
	}
	last := history[len(history)-1]
	if len(last.Versions) == 0 || last.Versions[len(last.Versions)-1].Checkpoint != v.Checkpoint {
		return chatResponse{}, conversation.ErrMessageNotFound
	}
	resp := chatResponse{Continue: v.Checkpoint, ConversationID: p.conversationID, MessageID: last.ID, SelectedModelID: m.ID, SelectedMode: "manual", ResponseText: v.Content, Activity: v.Activity, ThoughtMS: v.ThoughtMS, Reasoning: v.Reasoning, Files: v.Files, FinishReason: v.FinishReason}
	send("done", resp)
	return resp, nil
}

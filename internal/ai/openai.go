package ai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
)

// OpenAI's Chat Completions API, which OpenRouter and local servers speak too.
type chatCompletions struct{}

type chatRequest struct {
	Model           string               `json:"model"`
	Messages        []chatMessage        `json:"messages"`
	Tools           []chatTool           `json:"tools,omitempty"`
	ToolChoice      string               `json:"tool_choice,omitempty"`
	Temperature     float64              `json:"temperature"`
	Stream          bool                 `json:"stream,omitempty"`
	ReasoningEffort string               `json:"reasoning_effort,omitempty"`
	Reasoning       *openRouterReasoning `json:"reasoning,omitempty"`
}

type chatMessage struct {
	Role       string         `json:"role"`
	Content    any            `json:"content"`
	ToolCalls  []chatToolCall `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
}

type chatTextPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type chatImagePart struct {
	Type     string `json:"type"`
	ImageURL struct {
		URL string `json:"url"`
	} `json:"image_url"`
}

type chatTool struct {
	Type     string       `json:"type"`
	Function chatFunction `json:"function"`
}

type chatFunction struct {
	Name        string         `json:"name,omitempty"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
	Arguments   string         `json:"arguments,omitempty"`
}

type chatToolCall struct {
	// Index is set only in a streamed reply.
	Index    *int         `json:"index,omitempty"`
	ID       string       `json:"id,omitempty"`
	Type     string       `json:"type,omitempty"`
	Function chatFunction `json:"function"`
}

// OpenRouter normalises reasoning across its models and refuses the OpenAI field beside it.
type openRouterReasoning struct {
	Effort  string `json:"effort"`
	Exclude bool   `json:"exclude"`
}

type chatReply struct {
	Choices []struct {
		Message      chatMessage `json:"message"`
		Delta        chatMessage `json:"delta"`
		FinishReason string      `json:"finish_reason"`
	} `json:"choices"`
	Error *replyError `json:"error"`
}

func (chatCompletions) request(ctx context.Context, target endpoint, prompt Prompt, stream, lowReasoning bool) (*http.Request, error) {
	body := chatRequest{
		Model:       target.model,
		Messages:    append([]chatMessage{{Role: "system", Content: prompt.system()}}, prompt.conversation("assistant")...),
		Temperature: target.temperature,
		Stream:      stream,
	}
	for _, tool := range prompt.Tools {
		body.Tools = append(body.Tools, chatTool{Type: "function", Function: chatFunction{
			Name: tool.Name, Description: tool.Description, Parameters: tool.Parameters,
		}})
	}
	if prompt.NoMoreCalls && len(body.Tools) > 0 {
		body.ToolChoice = "none"
	}
	for _, step := range prompt.Steps {
		calls := make([]chatToolCall, len(step.Calls))
		for i, call := range step.Calls {
			calls[i] = chatToolCall{ID: call.ID, Type: "function", Function: chatFunction{
				Name: call.Name, Arguments: string(call.arguments()),
			}}
		}
		body.Messages = append(body.Messages, chatMessage{Role: "assistant", ToolCalls: calls})
		var screenshotMessages []chatMessage
		for i, result := range step.Results {
			body.Messages = append(body.Messages, chatMessage{Role: "tool", ToolCallID: step.Calls[i].ID, Content: result})
			if image := step.imageForResult(i); len(image) > 0 {
				screenshotMessages = append(screenshotMessages, chatMessage{
					Role: "user",
					Content: []any{
						chatTextPart{Type: "text", Text: "Screenshot returned by the tool. Inspect it to answer the question."},
						chatImage(image),
					},
				})
			}
		}
		body.Messages = append(body.Messages, screenshotMessages...)
	}
	// "low" rather than "none": the widest range of models accept it, and some cannot stop reasoning.
	if lowReasoning {
		if isOpenRouter(target.baseURL) {
			body.Reasoning = &openRouterReasoning{Effort: "low", Exclude: true}
		} else {
			body.ReasoningEffort = "low"
		}
	}

	headers := map[string]string{}
	// A local server takes no key, and some reject an empty bearer.
	if target.apiKey != "" {
		headers["Authorization"] = "Bearer " + target.apiKey
	}
	return newJSONRequest(ctx, target.baseURL+"/chat/completions", body, headers)
}

func chatImage(image []byte) chatImagePart {
	part := chatImagePart{Type: "image_url"}
	part.ImageURL.URL = "data:image/png;base64," + base64.StdEncoding.EncodeToString(image)
	return part
}

func (chatCompletions) decode(body []byte, reply *turn) error {
	var whole chatReply
	if err := json.Unmarshal(body, &whole); err != nil {
		return err
	}
	if err := whole.Error.err(); err != nil {
		return err
	}
	if len(whole.Choices) == 0 {
		return errNoReply
	}
	choice := whole.Choices[0]
	if err := chatStop(choice.FinishReason); err != nil {
		return err
	}
	if text, ok := choice.Message.Content.(string); ok {
		reply.write(text)
	}
	for i, piece := range choice.Message.ToolCalls {
		chatPiece(reply.call(i), piece)
	}
	if reply.empty() {
		return errNoReply
	}
	return nil
}

func (chatCompletions) event(data []byte, reply *turn) (bool, error) {
	if string(data) == "[DONE]" {
		return true, nil
	}
	var chunk chatReply
	if err := json.Unmarshal(data, &chunk); err != nil {
		return false, err
	}
	if err := chunk.Error.err(); err != nil {
		return false, err
	}
	if len(chunk.Choices) == 0 {
		return false, nil
	}
	choice := chunk.Choices[0]
	if text, ok := choice.Delta.Content.(string); ok {
		reply.write(text)
	}
	for _, piece := range choice.Delta.ToolCalls {
		chatPiece(reply.call(chatCallIndex(piece, reply)), piece)
	}
	// Some servers close the stream after the finish reason, without [DONE].
	reply.ended = reply.ended || choice.FinishReason != ""
	return false, chatStop(choice.FinishReason)
}

func chatPiece(call *ToolCall, piece chatToolCall) {
	if piece.ID != "" {
		call.ID = piece.ID
	}
	if piece.Function.Name != "" {
		call.Name = piece.Function.Name
	}
	call.Arguments = append(call.Arguments, piece.Function.Arguments...)
}

func chatStop(reason string) error {
	switch reason {
	case "length":
		return errLengthLimit
	case "content_filter":
		return errFiltered
	}
	return nil
}

// Without an index, a new ID starts a new call and a piece with no ID continues the last.
func chatCallIndex(piece chatToolCall, reply *turn) int {
	if piece.Index != nil {
		return *piece.Index
	}
	last := len(reply.calls) - 1
	if last < 0 || (piece.ID != "" && piece.ID != reply.calls[last].ID) {
		return len(reply.calls)
	}
	return last
}

func isOpenRouter(baseURL string) bool {
	return strings.Contains(strings.ToLower(baseURL), "openrouter.ai")
}

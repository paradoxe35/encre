package ai

import (
	"context"
	"encoding/json"
	"io"
	"testing"
)

func TestProtocolsAttachScreenshotToTheFollowUpAfterItsToolCall(t *testing.T) {
	prompt := Prompt{
		History: []Turn{{Question: "Earlier?", Answer: "Yes."}},
		Text:    "What is on screen?",
		Tools:   []Tool{{Name: "take_screenshot"}},
		Steps: []Step{{
			Calls:   []ToolCall{{ID: "shot-1", Name: "take_screenshot"}},
			Results: []string{"Screenshot captured. Inspect the attached image."},
			Images:  [][]byte{{1, 2, 3}},
		}},
	}
	target := endpoint{baseURL: "http://example.test", model: "m"}

	t.Run("openai", func(t *testing.T) {
		request, err := (chatCompletions{}).request(context.Background(), target, prompt, false, false)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(request.Body)
		var got struct {
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatal(err)
		}
		if len(got.Messages) != 7 {
			t.Fatalf("sent %d messages, want screenshot after tool result", len(got.Messages))
		}
		if string(got.Messages[3].Content) != `"What is on screen?"` ||
			string(got.Messages[5].Content) != `"Screenshot captured. Inspect the attached image."` {
			t.Fatalf("question or tool result changed: %+v", got.Messages)
		}
		var parts []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			ImageURL struct {
				URL string `json:"url"`
			} `json:"image_url"`
		}
		if err := json.Unmarshal(got.Messages[6].Content, &parts); err != nil {
			t.Fatal(err)
		}
		if len(parts) != 2 || parts[0].Text == "" || parts[1].ImageURL.URL != "data:image/png;base64,AQID" {
			t.Fatalf("follow-up image parts = %+v", parts)
		}
		if string(got.Messages[1].Content) != `"Earlier?"` || string(got.Messages[3].Content) != `"What is on screen?"` {
			t.Fatal("screenshot was included before the tool call")
		}
	})

	t.Run("anthropic", func(t *testing.T) {
		request, err := (messages{}).request(context.Background(), target, prompt, false, false)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(request.Body)
		var got struct {
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatal(err)
		}
		if len(got.Messages) != 5 {
			t.Fatalf("sent %d messages, want image attached to the tool result", len(got.Messages))
		}
		var results []struct {
			Type    string          `json:"type"`
			Content json.RawMessage `json:"content"`
		}
		if err := json.Unmarshal(got.Messages[4].Content, &results); err != nil {
			t.Fatal(err)
		}
		var blocks []struct {
			Type   string `json:"type"`
			Text   string `json:"text"`
			Source struct {
				Type      string `json:"type"`
				MediaType string `json:"media_type"`
				Data      string `json:"data"`
			} `json:"source"`
		}
		if len(results) != 1 || results[0].Type != "tool_result" {
			t.Fatalf("tool result blocks = %+v", results)
		}
		if err := json.Unmarshal(results[0].Content, &blocks); err != nil {
			t.Fatal(err)
		}
		if len(blocks) != 2 || blocks[0].Text == "" ||
			blocks[1].Type != "image" || blocks[1].Source.MediaType != "image/png" || blocks[1].Source.Data != "AQID" {
			t.Fatalf("follow-up image blocks = %+v", blocks)
		}
		if string(got.Messages[2].Content) != `"What is on screen?"` {
			t.Fatal("screenshot was included before the tool call")
		}
	})

	t.Run("gemini", func(t *testing.T) {
		request, err := (generateContent{}).request(context.Background(), target, prompt, false, false)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(request.Body)
		var got geminiRequest
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatal(err)
		}
		if len(got.Contents) != 5 {
			t.Fatalf("sent %d turns, want image attached to the tool result", len(got.Contents))
		}
		results := got.Contents[4].Parts
		if len(results) != 2 || results[0].FunctionResponse == nil ||
			results[1].InlineData == nil || results[1].InlineData.MIMEType != "image/png" ||
			results[1].InlineData.Data != "AQID" {
			t.Fatalf("follow-up image parts = %+v", results)
		}
		if len(got.Contents[2].Parts) != 1 || got.Contents[2].Parts[0].Text != "What is on screen?" {
			t.Fatal("screenshot was included before the tool call")
		}
	})
}

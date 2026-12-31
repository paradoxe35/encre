package ai

import (
	"context"
	"encoding/json"
	"io"
	"testing"
)

func TestProtocolsAttachScreenshotToTheCurrentAsk(t *testing.T) {
	prompt := Prompt{
		History: []Turn{{Question: "Earlier?", Answer: "Yes."}},
		Text:    "What is on screen?",
		Image:   []byte{1, 2, 3},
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
		var parts []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			ImageURL struct {
				URL string `json:"url"`
			} `json:"image_url"`
		}
		if err := json.Unmarshal(got.Messages[3].Content, &parts); err != nil {
			t.Fatal(err)
		}
		if len(parts) != 2 || parts[0].Text != prompt.Text || parts[1].ImageURL.URL != "data:image/png;base64,AQID" {
			t.Fatalf("last message parts = %+v", parts)
		}
		if string(got.Messages[1].Content) != `"Earlier?"` {
			t.Fatalf("history unexpectedly includes an image: %s", got.Messages[1].Content)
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
		var blocks []struct {
			Type   string `json:"type"`
			Text   string `json:"text"`
			Source struct {
				Type      string `json:"type"`
				MediaType string `json:"media_type"`
				Data      string `json:"data"`
			} `json:"source"`
		}
		if err := json.Unmarshal(got.Messages[2].Content, &blocks); err != nil {
			t.Fatal(err)
		}
		if len(blocks) != 2 || blocks[0].Text != prompt.Text ||
			blocks[1].Type != "image" || blocks[1].Source.MediaType != "image/png" || blocks[1].Source.Data != "AQID" {
			t.Fatalf("last message blocks = %+v", blocks)
		}
		if string(got.Messages[0].Content) != `"Earlier?"` {
			t.Fatalf("history unexpectedly includes an image: %s", got.Messages[0].Content)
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
		last := got.Contents[len(got.Contents)-1].Parts
		if len(last) != 2 || last[0].Text != prompt.Text || last[1].InlineData == nil ||
			last[1].InlineData.MIMEType != "image/png" || last[1].InlineData.Data != "AQID" {
			t.Fatalf("last message parts = %+v", last)
		}
		if len(got.Contents[0].Parts) != 1 || got.Contents[0].Parts[0].Text != "Earlier?" {
			t.Fatalf("history unexpectedly includes an image: %+v", got.Contents[0].Parts)
		}
	})
}

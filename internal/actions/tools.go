package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/paradoxe35/encre/internal/ai"
	"github.com/paradoxe35/encre/internal/ai/tools"
	"github.com/paradoxe35/encre/internal/config"
	"github.com/paradoxe35/encre/internal/prompt"
)

const maxLookupRounds = 6

func askTools(ask config.OperationConfig) []tools.Tool {
	if !ask.Tools {
		return nil
	}
	return tools.Set()
}

func screenshotTool(capture func() ([]byte, error)) tools.Tool {
	return tools.Tool{
		Tool: ai.Tool{
			Name:        "take_screenshot",
			Description: "Capture the active display when the answer depends on what is currently visible. On Wayland, the primary display is captured because the active display cannot be identified. The screenshot will be attached to the next request for visual inspection. Do not capture it for unrelated questions.",
			Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
		},
		Status: func(json.RawMessage) string { return "Taking a screenshot" },
		RunImage: func(ctx context.Context, _ json.RawMessage) (string, []byte, error) {
			if err := ctx.Err(); err != nil {
				return "", nil, err
			}
			if capture == nil {
				return "", nil, errors.New("screenshot capture is unavailable")
			}
			image, err := capture()
			if err != nil {
				return "", nil, err
			}
			return "Screenshot captured. Inspect the attached image.", image, nil
		},
	}
}

var systemNames = map[string]string{"darwin": "macOS", "linux": "Linux", "windows": "Windows"}

// askContext is what the model cannot know: when and where the question is asked from.
func askContext(now time.Time) string {
	system := systemNames[runtime.GOOS]
	if system == "" {
		system = runtime.GOOS
	}
	return fmt.Sprintf("Context:\n- Local date and time: %s\n- Operating system: %s",
		now.Format("Monday, 2 January 2006, 15:04 (MST, UTC-07:00)"), system)
}

var errKeptLookingUp = errors.New("the model kept looking things up instead of answering - ask again, or turn off its tools")

// keepAlive marks progress: lookups take time without the model writing anything.
func converse(ctx context.Context, model ai.ToolUser, ask ai.Prompt, toolset []tools.Tool, onText, onStatus func(string), keepAlive func()) (string, error) {
	byName := make(map[string]tools.Tool, len(toolset))
	for _, tool := range toolset {
		ask.Tools = append(ask.Tools, tool.Tool)
		byName[tool.Name] = tool
	}
	ask.ToolUse = prompt.AskTools

	for round := 1; ; round++ {
		ask.NoMoreCalls = round > maxLookupRounds
		reply, err := model.Turn(ctx, ask, onText)
		switch {
		case err != nil, len(reply.Calls) == 0:
			return reply.Text, err
		case ask.NoMoreCalls && reply.Text != "":
			return reply.Text, nil
		case ask.NoMoreCalls:
			return "", errKeptLookingUp
		}

		keepAlive()
		results, images := lookUp(ctx, byName, reply.Calls, onStatus)
		keepAlive()
		ask.Steps = append(ask.Steps, ai.Step{Calls: reply.Calls, Results: results, Images: images})
	}
}

// A failed or unknown call answers with why, so the model can carry on without it.
func lookUp(ctx context.Context, byName map[string]tools.Tool, calls []ai.ToolCall, onStatus func(string)) ([]string, [][]byte) {
	statuses := make([]string, 0, len(calls))
	for _, call := range calls {
		if tool, ok := byName[call.Name]; ok {
			statuses = append(statuses, tool.Status(call.Arguments))
		}
	}
	onStatus(strings.Join(statuses, "\n"))

	results := make([]string, len(calls))
	images := make([][]byte, len(calls))
	var wg sync.WaitGroup
	for i, call := range calls {
		wg.Go(func() {
			tool, ok := byName[call.Name]
			if !ok {
				results[i] = "There is no tool called " + call.Name + "."
				return
			}
			var result string
			var image []byte
			var err error
			switch {
			case tool.RunImage != nil:
				result, image, err = tool.RunImage(ctx, call.Arguments)
			case tool.Run != nil:
				result, err = tool.Run(ctx, call.Arguments)
			default:
				err = errors.New("the tool has no implementation")
			}
			if err != nil {
				result = "The lookup failed: " + err.Error()
				image = nil
			}
			results[i] = result
			images[i] = image
		})
	}
	wg.Wait()
	return results, images
}

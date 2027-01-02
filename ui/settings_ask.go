package ui

import (
	"fmt"
	"runtime"
	"strconv"

	"fyne.io/fyne/v2/widget"
	"github.com/paradoxe35/encre/internal/config"
)

type askEditor struct {
	memory     *widget.Entry
	tools      *widget.Check
	screenshot *widget.Check
}

func (w *MainWindow) newAskEditor(ask config.OperationConfig) *askEditor {
	editor := &askEditor{
		memory:     w.dirtyEntry(),
		tools:      w.dirtyCheck("Let Ask look things up", ask.Tools),
		screenshot: w.dirtyCheck("Let Ask request a screenshot", ask.Screenshot),
	}
	editor.memory.SetText(strconv.Itoa(ask.Remembered() + 1))
	editor.memory.Validator = validateMemory
	return editor
}

func (a *askEditor) items(w *MainWindow) []*widget.FormItem {
	screenshotHint := "Capture the active display on request."
	if runtime.GOOS == "darwin" {
		screenshotHint += "; requires screen-recording permission"
	} else if runtime.GOOS == "linux" {
		screenshotHint += "; on Wayland, captures the primary display"
	}
	return []*widget.FormItem{
		{Text: "Remembered messages", Widget: a.memory, HintText: "1: the question only; 2: plus the last exchange"},
		{Text: "Tools", Widget: a.tools, HintText: "Web search, pages, Wikipedia, weather; no API key"},
		{Text: "Screenshot", Widget: a.screenshot, HintText: screenshotHint},
		widget.NewFormItem("Card style", w.answerCardStyleSelect()),
		widget.NewFormItem("Answer text size", w.answerTextSizeSelect()),
	}
}

func (a *askEditor) apply(ask *config.OperationConfig) error {
	if err := validateMemory(a.memory.Text); err != nil {
		return fmt.Errorf("remembered messages %w", err)
	}
	ask.Memory, _ = strconv.Atoi(a.memory.Text)
	ask.Tools = a.tools.Checked
	ask.Screenshot = a.screenshot.Checked
	return nil
}

func validateMemory(value string) error { return validateNumber(value, 1, config.MaxMemory) }

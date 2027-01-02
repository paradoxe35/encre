package ui

import (
	"errors"
	"fmt"
	"strconv"

	"fyne.io/fyne/v2"
	"github.com/paradoxe35/encre/internal/config"
	"github.com/paradoxe35/encre/internal/logger"
	"github.com/paradoxe35/encre/internal/permissions"
)

// The status bar ellipsises what it cannot fit; its detail dialog reads the same text, so this only
// stops a runaway message, and leaves the reason in it.
const statusErrorLimit = 300

// encryptAPIKey is swapped in tests to make encryption fail.
var encryptAPIKey = config.EncryptAPIKey
var requestScreenCaptureAccess = permissions.RequestScreenCaptureAccess

type providerDraft struct {
	name       string
	settings   config.ProviderSettings
	unreadable bool
}

// Everything that can fail is checked before anything is applied: a half-applied config would be written by the next unrelated Save.
func (w *MainWindow) saveSettings() {
	provider, err := w.providerDraft()
	if err != nil {
		w.reportSaveError("Error", err)
		return
	}
	leftProviders, err := w.leftProviderDrafts()
	if err != nil {
		w.reportSaveError("Error", err)
		return
	}
	operations, err := w.operationDrafts()
	if err != nil {
		w.reportSaveError("Error", err)
		return
	}
	requestScreenshotAccess := !w.config.Operation(config.OpAsk).Screenshot && operations[config.OpAsk].Screenshot
	speechKey, err := w.speechKeyDraft()
	if err != nil {
		w.reportSaveError("Error", fmt.Errorf("speech API key: %w", err))
		return
	}

	for _, left := range leftProviders {
		w.config.SetProviderSettings(left.name, left.settings)
	}
	clear(w.providerForms)
	w.applyProvider(provider)
	w.applyActions(operations)

	w.config.SetTranslation(config.TranslateConfig{
		PrimaryLanguage:   w.primaryLanguage.Code(),
		SecondaryLanguage: w.secondaryLanguage.Code(),
	})
	w.config.SetProviderMentionsEnabled(w.mentionsCheck.Checked)
	w.config.SetAnswerCardSettings(w.answerCardSettings())
	w.applySpeechSettings(speechKey)

	startMinimized, _ := w.startMinimizedBinding.Get()
	startOnLogin, _ := w.startOnLoginBinding.Get()
	voiceIndicator, _ := w.voiceIndicator.Get()
	textIndicator, _ := w.textIndicator.Get()
	themeSetting, _ := w.themeBinding.Get()

	w.applyTheme(themeSetting)
	w.applyAutoStartSetting(startOnLogin)
	// The saved setting follows what the system actually did, not what was asked.
	actualStartOnLogin := systemAutoStart().IsEnabled()

	w.config.SetAppearanceSettings(config.AppearanceConfig{
		Theme:          themeSetting,
		StartMinimized: startMinimized,
		StartOnLogin:   actualStartOnLogin,
		Indicators:     &config.IndicatorsConfig{Voice: voiceIndicator, Text: textIndicator},
	})

	pasteShortcut, _ := w.pasteShortcutBinding.Get()
	w.config.SetPasteShortcut(config.PasteShortcut(pasteShortcut))

	if err := w.config.Save(); err != nil {
		w.reportSaveError("Error saving settings", err)
		return
	}

	screenCaptureGranted := true
	if requestScreenshotAccess {
		screenCaptureGranted = requestScreenCaptureAccess()
	}

	savedStatus := "Settings saved"
	if actualStartOnLogin != startOnLogin {
		w.startOnLoginBinding.Set(actualStartOnLogin)
		savedStatus = startOnLoginFailure(startOnLogin)
		// The binding tells markDirty through Fyne's queue, after this returns.
		fyne.Do(w.markClean)
	}
	if !screenCaptureGranted {
		savedStatus += ", but screen-recording access is not granted"
	}
	w.statusBinding.Set(savedStatus)
	w.markClean()
	logger.Info("Settings saved")
}

func startOnLoginFailure(wanted bool) string {
	if wanted {
		return "Settings saved, but Start on login could not be turned on"
	}
	return "Settings saved, but Start on login could not be turned off"
}

func (w *MainWindow) applyProviderSettings() error {
	draft, err := w.providerDraft()
	if err != nil {
		return err
	}
	w.applyProvider(draft)
	return nil
}

func (w *MainWindow) providerDraft() (providerDraft, error) {
	provider, _ := w.providerBinding.Get()
	return w.draftFor(provider, w.shownProviderForm())
}

// The providers edited and then left for another, each saved as it was left.
func (w *MainWindow) leftProviderDrafts() ([]providerDraft, error) {
	var drafts []providerDraft
	for name, form := range w.providerForms {
		draft, err := w.draftFor(name, form)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		drafts = append(drafts, draft)
	}
	return drafts, nil
}

func (w *MainWindow) draftFor(provider string, form providerForm) (providerDraft, error) {
	apiKey, model, baseURL, lowReasoning := form.apiKey, form.model, form.baseURL, form.lowReasoning

	isCustom := w.config.IsCustomProvider(provider)
	if isCustom && baseURL == "" {
		return providerDraft{}, errors.New("base URL is required for custom providers")
	}

	// The form owns the model, reasoning, API key and, for custom providers, the base URL; the rest is kept as saved.
	settings := w.config.GetProviderSettings(provider)
	settings.Model = model
	settings.LowReasoning = lowReasoning
	if isCustom {
		settings.BaseURL = baseURL
	}

	// An empty field over a key this computer cannot read keeps that key for the computer that can.
	unreadable := form.unreadable && apiKey == ""
	if !unreadable {
		encryptedKey, err := encryptAPIKey(apiKey)
		if err != nil {
			return providerDraft{}, err
		}
		settings.APIKey = encryptedKey
	}
	return providerDraft{name: provider, settings: settings, unreadable: unreadable}, nil
}

func (w *MainWindow) applyProvider(draft providerDraft) {
	w.config.SetProviderSettings(draft.name, draft.settings)
	w.setAPIKeyUnreadable(draft.unreadable)
	w.config.SetCurrentProvider(draft.name)
	w.refreshOperationProviderOptions()
}

func (w *MainWindow) applyActionSettings() error {
	operations, err := w.operationDrafts()
	if err != nil {
		return err
	}
	w.applyActions(operations)
	return nil
}

func (w *MainWindow) operationDrafts() (map[config.Operation]config.OperationConfig, error) {
	operations := make(map[config.Operation]config.OperationConfig, len(w.operationEditors))
	for op, editor := range w.operationEditors {
		limit, err := strconv.Atoi(editor.limit.Text)
		if err != nil || validateCharacterLimit(editor.limit.Text) != nil {
			return nil, fmt.Errorf("%s: character limit must be between 1 and 100000", op.Label())
		}

		operation := config.OperationConfig{
			SystemPrompt:   editor.prompt.Text,
			CharacterLimit: limit,
			TimeoutSeconds: int(editor.timeout.Value),
			ProviderID:     providerID(editor.provider.Selected),
		}
		if editor.ask != nil {
			if err := editor.ask.apply(&operation); err != nil {
				return nil, fmt.Errorf("%s: %w", op.Label(), err)
			}
		}
		operations[op] = operation
	}
	return operations, nil
}

func (w *MainWindow) applyActions(operations map[config.Operation]config.OperationConfig) {
	for _, kind := range config.ActionOrder {
		action := w.config.Action(kind)

		if binding, ok := w.hotkeyBindings[kind]; ok {
			hotkey, _ := binding.Get()
			action.Hotkey = hotkey
		}
		if enable, ok := w.enables[kind]; ok {
			action.Enabled = enable.Checked
		}

		w.config.SetAction(kind, action)
	}

	for op, operation := range operations {
		// applyProvider may have reset a choice whose provider is no longer configured.
		if editor, ok := w.operationEditors[op]; ok {
			operation.ProviderID = providerID(editor.provider.Selected)
		}
		w.config.SetOperation(op, operation)
	}
}

func (w *MainWindow) reportSaveError(prefix string, err error) {
	w.statusBinding.Set(prefix + ": " + truncateRunes(err.Error(), statusErrorLimit))
	logger.Error(prefix, "error", err)
}

// truncateRunes keeps at most limit characters, ending in "..." when it cuts.
func truncateRunes(message string, limit int) string {
	runes := []rune(message)
	if len(runes) <= limit {
		return message
	}
	return string(runes[:limit-3]) + "..."
}

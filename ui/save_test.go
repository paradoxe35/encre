package ui

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/data/binding"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
	"github.com/paradoxe35/encre/internal/config"
	"github.com/paradoxe35/encre/internal/testhome"
	"github.com/paradoxe35/encre/internal/utils"
)

// Without its BaseURL, GetConfiguredProviderNames drops the provider and resets any override.
func TestSaveSettingsPreservesBuiltInBaseURLAndOperationOverride(t *testing.T) {
	testhome.Use(t)
	utils.EnsureAppHomeDir()

	cfg := config.Default()
	if err := cfg.SetAPIKey(config.BuiltInOpenAI, "sk-test"); err != nil {
		t.Fatalf("SetAPIKey: %v", err)
	}

	wantBaseURL := cfg.GetProviderSettings(config.BuiltInOpenAI).BaseURL
	if wantBaseURL == "" {
		t.Fatal("test setup: openai must ship with a BaseURL")
	}

	cfg.SetOperation(config.OpTranslate, config.OperationConfig{
		SystemPrompt:   "custom prompt",
		CharacterLimit: 500,
		TimeoutSeconds: 30,
		ProviderID:     config.BuiltInOpenAI,
	})

	w := &MainWindow{config: cfg}
	w.providerBinding = binding.NewString()
	w.providerBinding.Set(config.BuiltInOpenAI)
	w.apiKeyBinding = binding.NewString()
	w.apiKeyBinding.Set("sk-test")
	w.modelBinding = binding.NewString()
	w.modelBinding.Set(cfg.GetProviderSettings(config.BuiltInOpenAI).Model)
	w.baseURLBinding = binding.NewString() // built-ins leave this blank; see loadProviderSettings
	w.lowReasoningBinding = binding.NewBool()

	editor := &operationEditor{
		prompt:   widget.NewMultiLineEntry(),
		limit:    widget.NewEntry(),
		timeout:  widget.NewSlider(5, 300),
		provider: widget.NewSelect(w.providerOptions(), nil),
	}
	editor.limit.SetText("500")
	editor.timeout.SetValue(30)
	editor.provider.SetSelected(providerLabel(config.BuiltInOpenAI))
	w.operationEditors = map[config.Operation]*operationEditor{config.OpTranslate: editor}

	// Same order as saveSettings.
	if err := w.applyProviderSettings(); err != nil {
		t.Fatalf("applyProviderSettings: %v", err)
	}
	if err := w.applyActionSettings(); err != nil {
		t.Fatalf("applyActionSettings: %v", err)
	}

	if got := cfg.GetProviderSettings(config.BuiltInOpenAI).BaseURL; got != wantBaseURL {
		t.Errorf("openai BaseURL = %q, want %q (save wiped it)", got, wantBaseURL)
	}
	if got := cfg.Operation(config.OpTranslate).ProviderID; got != config.BuiltInOpenAI {
		t.Errorf("translate override = %q, want %q (save silently reset it to Default)", got, config.BuiltInOpenAI)
	}
}

// Publishing early would re-register shortcuts from a config that still says this one is off.
func TestSaveDoesNotPublishBeforeActionsAreApplied(t *testing.T) {
	testhome.Use(t)
	utils.EnsureAppHomeDir()

	cfg := config.Default()
	if cfg.Action(config.ActionTranslateSelection).Enabled {
		t.Fatal("test setup: translate must start disabled")
	}

	w := &MainWindow{config: cfg}
	w.providerBinding = binding.NewString()
	w.providerBinding.Set(config.BuiltInOpenAI)
	w.apiKeyBinding = binding.NewString()
	w.apiKeyBinding.Set("sk-test")
	w.modelBinding = binding.NewString()
	w.modelBinding.Set(cfg.GetProviderSettings(config.BuiltInOpenAI).Model)
	w.baseURLBinding = binding.NewString()
	w.lowReasoningBinding = binding.NewBool()

	w.hotkeyBindings = make(map[config.ActionKind]binding.String, len(config.ActionOrder))
	w.enables = make(map[config.ActionKind]*widget.Check, len(config.ActionOrder))
	for _, kind := range config.ActionOrder {
		action := cfg.Action(kind)

		value := binding.NewString()
		value.Set(action.Hotkey)
		w.hotkeyBindings[kind] = value

		check := widget.NewCheck("", nil)
		check.SetChecked(action.Enabled)
		w.enables[kind] = check
	}

	// Listeners run on their own goroutines, so collect rather than count.
	published := make(chan bool, 8)
	config.RegisterListener(func(cfg *config.Config) {
		select {
		case published <- cfg.Action(config.ActionTranslateSelection).Enabled:
		default:
		}
	})

	w.enables[config.ActionTranslateSelection].SetChecked(true)

	if err := w.applyProviderSettings(); err != nil {
		t.Fatalf("applyProviderSettings: %v", err)
	}
	if err := w.applyActionSettings(); err != nil {
		t.Fatalf("applyActionSettings: %v", err)
	}
	if err := cfg.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	select {
	case enabled := <-published:
		if !enabled {
			t.Error("published while translate still read as disabled")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the save never published")
	}

	select {
	case <-published:
		t.Error("one save published twice; the first carries a half-applied config")
	case <-time.After(200 * time.Millisecond):
	}
}

func TestSavingAskKeepsItsSettingsAndRefusesBadOnes(t *testing.T) {
	testhome.Use(t)
	utils.EnsureAppHomeDir()

	cfg := config.Default()
	w := &MainWindow{config: cfg}
	editor := &operationEditor{
		prompt:   widget.NewMultiLineEntry(),
		limit:    widget.NewEntry(),
		timeout:  widget.NewSlider(5, 300),
		provider: widget.NewSelect(w.providerOptions(), nil),
		ask:      w.newAskEditor(config.OperationConfig{}),
	}
	editor.limit.SetText("1000")
	editor.timeout.SetValue(30)
	editor.provider.SetSelected(providerDefaultOption)
	w.operationEditors = map[config.Operation]*operationEditor{config.OpAsk: editor}

	editor.ask.memory.SetText("5")
	editor.ask.tools.SetChecked(true)
	editor.ask.screenshot.SetChecked(true)
	if err := w.applyActionSettings(); err != nil {
		t.Fatalf("saving: %v", err)
	}
	ask := cfg.Operation(config.OpAsk)
	if ask.Remembered() != 4 || !ask.Tools || !ask.Screenshot {
		t.Fatalf("saved %+v", ask)
	}

	editor.ask.memory.SetText("101")
	if err := w.applyActionSettings(); err == nil {
		t.Error("101 remembered messages were saved, past the maximum of 100")
	}
}

func TestSavingAskScreenshotRequestsScreenRecordingAccess(t *testing.T) {
	cfg := config.Default()
	w := newSettingsWindow(t, cfg)
	w.operationEditors[config.OpAsk].ask.screenshot.SetChecked(true)

	requests := 0
	previousRequest := requestScreenCaptureAccess
	requestScreenCaptureAccess = func() bool {
		requests++
		return false
	}
	t.Cleanup(func() { requestScreenCaptureAccess = previousRequest })

	w.saveSettings()

	if requests != 1 {
		t.Fatalf("screen recording permission requested %d times, want 1", requests)
	}
	if !cfg.Operation(config.OpAsk).Screenshot {
		t.Fatal("screenshot setting was not saved when permission was denied")
	}
	if !strings.Contains(status(w), "screen-recording access is not granted") {
		t.Fatalf("status = %q, want the missing screen-recording permission", status(w))
	}

	w.saveSettings()
	if requests != 1 {
		t.Fatalf("screen recording permission requested again on an unrelated save: %d", requests)
	}
}

func TestThinkingLessIsOnByDefaultAndSavedPerProvider(t *testing.T) {
	testhome.Use(t)
	utils.EnsureAppHomeDir()

	cfg := config.Default()
	w := &MainWindow{config: cfg}
	w.providerBinding = binding.NewString()
	w.apiKeyBinding = binding.NewString()
	w.modelBinding = binding.NewString()
	w.baseURLBinding = binding.NewString()
	w.lowReasoningBinding = binding.NewBool()
	thinksLess := func(provider string) bool {
		w.providerBinding.Set(provider)
		w.loadProviderSettings(provider)
		low, _ := w.lowReasoningBinding.Get()
		return low
	}

	if !thinksLess(config.BuiltInOpenAI) {
		t.Fatal("a provider should ask reasoning models to think less by default")
	}
	w.lowReasoningBinding.Set(false)
	if err := w.applyProviderSettings(); err != nil {
		t.Fatal(err)
	}

	if thinksLess(config.BuiltInOpenAI) {
		t.Error("unticking was not kept for the provider")
	}
	if !thinksLess(config.BuiltInGemini) {
		t.Error("unticking one provider changed another")
	}
}

// newSettingsWindow builds every tab saveSettings reads except System, whose overlay check needs a real display.
func newSettingsWindow(t *testing.T, cfg *config.Config) *MainWindow {
	t.Helper()
	testhome.Use(t)
	utils.EnsureAppHomeDir()

	a := withDefaultTheme(t)
	w := &MainWindow{Window: a.NewWindow("Encre"), app: a, config: cfg}
	t.Cleanup(w.Close)
	w.initializing = true
	w.initBindings()
	w.createProviderSection()
	w.createHotkeysSection()
	w.createActionsSection()
	w.createSpeechSection()
	w.initializing = false
	return w
}

func status(w *MainWindow) string {
	text, _ := w.statusBinding.Get()
	return text
}

func TestAFailedSaveLeavesTheLiveConfigAlone(t *testing.T) {
	cases := map[string]func(w *MainWindow){
		"character limit": func(w *MainWindow) { w.operationEditors[config.OpTranslate].limit.SetText("0") },
		"ask memory":      func(w *MainWindow) { w.operationEditors[config.OpAsk].ask.memory.SetText("101") },
	}
	for name, breakIt := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := config.Default()
			w := newSettingsWindow(t, cfg)
			provider := cfg.GetCurrentProvider()
			before := cfg.GetProviderSettings(provider)
			hotkey := cfg.Action(config.ActionOrder[0]).Hotkey
			prompt := cfg.Operation(config.OpRevise).SystemPrompt

			w.modelBinding.Set("another-model")
			w.apiKeyBinding.Set("sk-new")
			w.hotkeyBindings[config.ActionOrder[0]].Set("ctrl+alt+shift+f9")
			w.operationEditors[config.OpRevise].prompt.SetText("changed prompt")
			breakIt(w)

			w.saveSettings()

			if !strings.HasPrefix(status(w), "Error") {
				t.Fatalf("status = %q", status(w))
			}
			if got := cfg.GetProviderSettings(provider); got != before {
				t.Errorf("provider settings changed to %+v", got)
			}
			if got := cfg.Action(config.ActionOrder[0]).Hotkey; got != hotkey {
				t.Errorf("hotkey changed to %q", got)
			}
			if got := cfg.Operation(config.OpRevise).SystemPrompt; got != prompt {
				t.Errorf("revise prompt changed to %q", got)
			}
		})
	}
}

func TestACustomProviderWithoutABaseURLChangesNothing(t *testing.T) {
	cfg := config.Default()
	if err := cfg.AddCustomProvider("local", config.ProviderSettings{BaseURL: "http://localhost:11434/v1", Model: "llama", NoAPIKey: true}); err != nil {
		t.Fatal(err)
	}
	w := newSettingsWindow(t, cfg)
	current := cfg.GetCurrentProvider()
	w.providerBinding.Set("local")
	w.loadProviderSettings("local")
	w.baseURLBinding.Set("")
	w.modelBinding.Set("other")

	w.saveSettings()

	if !strings.HasPrefix(status(w), "Error") || cfg.GetCurrentProvider() != current || cfg.GetProviderSettings("local").Model != "llama" {
		t.Fatalf("status %q, current %q, model %q", status(w), cfg.GetCurrentProvider(), cfg.GetProviderSettings("local").Model)
	}
}

// refuseStartOnLogin makes the login item refuse to be turned on, as a system may.
func refuseStartOnLogin(t *testing.T) {
	t.Helper()
	loginItem.refuse = true
	t.Cleanup(func() { *loginItem = fakeLoginItem{} })
}

// queuedDriver runs fyne.Do later, as the running app does on its own thread; the test driver runs it at once.
// Timers queue work from their own goroutines, so the queue is locked.
type queuedDriver struct {
	fyne.Driver
	mu    sync.Mutex
	queue []func()
}

func (d *queuedDriver) DoFromGoroutine(run func(), _ bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.queue = append(d.queue, run)
}

func (d *queuedDriver) drain() {
	for {
		d.mu.Lock()
		if len(d.queue) == 0 {
			d.mu.Unlock()
			return
		}
		run := d.queue[0]
		d.queue = d.queue[1:]
		d.mu.Unlock()
		run()
	}
}

type queuedApp struct {
	fyne.App
	driver *queuedDriver
}

func (a queuedApp) Driver() fyne.Driver { return a.driver }

func queueFyneDo(t *testing.T, a fyne.App) *queuedDriver {
	t.Helper()
	driver := &queuedDriver{Driver: a.Driver()}
	fyne.SetCurrentApp(queuedApp{App: a, driver: driver})
	t.Cleanup(func() { fyne.SetCurrentApp(a) })
	return driver
}

func TestASaveLeavesNothingUnsavedOnceTheQueueRuns(t *testing.T) {
	for name, refuse := range map[string]bool{"start on login refused": true, "ordinary": false} {
		t.Run(name, func(t *testing.T) {
			w := newSettingsWindow(t, config.Default())
			if refuse {
				refuseStartOnLogin(t)
				w.startOnLoginBinding.Set(true)
			}
			w.markDirty()
			queue := queueFyneDo(t, w.app)

			w.saveSettings()
			queue.drain()

			if refuse && !strings.Contains(status(w), "Start on login") {
				t.Fatalf("status = %q", status(w))
			}
			if w.dirty {
				t.Fatal("the saved settings still show as unsaved")
			}
		})
	}
}

func TestStartOnLoginTheSystemRefusesIsShownAndNotSaved(t *testing.T) {
	cfg := config.Default()
	w := newSettingsWindow(t, cfg)
	refuseStartOnLogin(t)
	w.startOnLoginBinding.Set(true)

	w.saveSettings()

	if got := status(w); got == "Settings saved" || !strings.Contains(got, "Start on login") {
		t.Fatalf("status = %q", got)
	}
	if cfg.AppearanceSettings().StartOnLogin {
		t.Error("StartOnLogin was saved as on although the system refused it")
	}
	if on, _ := w.startOnLoginBinding.Get(); on {
		t.Error("the checkbox still claims Start on login is on")
	}
}

func TestASpeechKeyThatCannotBeEncryptedIsNotStoredInPlainText(t *testing.T) {
	cfg := config.Default()
	w := newSettingsWindow(t, cfg)
	w.speechRemoteKey.SetText("sk-speech")

	encrypt := encryptAPIKey
	encryptAPIKey = func(plain string) (string, error) {
		if plain == "sk-speech" {
			return "", errors.New("no entropy")
		}
		return encrypt(plain)
	}
	t.Cleanup(func() { encryptAPIKey = encrypt })

	w.saveSettings()

	if got := cfg.SpeechSettings().RemoteAPIKey; got == "sk-speech" {
		t.Fatal("the speech key was stored in plain text")
	}
	if !strings.HasPrefix(status(w), "Error") {
		t.Fatalf("status = %q", status(w))
	}
}

func TestShortenedErrorsKeepWholeCharacters(t *testing.T) {
	w := &MainWindow{statusBinding: binding.NewString()}
	w.reportSaveError("Error", errors.New(strings.Repeat("é", statusErrorLimit)))
	if got := status(w); !utf8.ValidString(got) {
		t.Errorf("status bar message %q is not valid UTF-8", got)
	}
	if got := shortMessage(strings.Repeat("ü", 400)); !utf8.ValidString(got) || utf8.RuneCountInString(got) != statusErrorLimit {
		t.Errorf("shortMessage = %q", got)
	}
}

func TestDeletingAProviderTakesItOutOfTheActions(t *testing.T) {
	cfg := config.Default()
	if err := cfg.AddCustomProvider("local", config.ProviderSettings{BaseURL: "http://localhost:11434/v1", Model: "llama", NoAPIKey: true}); err != nil {
		t.Fatal(err)
	}
	cfg.SetOperation(config.OpTranslate, config.OperationConfig{CharacterLimit: 500, TimeoutSeconds: 30, ProviderID: "local"})
	w := newSettingsWindow(t, cfg)
	editor := w.operationEditors[config.OpTranslate]
	if editor.provider.Selected != "local" {
		t.Fatalf("test setup: translate uses %q", editor.provider.Selected)
	}

	w.deleteProvider("local")

	if slices.Contains(editor.provider.Options, "local") || editor.provider.Selected != providerDefaultOption {
		t.Errorf("the Actions tab still offers %v with %q chosen", editor.provider.Options, editor.provider.Selected)
	}
	if got := cfg.Operation(config.OpTranslate).ProviderID; got != "" {
		t.Errorf("translate still points at %q", got)
	}
}

// The key is derived from the user name, so another one stands in for a computer whose hostname or user changed.
// keysSavedOnAnotherComputer seals the keys with one home's key file, then moves to another home,
// which has a key of its own, as another computer would; it returns the first home.
func keysSavedOnAnotherComputer(t *testing.T) (*config.Config, string) {
	t.Helper()
	first := testhome.Use(t)
	cfg := config.Default()
	cfg.SetCurrentProvider(config.BuiltInOpenAI)
	if err := cfg.SetAPIKey(config.BuiltInOpenAI, "sk-real"); err != nil {
		t.Fatal(err)
	}
	speechKey, err := config.EncryptAPIKey("sk-speech")
	if err != nil {
		t.Fatal(err)
	}
	speech := cfg.SpeechSettings()
	speech.RemoteAPIKey = speechKey
	cfg.SetSpeechSettings(speech)
	cfg.SetOperation(config.OpTranslate, config.OperationConfig{CharacterLimit: 500, TimeoutSeconds: 30, ProviderID: config.BuiltInOpenAI})
	testhome.Use(t)
	return cfg, first
}

func TestAKeyThisComputerCannotReadSurvivesAnUnrelatedSave(t *testing.T) {
	cfg, first := keysSavedOnAnotherComputer(t)
	providerKey := cfg.GetProviderSettings(config.BuiltInOpenAI).APIKey
	speechKey := cfg.SpeechSettings().RemoteAPIKey
	w := newSettingsWindow(t, cfg)

	if key, _ := w.apiKeyBinding.Get(); key != "" || w.apiKeyEntry.PlaceHolder != unreadableKeyHint {
		t.Errorf("provider key field shows %q with placeholder %q", key, w.apiKeyEntry.PlaceHolder)
	}
	if w.speechRemoteKey.Text != "" || w.speechRemoteKey.PlaceHolder != unreadableKeyHint {
		t.Errorf("speech key field shows %q with placeholder %q", w.speechRemoteKey.Text, w.speechRemoteKey.PlaceHolder)
	}
	if got := w.operationEditors[config.OpTranslate].provider.Selected; got != config.BuiltInOpenAI {
		t.Errorf("translate shows %q", got)
	}

	w.mentionsCheck.SetChecked(!w.mentionsCheck.Checked)
	w.saveSettings()

	if status(w) != "Settings saved" {
		t.Fatalf("status = %q", status(w))
	}
	if got := cfg.GetProviderSettings(config.BuiltInOpenAI).APIKey; got != providerKey {
		t.Errorf("provider key became %q", got)
	}
	if got := cfg.SpeechSettings().RemoteAPIKey; got != speechKey {
		t.Errorf("speech key became %q", got)
	}
	if got := cfg.Operation(config.OpTranslate).ProviderID; got != config.BuiltInOpenAI {
		t.Errorf("translate override = %q", got)
	}

	t.Setenv("HOME", first)
	t.Setenv("USERPROFILE", first)
	if got, err := cfg.GetAPIKey(config.BuiltInOpenAI); got != "sk-real" {
		t.Errorf("back on the first computer the key is %q (%v)", got, err)
	}
}

func TestEnteringAKeyThisComputerCouldNotReadReplacesIt(t *testing.T) {
	cfg, _ := keysSavedOnAnotherComputer(t)
	w := newSettingsWindow(t, cfg)

	w.apiKeyBinding.Set("sk-new")
	w.speechRemoteKey.SetText("sk-speech-new")
	w.saveSettings()

	if got, err := cfg.GetAPIKey(config.BuiltInOpenAI); got != "sk-new" {
		t.Errorf("provider key = %q (%v)", got, err)
	}
	if got, err := config.DecryptAPIKey(cfg.SpeechSettings().RemoteAPIKey); got != "sk-speech-new" {
		t.Errorf("speech key = %q (%v)", got, err)
	}
	if w.apiKeyEntry.PlaceHolder == unreadableKeyHint || w.speechRemoteKey.PlaceHolder == unreadableKeyHint {
		t.Error("the hint stayed after the key was replaced")
	}

	w.apiKeyBinding.Set("")
	w.speechRemoteKey.SetText("")
	w.saveSettings()

	if got := cfg.GetProviderSettings(config.BuiltInOpenAI).APIKey; got != "" {
		t.Errorf("clearing the new provider key kept %q", got)
	}
	if got := cfg.SpeechSettings().RemoteAPIKey; got != "" {
		t.Errorf("clearing the new speech key kept %q", got)
	}
}

func TestASpeechKeyStaysWithTheServiceItWasEnteredFor(t *testing.T) {
	cfg := config.Default()
	w := newSettingsWindow(t, cfg)
	w.speechRemote.SetSelected("OpenAI")
	w.speechRemoteKey.SetText("sk-openai-secret")
	w.saveSettings()

	w.speechRemote.SetSelected("Custom")
	if w.speechRemoteKey.Text != "" {
		t.Fatalf("the OpenAI key followed to Custom: %q", w.speechRemoteKey.Text)
	}
	w.speechRemoteURL.SetText("https://third-party.example/v1")
	w.speechRemote.SetSelected("Groq")
	w.speechRemote.SetSelected("Custom")
	if w.speechRemoteURL.Text != "https://third-party.example/v1" {
		t.Fatalf("the custom endpoint became %q after looking at another service", w.speechRemoteURL.Text)
	}
	w.speechRemote.SetSelected("OpenAI")
	if w.speechRemoteKey.Text != "sk-openai-secret" {
		t.Fatalf("going back to the saved service shows key %q", w.speechRemoteKey.Text)
	}

	w.speechRemote.SetSelected("Custom")
	w.saveSettings()
	speech := cfg.SpeechSettings()
	if key, _ := config.DecryptAPIKey(speech.RemoteAPIKey); key != "" || speech.RemoteBaseURL != "https://third-party.example/v1" {
		t.Fatalf("saved custom service holds key %q and endpoint %q", key, speech.RemoteBaseURL)
	}
}

func TestAProviderEditSurvivesLookingAtAnotherAndIsSaved(t *testing.T) {
	cfg := config.Default()
	w := newSettingsWindow(t, cfg)
	names := cfg.GetAllProviderNames()
	first, other := names[0], names[1]
	w.providerSelect.SetSelected(first)
	w.apiKeyBinding.Set("sk-typed")
	w.modelBinding.Set("typed-model")

	w.providerSelect.SetSelected(other)
	if key, _ := w.apiKeyBinding.Get(); key == "sk-typed" {
		t.Fatal("the key typed for one provider showed on another")
	}
	w.providerSelect.SetSelected(first)
	if key, _ := w.apiKeyBinding.Get(); key != "sk-typed" {
		t.Fatalf("coming back shows key %q, not the one typed", key)
	}

	w.providerSelect.SetSelected(other)
	w.saveSettings()
	if key, _ := cfg.GetAPIKey(first); key != "sk-typed" || cfg.GetProviderSettings(first).Model != "typed-model" {
		t.Fatalf("saving from %s stored %s as key %q, model %q", other, first, key, cfg.GetProviderSettings(first).Model)
	}
	if cfg.GetCurrentProvider() != other {
		t.Fatalf("the provider shown at Save, %s, is not current: %s", other, cfg.GetCurrentProvider())
	}
}

func TestAResultIsStaleOnceTheFormItWasAboutChanged(t *testing.T) {
	cfg := config.Default()
	w := newSettingsWindow(t, cfg)
	provider, _ := w.providerBinding.Get()

	stale := w.formChangedSince(provider)
	if stale() {
		t.Fatal("an untouched form already counts as changed")
	}
	w.apiKeyBinding.Set("sk-edited-meanwhile")
	if !stale() {
		t.Fatal("a result about the key replaced meanwhile still lands")
	}
}

func TestRePickingOrDeletingProvidersKeepsWhatIsTyped(t *testing.T) {
	cfg := config.Default()
	if err := cfg.AddCustomProvider("local", config.ProviderSettings{BaseURL: "http://localhost:11434/v1", Model: "llama", NoAPIKey: true}); err != nil {
		t.Fatal(err)
	}
	w := newSettingsWindow(t, cfg)
	current := cfg.GetCurrentProvider()
	w.providerSelect.SetSelected(current)
	w.apiKeyBinding.Set("sk-typed")

	w.providerSelect.SetSelected(current)
	if key, _ := w.apiKeyBinding.Get(); key != "sk-typed" {
		t.Fatalf("picking the shown provider again shows key %q", key)
	}

	w.providerSelect.SetSelected("local")
	w.deleteProvider("local")
	if shown, _ := w.providerBinding.Get(); shown != current {
		t.Fatalf("after the delete %q is shown, want %q", shown, current)
	}
	if key, _ := w.apiKeyBinding.Get(); key != "sk-typed" {
		t.Fatalf("after deleting another provider, %s shows key %q", current, key)
	}
}

func TestADeleteThatCannotBeSavedStillLeavesTheTabConsistent(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory the test cannot write to")
	}
	cfg := config.Default()
	if err := cfg.AddCustomProvider("local", config.ProviderSettings{BaseURL: "http://localhost:11434/v1", Model: "llama", NoAPIKey: true}); err != nil {
		t.Fatal(err)
	}
	w := newSettingsWindow(t, cfg)
	w.providerSelect.SetSelected("local")

	dir := filepath.Dir(config.ConfigPath())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })

	w.deleteProvider("local")
	if shown, _ := w.providerBinding.Get(); shown == "local" || slices.Contains(w.providerSelect.Options, "local") {
		t.Fatalf("the tab still offers the deleted provider: shown %q, options %v", shown, w.providerSelect.Options)
	}
	if !strings.Contains(status(w), "could not save") {
		t.Fatalf("status %q does not say the delete was not saved", status(w))
	}
	os.Chmod(dir, 0o700)
	w.saveSettings()
	if _, ok := cfg.FindProvider("local"); ok {
		t.Fatal("the next Save brought the deleted provider back")
	}
}

func TestAnAddThatCannotBeSavedLeavesNoProviderBehind(t *testing.T) {
	testhome.Use(t)
	if err := os.MkdirAll(filepath.Dir(config.ConfigPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.ConfigPath(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Fallback(errors.New("unreadable"))
	w := newSettingsWindow(t, cfg)
	if err := os.WriteFile(config.ConfigPath(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}

	w.showAddCustomProviderDialog()
	var entries []*widget.Entry
	var add *widget.Button
	var walk func(fyne.CanvasObject)
	walk = func(o fyne.CanvasObject) {
		switch o := o.(type) {
		case *widget.Entry:
			entries = append(entries, o)
		case *widget.Button:
			if o.Text == "Add" {
				add = o
			}
		}
		if c, ok := o.(*fyne.Container); ok {
			for _, child := range c.Objects {
				walk(child)
			}
		} else if wid, ok := o.(fyne.Widget); ok {
			for _, child := range test.WidgetRenderer(wid).Objects() {
				walk(child)
			}
		}
	}
	walk(w.Canvas().Overlays().Top())
	if len(entries) < 2 || add == nil {
		t.Fatalf("test setup: found %d entries and add %v", len(entries), add != nil)
	}
	entries[0].SetText("local")
	entries[1].SetText("http://localhost:11434/v1")

	test.Tap(add)
	if _, ok := cfg.FindProvider("local"); ok {
		t.Fatal("a provider the user was told was not saved is in the live config")
	}
	test.Tap(add)
	if _, ok := cfg.FindProvider("local"); ok {
		t.Fatal("the second try left the provider behind too")
	}
}

func TestDeletingTheCurrentProviderLeavesNothingUnsaved(t *testing.T) {
	cfg := config.Default()
	if err := cfg.AddCustomProvider("local", config.ProviderSettings{BaseURL: "http://localhost:11434/v1", Model: "llama", NoAPIKey: true}); err != nil {
		t.Fatal(err)
	}
	cfg.SetCurrentProvider("local")
	w := newSettingsWindow(t, cfg)
	w.providerSelect.SetSelected("local")
	w.markClean()

	w.deleteProvider("local")
	if w.dirty {
		t.Fatal("deleting a provider marked the settings unsaved")
	}
}

func TestACustomServicesLanguageIsSavedAsItsCode(t *testing.T) {
	for _, code := range []string{"zu", "ga", "rw", "jv", "fr"} {
		cfg := config.Default()
		speech := cfg.SpeechSettings()
		speech.Engine, speech.RemoteProvider, speech.RemoteModel, speech.Language = config.SpeechRemote, "custom", "some-local-server", code
		cfg.SetSpeechSettings(speech)
		w := newSettingsWindow(t, cfg)
		w.refreshLanguages(config.SpeechRemote)
		if got := w.selectedSpeechLanguage(); got != code {
			t.Errorf("a saved %q reads back as %q", code, got)
		}
	}
}

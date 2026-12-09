package ui

import (
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/data/binding"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/paradoxe35/encre/internal/config"
	"github.com/paradoxe35/encre/internal/history"
	"github.com/paradoxe35/encre/internal/input"
	"github.com/paradoxe35/encre/internal/logger"
	"github.com/paradoxe35/encre/internal/overlay"
	"github.com/paradoxe35/encre/internal/permissions"
	"github.com/paradoxe35/encre/internal/stt"
	updater "github.com/paradoxe35/go-updater"
)

const (
	windowWidth  = 600
	windowHeight = 600
)

type MainWindow struct {
	fyne.Window
	app              fyne.App
	config           *config.Config
	hotkeyManager    *input.FFIHotkeyManager
	permissionPrompt *permissionPrompt
	rootContainer    *fyne.Container
	mainContent      fyne.CanvasObject

	providerBinding       binding.String
	apiKeyBinding         binding.String
	apiKeyEntry           *widget.Entry
	apiKeyUnreadable      bool
	modelBinding          binding.String
	baseURLBinding        binding.String
	lowReasoningBinding   binding.Bool
	statusBinding         binding.String
	startMinimizedBinding binding.Bool
	startOnLoginBinding   binding.Bool
	voiceIndicator        binding.Bool
	textIndicator         binding.Bool
	themeBinding          binding.String
	pasteShortcutBinding  binding.String
	unsavedLabel          *widget.Label
	dirty                 bool
	initializing          bool

	hotkeyBindings   map[config.ActionKind]binding.String
	operationEditors map[config.Operation]*operationEditor
	captures         map[config.ActionKind]*HotkeyCapture
	enables          map[config.ActionKind]*widget.Check

	primaryLanguage   *LanguagePicker
	secondaryLanguage *LanguagePicker
	mentionsCheck     *widget.Check
	answerTextSize    *widget.Select
	answerCardStyle   *widget.Select

	speechModels        *ModelList
	speechStoreRef      *stt.Store
	historyStore        *history.Store
	refreshHistory      func()
	speechEngine        *widget.Select
	speechLanguage      *widget.Select
	speechLanguageEntry *widget.SelectEntry
	speechLanguageBox   *fyne.Container
	speechLanguageCodes map[string]string
	languageSetKey      string
	speechLanguageDraft string
	speechModelDraft    string
	speechKeepLoaded    *widget.Check
	speechCleanUp       *widget.Check
	speechLowerAudio    *widget.Check
	microphone          *MicrophonePicker
	speechRemote        *widget.Select
	speechRemoteModel   *widget.SelectEntry
	speechRemoteURL     *widget.Entry
	// speechPresetURL shows a known service's endpoint, which a disabled entry draws too faintly to read.
	speechPresetURL  *widget.Label
	speechRemoteKey  *widget.Entry
	speechRemoteForm *widget.Form
	// Tabs not on screen at a theme change, which Fyne leaves in the old theme until re-applied.
	themeStale          map[*container.TabItem]bool
	themeApplied        *string
	speechKeyUnreadable bool
	// The key and endpoint typed for each service, so one service's key is never sent to another.
	speechServiceDrafts map[string]speechServiceDraft
	speechServiceShown  string
	speechServiceSaved  string
	// providerForms holds the AI tab's unsaved edits to providers the user moved away from.
	providerForms    map[string]providerForm
	providerShown    string
	microphoneNotice *fyne.Container

	baseURLContainer *fyne.Container

	providerSelect       *widget.Select
	deleteProviderButton *widget.Button

	// updates is nil in builds that cannot update themselves.
	updates *updatePanel
	tabs    *container.AppTabs
	tray    *fyne.Menu
	// trayUpdate is the single "Update to vX" entry; a newer tag relabels it.
	trayUpdate *fyne.MenuItem

	// later runs a func on Fyne's thread after a delay; nil means a real timer.
	later func(time.Duration, func())

	onShowCallback func()
	onHideCallback func()
	// closeIntercept is what closing does, which the title bar's close button and Ctrl+W do too.
	closeIntercept func()
	frameless      bool
	glass          *windowGlass
}

func NewMainWindow(app fyne.App, cfg *config.Config, hotkeyManager *input.FFIHotkeyManager, appUpdater Updater) *MainWindow {
	window, frameless := settingsWindow(app)
	height := float32(windowHeight)
	if frameless {
		height += titleBarHeight
	}
	window.Resize(fyne.NewSize(windowWidth, height))
	window.SetFixedSize(true)
	window.CenterOnScreen()
	window.SetIcon(app.Icon())

	prompt := newPermissionPrompt()

	mw := &MainWindow{
		Window:           window,
		app:              app,
		config:           cfg,
		hotkeyManager:    hotkeyManager,
		permissionPrompt: prompt,
		frameless:        frameless,
	}
	if appUpdater != nil {
		mw.updates = newUpdatePanel(appUpdater)
		mw.updates.onFound = mw.addTrayUpdateItem
	}
	mw.initializing = true

	prompt.restartButton.OnTapped = mw.restartApplication

	mw.initBindings()

	themeName, _ := mw.themeBinding.Get()
	mw.applyTheme(themeName)

	mw.mainContent = mw.createContent()
	mw.watchTheme()
	mw.rootContainer = container.NewStack(mw.mainContent, prompt.root)
	// The window paints its own background, padding included, since the theme's is see-through.
	window.SetPadded(false)
	var bar fyne.CanvasObject
	if frameless {
		bar = newTitleBar(app.Icon(), "Encre", mw.beginDrag, mw.minimize, mw.requestClose)
	}
	mw.glass = newWindowGlass(window, frameless)
	window.SetContent(mw.glass.dress(bar, mw.rootContainer))
	mw.addCloseShortcut(window.Canvas())
	mw.initializing = false

	return mw
}

func (w *MainWindow) initBindings() {
	w.providerBinding = binding.NewString()
	w.apiKeyBinding = binding.NewString()
	w.modelBinding = binding.NewString()
	w.baseURLBinding = binding.NewString()
	w.lowReasoningBinding = binding.NewBool()
	w.statusBinding = binding.NewString()
	w.startMinimizedBinding = binding.NewBool()
	w.startOnLoginBinding = binding.NewBool()
	w.voiceIndicator = binding.NewBool()
	w.textIndicator = binding.NewBool()
	w.themeBinding = binding.NewString()
	w.pasteShortcutBinding = binding.NewString()
	w.pasteShortcutBinding.Set(string(w.config.PasteShortcut()))

	currentProvider := w.config.GetCurrentProvider()
	w.providerBinding.Set(currentProvider)

	w.loadProviderSettings(currentProvider)

	w.hotkeyBindings = make(map[config.ActionKind]binding.String, len(config.ActionOrder))
	for _, kind := range config.ActionOrder {
		value := binding.NewString()
		value.Set(w.config.Action(kind).Hotkey)
		w.hotkeyBindings[kind] = value
	}

	w.statusBinding.Set("Ready")
	w.startMinimizedBinding.Set(w.config.Appearance.StartMinimized)
	indicators := w.config.IndicatorSettings()
	w.voiceIndicator.Set(indicators.Voice)
	w.textIndicator.Set(indicators.Text)

	// Re-check actual system state: the user may have removed the login item outside the app.
	actualStartOnLogin := systemAutoStart().IsEnabled()
	w.startOnLoginBinding.Set(actualStartOnLogin)

	// One listener per binding covers both directions without Bind overwriting it.
	w.startMinimizedBinding.AddListener(binding.NewDataListener(w.markDirty))
	w.lowReasoningBinding.AddListener(binding.NewDataListener(w.markDirty))
	w.voiceIndicator.AddListener(binding.NewDataListener(w.markDirty))
	w.textIndicator.AddListener(binding.NewDataListener(w.markDirty))
	w.startOnLoginBinding.AddListener(binding.NewDataListener(w.markDirty))

	if w.config.Appearance.StartOnLogin != actualStartOnLogin {
		w.config.Appearance.StartOnLogin = actualStartOnLogin
		w.config.Save()
		logger.Info("Synced StartOnLogin with system state", "enabled", actualStartOnLogin)
	}

	theme := w.config.Appearance.Theme
	if theme == "" {
		theme = "auto"
	}
	w.themeBinding.Set(theme)
}

// A refused microphone only stops dictation, so it is a Speech tab notice, not the blocking card.
func (w *MainWindow) SetPermissionState(state permissions.State, showRestart bool) {
	// The card shows and hides itself; only the main content needs to make way for it.
	w.permissionPrompt.update(state, showRestart)
	if state.NeedsRestart() || showRestart {
		w.mainContent.Hide()
	} else {
		w.mainContent.Show()
	}
	w.rootContainer.Refresh()

	if state.MicrophoneDenied {
		w.microphoneNotice.Show()
	} else {
		w.microphoneNotice.Hide()
	}
}

func (w *MainWindow) createContent() fyne.CanvasObject {
	statusBar := w.createStatusBar()

	tabs := container.NewAppTabs(
		container.NewTabItemWithIcon("AI", theme.ComputerIcon(), w.createProviderSection()),
		container.NewTabItemWithIcon("Hotkeys", keyboardIcon, w.createHotkeysSection()),
		container.NewTabItemWithIcon("Actions", theme.DocumentIcon(), w.createActionsSection()),
		container.NewTabItemWithIcon("Speech", theme.MediaRecordIcon(), w.createSpeechSection()),
		container.NewTabItemWithIcon("History", theme.HistoryIcon(), w.createHistorySection()),
		container.NewTabItemWithIcon("System", theme.SettingsIcon(), w.createSystemSection()),
	)

	w.tabs = tabs
	tabs.OnSelected = w.onTabSelected

	saveBtn := widget.NewButtonWithIcon("Save settings", theme.DocumentSaveIcon(), w.saveSettings)
	saveBtn.Importance = widget.HighImportance
	w.unsavedLabel = widget.NewLabel("Unsaved changes")
	w.unsavedLabel.TextStyle.Bold = true
	w.unsavedLabel.Importance = widget.WarningImportance
	w.unsavedLabel.Hide()

	content := container.NewBorder(
		nil,
		container.NewBorder(nil, nil, nil, container.NewHBox(w.unsavedLabel, saveBtn), statusBar),
		nil,
		nil,
		tabs,
	)

	return container.NewPadded(content)
}

func (w *MainWindow) onTabSelected(tab *container.TabItem) {
	w.stopCaptures()
	if w.themeStale[tab] {
		delete(w.themeStale, tab)
		retheme(tab.Content, w.Canvas())
	}
	// History shows other tabs' activity, so it re-reads on every visit.
	if tab.Text == "History" {
		fyne.Do(w.refreshHistory)
	}
	// Works around an AppTabs layout width bug on Windows: https://github.com/fyne-io/fyne/issues/5338
	w.runLater(50*time.Millisecond, tab.Content.Refresh)
}

func (w *MainWindow) runLater(wait time.Duration, run func()) {
	if w.later != nil {
		w.later(wait, run)
		return
	}
	time.AfterFunc(wait, func() { fyne.Do(run) })
}

// A capture left running keeps every global hotkey off.
func (w *MainWindow) stopCaptures() {
	for _, capture := range w.captures {
		capture.StopCapture()
	}
}

func (w *MainWindow) markDirty() {
	if w.dirty || w.initializing {
		return
	}
	w.dirty = true
	if w.unsavedLabel != nil {
		w.unsavedLabel.Show()
		w.unsavedLabel.Refresh()
	}
}

func (w *MainWindow) markClean() {
	w.dirty = false
	if w.unsavedLabel != nil {
		w.unsavedLabel.Hide()
		w.unsavedLabel.Refresh()
	}
}

func (w *MainWindow) historyStoreRef() *history.Store {
	if w.historyStore == nil {
		w.historyStore = history.NewStore()
	}
	return w.historyStore
}

func (w *MainWindow) SetHistoryStore(store *history.Store) {
	w.historyStore = store
	store.OnChange(func() { fyne.Do(w.refreshHistory) })
}

// SetAvailableUpdate surfaces a release the startup check found; it must run on Fyne's thread.
func (w *MainWindow) SetAvailableUpdate(rel *updater.Release) {
	w.statusBinding.Set("Encre " + rel.Tag + " is available")
	if w.updates != nil {
		w.updates.announce(rel)
	}
	w.addTrayUpdateItem(rel)
}

func (w *MainWindow) addTrayUpdateItem(rel *updater.Release) {
	if w.tray == nil || w.updates == nil {
		return
	}
	action := func() {
		fyne.Do(func() {
			w.ShowUpdates()
			w.updates.runUpdate()
		})
	}
	if w.trayUpdate != nil {
		w.trayUpdate.Label = trayUpdateLabel(rel)
		w.trayUpdate.Action = action
		w.tray.Refresh()
		return
	}

	w.trayUpdate = fyne.NewMenuItem(trayUpdateLabel(rel), action)
	w.tray.Items = append([]*fyne.MenuItem{w.trayUpdate, fyne.NewMenuItemSeparator()}, w.tray.Items...)
	w.tray.Refresh()
}

func trayUpdateLabel(rel *updater.Release) string {
	return "Update to " + rel.Tag + "…"
}

func (w *MainWindow) ShowUpdates() {
	w.ShowWindow()
	if w.tabs == nil {
		return
	}
	for i, tab := range w.tabs.Items {
		if tab.Text == "System" {
			w.tabs.SelectIndex(i)
			return
		}
	}
}

func (w *MainWindow) ShowWindow() {
	logger.Info("showtrace: ShowWindow start")
	onNative(w.Window, overlay.Restore)
	logger.Info("showtrace: restored")
	w.glass.show(w.Show)
	logger.Info("showtrace: glass shown")
	// Must run after Show: the Dock entry activates the app, which otherwise leaves it frontmost and empty.
	if w.onShowCallback != nil {
		w.onShowCallback()
	}
	w.RequestFocus()

	// Works around a Windows minimize/restore sizing bug: https://github.com/fyne-io/fyne/issues/300
	w.Resize(w.Canvas().Size())
	w.Content().Refresh()
}

func (w *MainWindow) HideWindow() {
	w.stopCaptures()
	w.Hide()
	w.glass.hidden()
	if w.onHideCallback != nil {
		w.onHideCallback()
	}
}

// SetCloseIntercept also sets what the title bar's close button and Ctrl+W do.
func (w *MainWindow) SetCloseIntercept(intercept func()) {
	w.closeIntercept = intercept
	w.Window.SetCloseIntercept(intercept)
}

func (w *MainWindow) requestClose() {
	if w.closeIntercept != nil {
		w.closeIntercept()
		return
	}
	w.HideWindow()
}

// A focused entry keeps the shortcut to itself, so it only closes from elsewhere in the window.
func (w *MainWindow) addCloseShortcut(to interface {
	AddShortcut(fyne.Shortcut, func(fyne.Shortcut))
}) {
	to.AddShortcut(closeShortcut, func(fyne.Shortcut) { w.requestClose() })
}

func (w *MainWindow) beginDrag() {
	onNative(w.Window, overlay.BeginDrag)
}

func (w *MainWindow) minimize() {
	w.stopCaptures()
	onNative(w.Window, overlay.Minimize)
}

var closeShortcut = &desktop.CustomShortcut{KeyName: fyne.KeyW, Modifier: fyne.KeyModifierShortcutDefault}

// settingsWindow is frameless wherever the window can still be moved, else it keeps the native frame.
func settingsWindow(app fyne.App) (fyne.Window, bool) {
	drv, ok := app.Driver().(desktop.Driver)
	if !ok {
		return app.NewWindow("Encre"), false
	}
	// Made first as it starts the window system, which Frameless asks; on Wayland it is left unused.
	window := drv.CreateSplashWindow()
	if !overlay.Frameless() {
		return app.NewWindow("Encre"), false
	}
	window.SetTitle("Encre")
	return window, true
}

func (w *MainWindow) SetShowHideCallbacks(onShow func(), onHide func()) {
	w.onShowCallback = onShow
	w.onHideCallback = onHide
}

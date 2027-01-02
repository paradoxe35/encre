package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	"sync"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/systray"
	"github.com/paradoxe35/encre/internal/actions"
	"github.com/paradoxe35/encre/internal/config"
	"github.com/paradoxe35/encre/internal/history"
	"github.com/paradoxe35/encre/internal/input"
	"github.com/paradoxe35/encre/internal/logger"
	"github.com/paradoxe35/encre/internal/overlay"
	"github.com/paradoxe35/encre/internal/permissions"
	"github.com/paradoxe35/encre/internal/platform"
	"github.com/paradoxe35/encre/internal/screen"
	"github.com/paradoxe35/encre/internal/stt"
	"github.com/paradoxe35/encre/ui"
)

type Application struct {
	app        fyne.App
	mainWindow *ui.MainWindow

	// configMu guards config: the listener swaps it while hotkey and voice goroutines read it.
	configMu sync.RWMutex
	config   *config.Config

	hotkeyManager *input.FFIHotkeyManager
	processor     *actions.Processor
	voice         *actions.Voice
	answers       *ui.AnswerCard
	notifications *ui.NotificationManager
	// updater is nil in development builds.
	updater      ui.Updater
	updateChecks chan struct{}

	instance     *platform.Instance
	teardownOnce sync.Once
	// loopStarted is set once Fyne's loop runs, and with it Fyne's own SIGINT and SIGTERM handling.
	loopStarted atomic.Bool
	// loopEnded is set once the loop stops: the window system is gone and nothing waits on the UI thread.
	loopEnded atomic.Bool
	// tearingDown is set once teardown begins and tornDown closed once it ends; a quit from macOS
	// waits on the second only briefly, as the teardown may be waiting on the thread it runs on.
	tearingDown atomic.Bool
	tornDown    chan struct{}

	permissionMonitorCancel    context.CancelFunc
	permissionsMissingOnLaunch bool
	// overlayMu guards the indicator swap: config listeners run concurrently.
	overlayMu  sync.Mutex
	indicators *indicatorChoice
	indicator  *overlay.Indicator

	reloadMutex sync.Mutex
	// escapeBound is whether Esc closes the answer card, which outlives a hotkey reload.
	escapeBound atomic.Bool
}

const closeAnswerAction = "close_answer"

// Let the window system process the hide before screen capture runs on another connection.
const screenshotHideSettle = 100 * time.Millisecond

func NewApplication(app fyne.App, cfg *config.Config, instance *platform.Instance) (*Application, error) {
	processor, err := actions.NewProcessor(cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to create processor: %w", err)
	}

	hotkeyManager := input.NewFFIHotkeyManager()
	if hotkeyManager == nil {
		return nil, fmt.Errorf("failed to create FFI hotkey manager")
	}

	notifications := ui.NewNotificationManager(app)
	platform.RegisterNotifier(config.APP_ID, "Encre")

	application := &Application{
		tornDown:      make(chan struct{}),
		app:           app,
		config:        cfg,
		hotkeyManager: hotkeyManager,
		processor:     processor,
		notifications: notifications,
		instance:      instance,
	}

	// Before the window, which builds its Updates controls from it.
	application.updater, err = newUpdater(app, application.handOver, application.resume)
	if err != nil {
		return nil, fmt.Errorf("failed to create updater: %w", err)
	}

	mainWindow := ui.NewMainWindow(app, cfg, hotkeyManager, application.updater)
	mainWindow.SetIcon(resourceIconPng)
	mainWindow.SetHistoryStore(processor.History())
	application.mainWindow = mainWindow

	application.answers = ui.NewAnswerCard(app)
	application.answers.SetShowHideCallbacks(application.bindEscape, application.unbindEscape)
	application.answers.SetOnClosed(yieldFocus)
	application.answers.SetTextSize(cfg.AnswerCardSettings().TextSize)
	application.answers.SetStyle(cfg.AnswerCardSettings().Style)
	application.answers.SetHistory(func() []history.Entry { return processor.History().Recent(history.KindAsk) })
	processor.SetScreenshotCapture(func() ([]byte, error) {
		var spot overlay.Spot
		var primaryBounds image.Rectangle
		var found bool
		var wayland bool
		var restoreCard func()
		application.onMain(func() {
			wayland = overlay.NativeWayland()
			if wayland {
				primaryBounds, found = overlay.PrimaryDisplayBounds()
			} else {
				spot, found = overlay.FindSpot()
			}
			if found {
				restoreCard = application.answers.HideForCapture()
			}
		})
		if !found {
			return nil, fmt.Errorf("could not determine the display for Ask")
		}
		if restoreCard != nil {
			defer application.onMain(restoreCard)
			time.Sleep(screenshotHideSettle)
		}
		if wayland {
			return screen.CaptureBounds(primaryBounds)
		}
		return screen.Capture(spot.Workarea())
	})
	application.answers.SetOnAsk(func(question string) {
		go processor.AnswerTyped(application.answers, question)
	})

	application.voice = actions.NewVoice(processor,
		application.currentConfig,
		func(kind config.ActionKind, err error) {
			if errors.Is(err, actions.ErrHalted) {
				return
			}
			fyne.Do(func() {
				application.notifications.ShowError(kind.Label()+" failed", err.Error())
				// A refused microphone is the one permission that can go missing after launch.
				application.mainWindow.SetPermissionState(permissions.CurrentState(), application.permissionsMissingOnLaunch)
			})
		},
		application.answers)

	application.applyOverlay(cfg)
	input.OnLevel(application.voice.Level)

	// Before hotkeys, so the UI reflects permission state early.
	application.setupPermissions()

	application.setupHotkeys()

	stt.StartRefreshing()
	application.voice.Prepare()

	config.RegisterListener(func(newCfg *config.Config) {
		logger.Info("Config changed, reloading hotkeys")
		application.setConfig(newCfg)
		application.reloadHotkeysFromConfig()
		application.applyOverlay(newCfg)
		application.answers.SetTextSize(newCfg.AnswerCardSettings().TextSize)
		application.answers.SetStyle(newCfg.AnswerCardSettings().Style)
	})

	mainWindow.SetShowHideCallbacks(func() {
		showInDock()
		applyNativeWindowIcons()
	}, hideFromDock)

	if desk, ok := app.(desktop.App); ok {
		desk.SetSystemTrayIcon(trayIcon())
		ui.SetupSystemTray(desk, mainWindow, func() error {
			application.Stop()
			return nil
		})
	}

	app.Lifecycle().SetOnStarted(func() {
		application.loopStarted.Store(true)
		systray.SetTooltip("Encre")
		installReopenHandler(application.ShowWindow)
		// The UI thread is the one asking, so nothing in the teardown may wait on it.
		installTerminateHandler(func(asked bool) bool {
			// A tray Quit already tearing down may be waiting on this thread; it gets a moment to
			// give the audio and clipboard back, and the quit goes ahead either way.
			if application.tearingDown.Load() {
				application.loopEnded.Store(true)
				select {
				case <-application.tornDown:
				case <-time.After(1500 * time.Millisecond):
				}
				return true
			}
			// Cmd+Q in Encre's own window only hides it, so the hotkeys keep working from the tray.
			if !asked {
				return false
			}
			application.loopEnded.Store(true)
			application.teardown()
			return true
		})
		prepareNotifications()
	})
	app.Lifecycle().SetOnStopped(func() { application.loopEnded.Store(true) })

	mainWindow.SetCloseIntercept(func() {
		mainWindow.HideWindow() // HideWindow, not a raw close, so the hide callbacks still fire
	})

	instance.SetHandover(application.handOver, application.resume)

	application.updateChecks = make(chan struct{})
	application.checkForUpdates(application.updateChecks)

	return application, nil
}

func (a *Application) setupHotkeys() {
	for _, kind := range config.ActionOrder {
		action := a.currentConfig().Action(kind)
		if !action.Enabled || action.Hotkey == "" {
			continue
		}

		switch {
		case kind.Listens():
			a.registerVoice(kind, action)
		case kind == config.ActionAskByTyping:
			err := a.hotkeyManager.RegisterHotkey(action.Hotkey, string(kind), a.answers.Prompt)
			a.reportBindingFailure(action.Hotkey, err)
		default:
			err := a.hotkeyManager.RegisterHotkey(action.Hotkey, string(kind), a.actionHandler(kind))
			a.reportBindingFailure(action.Hotkey, err)
		}
	}
}

func (a *Application) registerVoice(kind config.ActionKind, action config.ActionConfig) {
	hold := a.voice.Dictate
	if kind == config.ActionAskByVoice {
		hold = a.voice.Ask
	}

	var err error
	if action.PushToTalk {
		err = a.hotkeyManager.RegisterHoldHotkey(action.Hotkey, string(kind), hold)
	} else {
		err = a.hotkeyManager.RegisterHotkey(action.Hotkey, string(kind), func() {
			hold(!a.voice.Recording(kind))
		})
	}
	a.reportBindingFailure(action.Hotkey, err)
}

func (a *Application) actionHandler(kind config.ActionKind) func() {
	return func() {
		logger.Info("Hotkey triggered", "action", kind)

		if a.processor.IsProcessing() {
			fyne.Do(func() {
				a.notifications.ShowInfo("Please wait", "Another action is already running")
			})
			return
		}

		if err := a.processor.Run(kind); errors.Is(err, actions.ErrHalted) {
			logger.Info("Action stopped", "action", kind)
		} else if err != nil {
			logger.Error("Action failed", "action", kind, "error", err)
			fyne.Do(func() {
				a.notifications.ShowError(kind.Label()+" failed", err.Error())
			})
		}
	}
}

// While the answer card shows, Esc closes it whichever window has the keyboard.
func (a *Application) bindEscape() {
	a.escapeBound.Store(true)
	a.registerEscape()
}

func (a *Application) registerEscape() {
	err := a.hotkeyManager.RegisterHotkey("escape", closeAnswerAction, func() { fyne.Do(a.answers.Hide) })
	if err != nil {
		logger.Warn("Esc will only close the answer card while it has the keyboard", "error", err)
	}
}

func (a *Application) unbindEscape() {
	a.escapeBound.Store(false)
	if err := a.hotkeyManager.UnregisterHotkey(closeAnswerAction); err != nil {
		logger.Warn("Could not release Esc", "error", err)
	}
}

// A silent failure would look like a binding the system never delivers.
func (a *Application) reportBindingFailure(binding string, err error) {
	if err == nil {
		return
	}
	logger.Error("Could not register shortcut", "binding", binding, "error", err)
	fyne.Do(func() {
		a.notifications.ShowError("Hotkey not registered", binding+": "+err.Error())
	})
}

// Serialised: listeners run concurrently, and interleaved reloads would leave shortcuts unbound.
func (a *Application) reloadHotkeysFromConfig() {
	a.reloadMutex.Lock()
	defer a.reloadMutex.Unlock()

	if a.hotkeyManager == nil {
		logger.Error("Hotkey manager not initialized")
		return
	}

	// The listener keeps running, so clearing does not spawn a new thread.
	if err := a.hotkeyManager.ClearBindings(); err != nil {
		logger.Error("Failed to clear bindings", "error", err)
		fyne.Do(func() {
			a.notifications.ShowError("Hotkey reload failed", "Could not clear the old hotkeys")
		})
		return
	}

	a.setupHotkeys()
	if a.escapeBound.Load() {
		a.registerEscape()
	}
	logger.Info("Hotkeys reloaded successfully")
}

// indicatorChoice is which features show the indicator; one window serves both.
type indicatorChoice struct {
	voice bool
	text  bool
}

// Swaps only on a changed choice, so unrelated saves never interrupt a showing indicator.
func (a *Application) applyOverlay(cfg *config.Config) {
	a.overlayMu.Lock()
	defer a.overlayMu.Unlock()

	indicators := cfg.IndicatorSettings()
	choice := indicatorChoice{
		voice: indicators.Voice,
		text:  indicators.Text,
	}
	if a.indicators != nil && *a.indicators == choice {
		return
	}
	a.indicators = &choice

	if a.indicator != nil {
		a.indicator.Close()
		a.indicator = nil
	}
	if choice.voice || choice.text {
		a.indicator = overlay.New(a.onMain)
	}
	a.voice.SetOverlay(a.owner(choice.voice))
	a.processor.SetOverlay(a.owner(choice.text))
}

func (a *Application) owner(on bool) overlay.Overlay {
	if on && a.indicator != nil {
		return a.indicator.Owner()
	}
	return overlay.Disabled{}
}

// Once the loop has ended Fyne runs f on the caller, against a window system already terminated.
func (a *Application) onMain(f func()) {
	if !a.loopEnded.Load() {
		fyne.DoAndWait(f)
	}
}

// closeOverlay takes the window down while the window system is still there, and only stops it after.
func (a *Application) closeOverlay() {
	a.overlayMu.Lock()
	defer a.overlayMu.Unlock()
	if a.indicator == nil {
		return
	}
	if a.loopEnded.Load() {
		a.indicator.Abandon()
	} else {
		a.indicator.Close()
	}
	a.indicator = nil
}

func (a *Application) currentConfig() *config.Config {
	a.configMu.RLock()
	defer a.configMu.RUnlock()
	return a.config
}

func (a *Application) setConfig(cfg *config.Config) {
	a.configMu.Lock()
	a.config = cfg
	a.configMu.Unlock()
}

func (a *Application) setupPermissions() {
	state := permissions.CurrentState()
	supported := permissions.IsSupported()
	missingOnLaunch := supported && state.NeedsRestart()

	a.permissionsMissingOnLaunch = missingOnLaunch
	a.mainWindow.SetPermissionState(state, missingOnLaunch)

	if !supported {
		return
	}

	if !state.AllGranted() {
		logger.Warn("macOS permissions required for full functionality")
		for _, perm := range state.Missing() {
			logger.Warn("permission pending", "name", perm.DisplayName())
		}

		ctx, cancel := context.WithCancel(context.Background())
		a.permissionMonitorCancel = cancel
		go a.monitorPermissions(ctx, state)
	} else {
		logger.Info("All required macOS permissions granted")
	}
}

func (a *Application) monitorPermissions(ctx context.Context, previous permissions.State) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			state := permissions.CurrentState()

			if state.AccessibilityGranted != previous.AccessibilityGranted {
				if state.AccessibilityGranted {
					logger.Info("Accessibility permission granted")
				} else {
					logger.Warn("Accessibility permission revoked")
				}
			}

			if state.InputMonitoringGranted != previous.InputMonitoringGranted {
				if state.InputMonitoringGranted {
					logger.Info("Input Monitoring permission granted")
				} else {
					logger.Warn("Input Monitoring permission revoked")
				}
			}

			if state.MicrophoneDenied != previous.MicrophoneDenied {
				if state.MicrophoneDenied {
					logger.Warn("Microphone permission refused")
				} else {
					logger.Info("Microphone permission granted")
				}
			}

			if state != previous {
				fyne.Do(func() {
					a.mainWindow.SetPermissionState(state, a.permissionsMissingOnLaunch)
				})
				previous = state
			}

			if state.AllGranted() {
				return
			}
		}
	}
}

// Safe to call from any goroutine; the instance handover relies on that.
func (a *Application) ShowWindow() {
	fyne.Do(a.mainWindow.ShowWindow)
}

func (a *Application) Start() error {
	if err := a.hotkeyManager.Start(); err != nil {
		return fmt.Errorf("failed to start hotkey manager: %w", err)
	}

	logger.Info("Application started successfully")

	// Start only spawns the listener thread; the OS can still refuse the key tap on it, silently.
	go func() {
		time.Sleep(2 * time.Second)
		if reason := a.hotkeyManager.ListenError(); reason != "" {
			logger.Error("Shortcuts will not fire", "reason", reason)
			fyne.Do(func() {
				a.notifications.ShowError("Hotkeys are not listening", reason)
			})
		}
	}()

	if a.permissionsMissingOnLaunch {
		a.mainWindow.ShowWindow()
		logger.Info("Showing permissions screen", "permissions_pending", true)
	} else if cfg := a.currentConfig(); cfg.FirstRun() || !cfg.AppearanceSettings().StartMinimized {
		a.mainWindow.ShowWindow()
		if cfg.FirstRun() {
			cfg.SetFirstRun(false)
			if err := cfg.Save(); err != nil {
				logger.Error("Failed to persist first-run flag", "error", err)
			}
			logger.Info("First run complete, window shown")
		}
	} else {
		hideFromDock()
		logger.Info("Starting minimized to tray")
	}

	a.app.Run()
	// Fyne also quits on SIGINT, SIGTERM and Cmd+Q, none of which pass through Stop.
	a.loopEnded.Store(true)
	a.teardown()
	return nil
}

func (a *Application) Stop() {
	logger.Info("Stopping application")
	stopOffMain(a.teardown, func() { fyne.Do(a.app.Quit) })
}

// The tray runs Quit on the UI thread, and closing the indicator waits on that thread.
func stopOffMain(teardown, quit func()) {
	go func() {
		teardown()
		quit()
	}()
}

func (a *Application) teardown() {
	// Set before the Once is taken, so a quit from macOS never blocks behind it unseen.
	a.tearingDown.Store(true)
	a.teardownOnce.Do(func() {
		if a.updateChecks != nil {
			close(a.updateChecks)
		}
		if a.permissionMonitorCancel != nil {
			a.permissionMonitorCancel()
		}
		stt.StopRefreshing()
		a.closeOverlay()

		a.hotkeyManager.Stop()
		a.hotkeyManager.Close()
		a.voice.Close()
		a.processor.Close()
		logger.Info("Application stopped")
		if a.tornDown != nil {
			close(a.tornDown)
		}
	})
}

// The copy started in our place claims the lock and the shortcuts. The updater exits without teardown,
// so the clipboard and lowered audio are given back here; freeing the clipboard hands it to the clipboard manager.
func (a *Application) handOver() {
	a.hotkeyManager.Stop()
	a.processor.Close()
	a.voice.Close()
	a.instance.Release()
}

func (a *Application) resume() {
	if err := a.instance.Reclaim(); err != nil {
		logger.Error("Could not take back the instance lock", "error", err)
	}
	a.processor.Resume()
	a.voice.Prepare()
	if err := a.hotkeyManager.Start(); err != nil {
		logger.Error("Shortcuts did not come back after the failed restart", "error", err)
		fyne.Do(func() {
			a.notifications.ShowError("Hotkeys are not listening", err.Error())
		})
	}
}

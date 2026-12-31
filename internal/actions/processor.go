package actions

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/paradoxe35/encre/internal/ai"
	"github.com/paradoxe35/encre/internal/ai/tools"
	"github.com/paradoxe35/encre/internal/config"
	"github.com/paradoxe35/encre/internal/history"
	"github.com/paradoxe35/encre/internal/input"
	"github.com/paradoxe35/encre/internal/language"
	"github.com/paradoxe35/encre/internal/logger"
	"github.com/paradoxe35/encre/internal/overlay"
	"github.com/paradoxe35/encre/internal/prompt"
	"github.com/paradoxe35/encre/internal/stt"
)

var errTimedOut = errors.New("timed out")

// ErrHalted is a Canceled, so callers treat it as the user stopping rather than a failure.
var ErrHalted = fmt.Errorf("Encre is stopping: %w", context.Canceled)

// An action that outlives this is cut short and the clipboard restored under it.
const haltWait = 3 * time.Second

// insertWait bounds how long a finished dictation waits for a running action to give the clipboard
// back; much longer and the user has likely moved to another window, and the take is in History anyway.
const insertWait = 30 * time.Second

type Processor struct {
	mu               sync.Mutex
	config           *config.Config
	providerFactory  *ai.ProviderFactory
	clipboardManager *input.FFIClipboardManager
	history          *history.Store
	screenshot       func() ([]byte, error)
	processing       bool
	// idle is closed when the running action ends.
	idle      chan struct{}
	halted    bool
	lifetime  context.Context
	end       context.CancelCauseFunc
	indicator overlay.Overlay
}

func NewProcessor(cfg *config.Config) (*Processor, error) {
	clipManager, err := input.NewFFIClipboardManager()
	if err != nil {
		return nil, fmt.Errorf("failed to create clipboard manager: %w", err)
	}

	p := &Processor{
		config:           cfg,
		providerFactory:  ai.NewProviderFactory(),
		clipboardManager: clipManager,
		history:          history.NewStore(),
		indicator:        overlay.Disabled{},
	}

	if err := p.initializeProviders(); err != nil {
		logger.Warn("AI provider not configured at startup", "error", err)
	}

	config.RegisterListener(func(newCfg *config.Config) {
		p.mu.Lock()
		p.config = newCfg
		p.mu.Unlock()

		p.providerFactory.Reset()
		if err := p.initializeProviders(); err != nil {
			logger.Warn("AI provider not configured", "error", err)
		}
	})

	return p, nil
}

func (p *Processor) currentConfig() *config.Config {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.config
}

func (p *Processor) initializeProviders() error {
	cfg := p.currentConfig()

	name := cfg.GetCurrentProvider()
	if name == "" {
		return fmt.Errorf("no AI provider configured - add an API key in Settings > AI")
	}

	if _, err := p.providerNamed(name); err != nil {
		return err
	}

	logger.Info("AI provider initialized", "provider", name)
	return nil
}

func (p *Processor) buildProvider(cfg *config.Config, name string) (ai.Provider, error) {
	apiKey, err := cfg.GetAPIKey(name)
	if err != nil {
		if problem := config.KeyFileProblem(); problem != nil {
			return nil, problem
		}
		return nil, fmt.Errorf("the saved API key for %s can't be read on this computer; enter it again in Settings", name)
	}

	settings := cfg.GetProviderSettings(name)
	if settings.RequiresAPIKey() && strings.TrimSpace(apiKey) == "" {
		return nil, fmt.Errorf("no API key configured for %s", name)
	}

	return ai.FromSettings(name, settings, apiKey, cfg.IsCustomProvider(name))
}

func (p *Processor) providerNamed(name string) (ai.Provider, error) {
	if provider, err := p.providerFactory.Get(name); err == nil {
		return provider, nil
	}

	provider, err := p.buildProvider(p.currentConfig(), name)
	if err != nil {
		return nil, err
	}

	p.providerFactory.Register(name, provider)
	return provider, nil
}

// SetOverlay swaps the indicator; the old one is hidden in case it was showing.
func (p *Processor) SetOverlay(indicator overlay.Overlay) {
	p.mu.Lock()
	previous := p.indicator
	p.indicator = indicator
	p.mu.Unlock()
	if previous != nil {
		previous.Hide()
	}
}

func (p *Processor) SetScreenshotCapture(capture func() ([]byte, error)) {
	p.mu.Lock()
	p.screenshot = capture
	p.mu.Unlock()
}

func (p *Processor) overlay() overlay.Overlay {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.indicator == nil {
		return overlay.Disabled{}
	}
	return p.indicator
}

// beginWithin waits for a running action to end, since a dictation already spoken should not be refused.
func (p *Processor) beginWithin(wait time.Duration) (func(), error) {
	deadline := time.After(wait)
	for {
		p.mu.Lock()
		idle, lifetime := p.idle, p.lifetimeLocked()
		p.mu.Unlock()
		if idle == nil {
			release, err := p.begin()
			if err == nil || !errors.Is(err, errBusy) {
				return release, err
			}
			continue
		}
		select {
		case <-idle:
		case <-lifetime.Done():
			return nil, ErrHalted
		case <-deadline:
			return nil, errBusy
		}
	}
}

var errBusy = errors.New("another action is already running")

// Two overlapping runs would fight over the clipboard, which each saves and restores.
func (p *Processor) begin() (func(), error) {
	p.mu.Lock()
	if p.halted {
		p.mu.Unlock()
		return nil, ErrHalted
	}
	if p.processing {
		p.mu.Unlock()
		logger.Warn("Already processing an action")
		return nil, errBusy
	}
	p.processing = true
	idle := make(chan struct{})
	p.idle = idle
	p.mu.Unlock()

	return func() {
		p.mu.Lock()
		p.processing = false
		p.idle = nil
		p.mu.Unlock()
		close(idle)
	}, nil
}

func (p *Processor) lifetimeLocked() context.Context {
	if p.lifetime == nil {
		p.lifetime, p.end = context.WithCancelCause(context.Background())
	}
	return p.lifetime
}

// bound ends ctx when the processor halts, as well as when ctx itself ends.
func (p *Processor) bound(ctx context.Context) (context.Context, func()) {
	p.mu.Lock()
	lifetime := p.lifetimeLocked()
	p.mu.Unlock()

	ctx, cancel := context.WithCancelCause(ctx)
	stop := context.AfterFunc(lifetime, func() { cancel(ErrHalted) })
	return ctx, func() {
		stop()
		cancel(nil)
	}
}

// Halt refuses new actions, cancels the running one and waits for it to give the clipboard back.
func (p *Processor) Halt() {
	p.mu.Lock()
	p.halted = true
	p.lifetimeLocked()
	p.end(ErrHalted)
	idle := p.idle
	p.mu.Unlock()

	if idle == nil {
		return
	}
	select {
	case <-idle:
	case <-time.After(haltWait):
		logger.Warn("An action did not end in time; restoring the clipboard under it")
		p.clipboardManager.Abandon()
	}
}

// Resume undoes Halt or Close, for when the copy meant to replace this one never started.
func (p *Processor) Resume() {
	if p.clipboardManager != nil {
		if err := p.clipboardManager.Reopen(); err != nil {
			logger.Error("The clipboard did not come back after the failed restart", "error", err)
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.halted = false
	p.lifetime, p.end = context.WithCancelCause(context.Background())
}

func outcomeError(outcome input.CaptureOutcome) error {
	switch outcome {
	case input.CaptureNothingSelected:
		return fmt.Errorf("no text selected")
	case input.CaptureCopyFailed:
		return fmt.Errorf("could not copy from that window - some applications block it")
	default:
		return nil
	}
}

func (p *Processor) Run(kind config.ActionKind) error {
	release, err := p.begin()
	if err != nil {
		return err
	}
	defer release()

	selectAll := kind.SelectsAll()
	logger.Info("Action started", "action", kind)

	capture := p.clipboardManager.CaptureSelection
	if selectAll {
		capture = p.clipboardManager.CaptureAll
	}

	text, outcome, err := capture()
	if err != nil {
		return err
	}
	if err := outcomeError(outcome); err != nil {
		return err
	}

	indicator := p.overlay()
	indicator.Show(overlay.Thinking)
	defer indicator.Hide()

	result, err := p.transform(text, kind)
	if err != nil {
		p.clipboardManager.Abandon()
		return err
	}

	// Reselect: a field can drop its selection meanwhile, and pasting then inserts beside the original.
	if selectAll {
		if err := input.FFISimulateSelectAll(); err != nil {
			p.clipboardManager.Abandon()
			return fmt.Errorf("failed to select all for paste: %w", err)
		}
	}

	if err := p.clipboardManager.ReplaceSelectedText(result.text, p.currentConfig().PasteShortcut()); err != nil {
		return fmt.Errorf("failed to replace text: %w", err)
	}

	p.recordHistory(kind, text, result)
	logger.Info("Action completed", "action", kind)
	return nil
}

func (p *Processor) History() *history.Store {
	return p.history
}

// Raw and final differ when the AI cleanup ran; showing both is what makes the history useful.
func (p *Processor) RecordDictation(raw, final string) {
	model := ""
	if m, ok := stt.FindModel(p.currentConfig().SpeechSettings().ModelID); ok {
		model = m.Name
	}

	p.history.Add(history.Entry{
		Kind:       history.KindDictate,
		Original:   raw,
		Result:     final,
		Model:      model,
		Characters: utf8.RuneCountInString(final),
	})
}

// Never blocks the caller: history is a convenience, not a dependency.
func (p *Processor) recordHistory(kind config.ActionKind, original string, result reply) {
	entry := history.Entry{
		Kind:       history.Kind(kind.Operation()),
		Original:   original,
		Result:     result.text,
		Provider:   result.provider,
		Model:      result.model,
		Characters: utf8.RuneCountInString(result.text),
	}
	if kind.Operation() == config.OpTranslate {
		entry.FromLang, entry.ToLang = result.pair[0], result.pair[1]
	}
	p.history.Add(entry)
}

type reply struct {
	text     string
	provider string
	model    string
	// pair is the translate languages the prompt was built with; either may be the source.
	pair [2]string
}

func (p *Processor) transform(text string, kind config.ActionKind) (reply, error) {
	cfg := p.currentConfig()
	mentioned, source := p.parseProviderMention(cfg, text)
	if strings.TrimSpace(source) == "" {
		return reply{}, fmt.Errorf("nothing to work with - the selection is empty")
	}

	// Read with the prompt, as Save may change the pair while the model answers.
	var pair [2]string
	if kind.Operation() == config.OpTranslate {
		translate := cfg.Translation()
		pair = [2]string{language.Find(translate.PrimaryLanguage).Name, language.Find(translate.SecondaryLanguage).Name}
	}

	result, err := p.complete(context.Background(), cfg, request{op: kind.Operation(), mentioned: mentioned, text: source})
	if err != nil {
		return reply{}, err
	}

	result.text = ai.CleanResponse(result.text, source)
	result.pair = pair
	if result.text == "" {
		return reply{}, fmt.Errorf("the model returned an empty result")
	}

	// Restore the selection's edge whitespace, or "word " comes back as "word" and joins the next.
	result.text = leadingWhitespace(source) + result.text + trailingWhitespace(source)
	return result, nil
}

// Question is named before it is asked, so the view can follow up on its answer.
type Question struct {
	Text    string
	ID      string
	Follows string
}

// Ask's answer is shown, not pasted, so its formatting stays.
func (p *Processor) Ask(ctx context.Context, asked Question, onText, onStatus func(string)) (string, error) {
	question := strings.TrimSpace(asked.Text)
	if question == "" {
		return "", ErrNoSpeech
	}

	cfg := p.currentConfig()
	var screenshot []byte
	if cfg.Operation(config.OpAsk).Screenshot {
		p.mu.Lock()
		capture := p.screenshot
		p.mu.Unlock()
		if capture == nil {
			return "", fmt.Errorf("screenshot capture is unavailable")
		}
		var err error
		screenshot, err = capture()
		if err != nil {
			return "", fmt.Errorf("could not capture a screenshot for Ask: %w", err)
		}
	}
	result, err := p.complete(ctx, cfg, request{
		op:       config.OpAsk,
		text:     question,
		past:     p.remembered(cfg, asked.Follows),
		tools:    askTools(cfg.Operation(config.OpAsk)),
		image:    screenshot,
		onText:   onText,
		onStatus: onStatus,
	})
	if err != nil {
		return "", err
	}

	answer := strings.TrimSpace(result.text)
	if answer == "" {
		return "", fmt.Errorf("the model returned an empty answer")
	}

	p.history.Add(history.Entry{
		ID:         asked.ID,
		Kind:       history.KindAsk,
		Follows:    asked.Follows,
		Original:   question,
		Result:     answer,
		Provider:   result.provider,
		Model:      result.model,
		Characters: utf8.RuneCountInString(answer),
	})
	return answer, nil
}

type request struct {
	op        config.Operation
	mentioned string
	text      string
	past      []ai.Turn
	tools     []tools.Tool
	image     []byte
	// onText streams the reply; without it the whole reply is waited for.
	onText   func(string)
	onStatus func(string)
}

func (p *Processor) complete(ctx context.Context, cfg *config.Config, req request) (reply, error) {
	op := req.op
	operation := cfg.Operation(op)
	trimmed := strings.TrimSpace(req.text)

	if err := checkCharacterLimit(trimmed, operation.CharacterLimit); err != nil {
		return reply{}, fmt.Errorf("%s %w - raise it in Settings > Actions > %s", limited(op), err, op.Label())
	}

	name, provider, err := p.resolveProvider(cfg, op, req.mentioned)
	if err != nil {
		return reply{}, err
	}

	ctx, unbind := p.bound(ctx)
	defer unbind()
	ctx, keepAlive, stop := untilSilent(ctx, time.Duration(operation.TimeoutSeconds)*time.Second)
	defer stop()

	logger.Info("Sending text to AI provider",
		"operation", op,
		"provider", name,
		"model", provider.Model(),
		"characters", utf8.RuneCountInString(trimmed),
		"remembered", len(req.past),
		"tools", len(req.tools),
		"streaming", req.onText != nil,
	)

	prompt := ai.Prompt{System: systemPrompt(cfg, op, operation), History: req.past, Text: trimmed, Image: req.image}
	if op == config.OpAsk {
		prompt.Context = askContext(time.Now())
	}
	answer, err := generate(ctx, provider, prompt, req, keepAlive)
	if errors.Is(context.Cause(ctx), ErrHalted) {
		return reply{}, ErrHalted
	}
	if errors.Is(context.Cause(ctx), errTimedOut) {
		return reply{}, fmt.Errorf("no reply within %ds - raise the timeout in Settings > Actions > %s",
			operation.TimeoutSeconds, op.Label())
	}
	if err != nil {
		return reply{}, err
	}
	return reply{text: answer, provider: name, model: provider.Model()}, nil
}

// untilSilent times out only on silence, so a reply still streaming (thinking too) is never cut.
func untilSilent(ctx context.Context, timeout time.Duration) (_ context.Context, keepAlive, stop func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	silence := time.AfterFunc(timeout, func() { cancel(errTimedOut) })
	keepAlive = func() { silence.Reset(timeout) }
	stop = func() {
		silence.Stop()
		cancel(nil)
	}
	return ai.WithActivity(ctx, keepAlive), keepAlive, stop
}

func generate(ctx context.Context, provider ai.Provider, prompt ai.Prompt, req request, keepAlive func()) (string, error) {
	model, canUseTools := provider.(ai.ToolUser)
	if !canUseTools || len(req.tools) == 0 {
		return provider.Stream(ctx, prompt, req.onText)
	}
	return converse(ctx, model, prompt, req.tools, req.onText, req.onStatus, keepAlive)
}

func systemPrompt(cfg *config.Config, op config.Operation, operation config.OperationConfig) string {
	template := operation.PromptOrDefault(op)
	if op != config.OpTranslate {
		return template
	}

	translate := cfg.Translation()
	return prompt.RenderTranslate(template,
		language.Find(translate.PrimaryLanguage).Name,
		language.Find(translate.SecondaryLanguage).Name,
	)
}

// A failed @mention falls back to the action's override, then the default, rather than aborting.
func (p *Processor) resolveProvider(cfg *config.Config, op config.Operation, mentioned string) (string, ai.Provider, error) {
	if mentioned != "" {
		provider, err := p.providerNamed(mentioned)
		if err == nil {
			logger.Info("Using mentioned provider", "provider", mentioned)
			return mentioned, provider, nil
		}
		logger.Warn("Mentioned provider unusable, falling back",
			"mentioned", mentioned, "error", err)
	}

	name := cfg.ProviderFor(op)
	provider, err := p.providerNamed(name)
	if err != nil {
		return "", nil, fmt.Errorf("no AI provider configured - add an API key in Settings > AI")
	}
	return name, provider, nil
}

func (p *Processor) IsProcessing() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.processing
}

// Close restores the clipboard an action was holding before freeing it.
func (p *Processor) Close() {
	p.Halt()
	p.clipboardManager.Close()
}

// Without a usable mention the text comes back untouched, so the whitespace it carried is kept.
func (p *Processor) parseProviderMention(cfg *config.Config, text string) (provider, remainder string) {
	if !cfg.ProviderMentionsEnabled() {
		return "", text
	}

	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "@") {
		return "", text
	}

	// The mention may end the line, as "@claude" written above the text it is about.
	mention, rest := trimmed, ""
	if end := strings.IndexFunc(trimmed, unicode.IsSpace); end >= 0 {
		mention, rest = trimmed[:end], trimmed[end:]
	}
	name, found := cfg.FindProvider(strings.TrimPrefix(mention, "@"))
	if !found {
		return "", text
	}

	return name, strings.TrimSpace(rest)
}

// limited names what an operation's character limit applies to.
func limited(op config.Operation) string {
	switch op {
	case config.OpAsk:
		return "your question"
	case config.OpDictate:
		return "the transcript"
	}
	return "the selection"
}

// Counts runes, not bytes: len() would halve the limit for accented text.
func checkCharacterLimit(text string, limit int) error {
	if characters := utf8.RuneCountInString(text); characters > limit {
		return fmt.Errorf("is %d characters, over the %d limit", characters, limit)
	}
	return nil
}

func leadingWhitespace(text string) string {
	return text[:len(text)-len(strings.TrimLeftFunc(text, unicode.IsSpace))]
}

func trailingWhitespace(text string) string {
	return text[len(strings.TrimRightFunc(text, unicode.IsSpace)):]
}

// SaveCurrent first so the user's clipboard survives.
func (p *Processor) InsertText(text string) error {
	if strings.TrimSpace(text) == "" {
		return nil
	}

	release, err := p.beginWithin(insertWait)
	if err != nil {
		return err
	}
	defer release()

	if err := p.clipboardManager.SaveCurrent(); err != nil {
		logger.Warn("Could not save the clipboard before dictating", "error", err)
	}
	return p.clipboardManager.ReplaceSelectedText(text, p.currentConfig().PasteShortcut())
}

// The fixed dictation prompt keeps editable action instructions from changing the task.
func (p *Processor) CleanTranscript(text string) (string, error) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "", nil
	}

	cfg := p.currentConfig()
	provider, err := p.providerNamed(cfg.ProviderFor(config.OpDictate))
	if err != nil {
		return "", fmt.Errorf("transcript cleanup unavailable: %w", err)
	}

	ctx, unbind := p.bound(context.Background())
	defer unbind()
	ctx, _, stop := untilSilent(ctx, time.Duration(config.DefaultTimeoutSeconds)*time.Second)
	defer stop()

	logger.Info("Cleaning dictated transcript",
		"provider", provider.Name(),
		"model", provider.Model(),
		"characters", utf8.RuneCountInString(trimmed),
	)

	cleaned, err := provider.Stream(ctx, ai.Prompt{System: prompt.Dictate, Text: trimmed}, nil)
	if errors.Is(context.Cause(ctx), ErrHalted) {
		return "", ErrHalted
	}
	if errors.Is(context.Cause(ctx), errTimedOut) {
		return "", fmt.Errorf("transcript cleanup got no reply within %ds", config.DefaultTimeoutSeconds)
	}
	if err != nil {
		return "", fmt.Errorf("transcript cleanup failed: %w", err)
	}

	cleaned = ai.CleanResponse(cleaned, trimmed)
	if cleaned == "" {
		return "", fmt.Errorf("transcript cleanup returned empty text")
	}
	return cleaned, nil
}

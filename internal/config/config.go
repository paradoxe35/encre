package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	locale "github.com/jeandeaual/go-locale"
	"github.com/paradoxe35/encre/internal/language"
	"github.com/paradoxe35/encre/internal/utils"
)

const (
	ProviderTypeOpenAICompatible = "openai-compatible"

	// Provider names are identifiers: JSON keys and @mention targets. Labels are for screens.
	BuiltInOpenAI     = "openai"
	BuiltInClaude     = "claude"
	BuiltInGemini     = "gemini"
	BuiltInOpenRouter = "openrouter"

	DefaultCharacterLimit = 1000
	DefaultTimeoutSeconds = 60
)

type Config struct {
	mu         sync.RWMutex
	AIProvider AIProviderConfig              `json:"ai_provider"`
	Actions    map[ActionKind]ActionConfig   `json:"actions"`
	Operations map[Operation]OperationConfig `json:"operations"`
	Translate  TranslateConfig               `json:"translate"`
	Speech     SpeechConfig                  `json:"speech"`
	Appearance AppearanceConfig              `json:"appearance"`
	AnswerCard AnswerCardConfig              `json:"answer_card"`
	Meta       MetaConfig                    `json:"meta"`

	// A selection starting with "@name" picks that provider, in every AI-backed action.
	EnableProviderMentions bool `json:"enable_provider_mentions"`

	// unsaved keeps a stand-in config from writing over a file that is still there but could not be loaded.
	unsaved error

	// Paste only matters on Linux: macOS always pastes with Cmd+V.
	Paste PasteShortcut `json:"paste_shortcut"`
}

type ProviderSettings struct {
	APIKey      string  `json:"api_key"`
	BaseURL     string  `json:"base_url,omitempty"`
	Model       string  `json:"model,omitempty"`
	Temperature float64 `json:"temperature,omitempty"`
	// ProviderType is the protocol of a custom provider; built-ins carry none.
	ProviderType string `json:"provider_type,omitempty"`
	// NoAPIKey suits a model running on this machine. Absent means a key is required.
	NoAPIKey bool `json:"no_api_key,omitempty"`
	// LowReasoning asks a reasoning model to think less. Always written, as it defaults to true.
	LowReasoning bool `json:"low_reasoning"`
}

func (s ProviderSettings) RequiresAPIKey() bool {
	return !s.NoAPIKey
}

type AIProviderConfig struct {
	Provider  string                      `json:"provider"`
	Providers map[string]ProviderSettings `json:"providers"`
}

type TranslateConfig struct {
	PrimaryLanguage   string `json:"primary_language"`
	SecondaryLanguage string `json:"secondary_language"`
}

type AppearanceConfig struct {
	Theme          string `json:"theme"` // "auto" | "light" | "dark"
	StartMinimized bool   `json:"start_minimized"`
	StartOnLogin   bool   `json:"start_on_login"`
	// Absent means both on.
	Indicators *IndicatorsConfig `json:"indicators,omitempty"`
}

// Written whole, so a switch turned off stays off.
type IndicatorsConfig struct {
	Voice bool `json:"voice"`
	Text  bool `json:"text"`
}

func defaultIndicators() *IndicatorsConfig {
	return &IndicatorsConfig{Voice: true, Text: true}
}

type MetaConfig struct {
	FirstRun bool `json:"first_run"`
	// AnnouncedUpdate is the last release the user was told about; a restart must not repeat it.
	AnnouncedUpdate string `json:"announced_update,omitempty"`
}

var (
	listeners     []func(*Config)
	listenerMutex sync.RWMutex
)

const APP_ID = "me.pngwasi.encre"

func ConfigPath() string {
	return utils.AppHomeDir("config.json")
}

func Default() *Config {
	return &Config{
		AIProvider: AIProviderConfig{
			Provider:  BuiltInOpenAI,
			Providers: defaultProviders(),
		},
		Actions:                DefaultActions(),
		Operations:             DefaultOperations(),
		Translate:              defaultTranslate(),
		Speech:                 defaultSpeech(),
		Appearance:             defaultAppearance(),
		Meta:                   MetaConfig{FirstRun: true},
		EnableProviderMentions: true,
		Paste:                  PasteStandard,
	}
}

// Cheapest models: a correction is a small job, and a new user should not have to pick one first.
func defaultProviders() map[string]ProviderSettings {
	return map[string]ProviderSettings{
		"openai": {
			BaseURL:      "https://api.openai.com/v1",
			Model:        "gpt-6-luna",
			Temperature:  1.0,
			LowReasoning: true,
		},
		"claude": {
			BaseURL:      "https://api.anthropic.com",
			Model:        "claude-haiku-4-5",
			Temperature:  1.0,
			LowReasoning: true,
		},
		"gemini": {
			BaseURL:      "https://generativelanguage.googleapis.com",
			Model:        "gemini-3.1-flash-lite",
			Temperature:  1.0,
			LowReasoning: true,
		},
		"openrouter": {
			BaseURL:      "https://openrouter.ai/api/v1",
			Model:        "openai/gpt-6-luna",
			Temperature:  1.0,
			LowReasoning: true,
		},
	}
}

func defaultAppearance() AppearanceConfig {
	return AppearanceConfig{
		Theme:          "auto",
		StartMinimized: false,
		StartOnLogin:   false,
		Indicators:     defaultIndicators(),
	}
}

func Load() (*Config, error) {
	configDir := filepath.Dir(ConfigPath())
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return nil, fmt.Errorf("failed to create config directory: %w", err)
	}

	if _, err := os.Stat(ConfigPath()); os.IsNotExist(err) {
		cfg := Default()
		if err := cfg.write(); err != nil {
			return nil, fmt.Errorf("failed to save default config: %w", err)
		}
		return cfg, nil
	}

	// Older installs wrote it world-readable. Failing to tighten it must not stop the app.
	_ = utils.MakePrivate(ConfigPath())

	data, err := os.ReadFile(ConfigPath())
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	cfg := &Config{}
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("failed to parse config: %w", setAside(err))
	}

	cfg.applyDefaults()
	// Best effort: a key left sealed the old way still opens, until the hostname changes.
	if cfg.resealLegacyKeys() {
		_ = cfg.write()
	}

	if cfg.AIProvider.Providers != nil {
		for name, settings := range cfg.AIProvider.Providers {
			if settings.Temperature == 0 {
				settings.Temperature = 1.0
				cfg.AIProvider.Providers[name] = settings
			}
		}
	}

	return cfg, nil
}

// setAside keeps a config that will not parse, so the next save cannot overwrite the user's keys.
func setAside(parseErr error) error {
	backup := fmt.Sprintf("%s.corrupt-%d", ConfigPath(), time.Now().Unix())
	if err := os.Rename(ConfigPath(), backup); err != nil {
		return fmt.Errorf("%w (could not move it aside: %v)", parseErr, err)
	}
	return fmt.Errorf("%w (moved to %s)", parseErr, backup)
}

// Fallback stands in for a config Load failed on; while the file is still in place it is never overwritten.
func Fallback(loadErr error) *Config {
	cfg := Default()
	if _, err := os.Stat(ConfigPath()); !errors.Is(err, fs.ErrNotExist) {
		cfg.unsaved = fmt.Errorf("settings are not saved, so %s is kept as it is: %w", ConfigPath(), loadErr)
	}
	return cfg
}

// Saves come from several goroutines; one at a time, so the last snapshot taken is the one kept.
var writeMu sync.Mutex

// write persists without notifying, so a default config can be written during Load.
func (c *Config) write() error {
	if c.unsaved != nil {
		return c.unsaved
	}
	writeMu.Lock()
	defer writeMu.Unlock()

	c.mu.RLock()
	data, err := json.MarshalIndent(c, "", "  ")
	c.mu.RUnlock()

	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}

	// Owner only: the file carries API keys.
	if err := utils.WriteFileAtomic(ConfigPath(), data, 0o600); err != nil {
		return fmt.Errorf("failed to write config file: %w", err)
	}
	return nil
}

func (c *Config) Save() error {
	if err := c.write(); err != nil {
		return err
	}
	notifyListeners(c)
	return nil
}

func RegisterListener(listener func(*Config)) {
	listenerMutex.Lock()
	defer listenerMutex.Unlock()
	listeners = append(listeners, listener)
}

func notifyListeners(cfg *Config) {
	listenerMutex.RLock()
	defer listenerMutex.RUnlock()

	for _, listener := range listeners {
		go listener(cfg)
	}
}

func (c *Config) GetProviderSettings(provider string) ProviderSettings {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.AIProvider.Providers == nil {
		return ProviderSettings{}
	}

	settings, ok := c.AIProvider.Providers[provider]
	if !ok {
		return defaultProviders()[provider]
	}

	if settings.Temperature == 0 {
		settings.Temperature = 1.0
	}

	return settings
}

func (c *Config) SetProviderSettings(provider string, settings ProviderSettings) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.AIProvider.Providers == nil {
		c.AIProvider.Providers = make(map[string]ProviderSettings)
	}

	if settings.Temperature == 0 {
		settings.Temperature = 1.0
	}

	c.AIProvider.Providers[provider] = settings
}

// The UI writes these while hotkey and dictation goroutines read them, hence the mutex.

func (c *Config) Translation() TranslateConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Translate
}

func (c *Config) SetTranslation(translate TranslateConfig) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Translate = translate
}

func (c *Config) SpeechSettings() SpeechConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Speech
}

func (c *Config) SetSpeechSettings(speech SpeechConfig) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Speech = speech
}

func (c *Config) AppearanceSettings() AppearanceConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Appearance
}

func (c *Config) SetAppearanceSettings(appearance AppearanceConfig) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Appearance = appearance
}

// IndicatorSettings is never missing: a config without them gets the defaults.
func (c *Config) IndicatorSettings() IndicatorsConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.Appearance.Indicators == nil {
		return *defaultIndicators()
	}
	return *c.Appearance.Indicators
}

func (c *Config) FirstRun() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Meta.FirstRun
}

func (c *Config) SetFirstRun(first bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Meta.FirstRun = first
}

func (c *Config) AnnouncedUpdate() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Meta.AnnouncedUpdate
}

func (c *Config) SetAnnouncedUpdate(tag string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Meta.AnnouncedUpdate = tag
}

func (c *Config) ProviderMentionsEnabled() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.EnableProviderMentions
}

func (c *Config) SetProviderMentionsEnabled(enabled bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.EnableProviderMentions = enabled
}

func (c *Config) GetCurrentProvider() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.AIProvider.Provider
}

func (c *Config) SetCurrentProvider(provider string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.AIProvider.Provider = provider
}

func BuiltInProviders() []string {
	return []string{BuiltInOpenAI, BuiltInClaude, BuiltInGemini, BuiltInOpenRouter}
}

// canonicalProviderName is the built-in a name spells, in any case, or empty.
// FindProvider matches case-insensitively and returns the stored spelling.
func (c *Config) FindProvider(name string) (string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for stored := range c.AIProvider.Providers {
		if strings.EqualFold(stored, name) {
			return stored, true
		}
	}
	return "", false
}

func canonicalProviderName(name string) string {
	for _, p := range BuiltInProviders() {
		if strings.EqualFold(p, name) {
			return p
		}
	}
	return ""
}

func IsBuiltInProvider(name string) bool {
	nameLower := strings.ToLower(name)
	for _, p := range BuiltInProviders() {
		if strings.ToLower(p) == nameLower {
			return true
		}
	}
	return false
}

func (c *Config) GetAllProviderNames() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()

	names := BuiltInProviders()

	customNames := make([]string, 0)
	for name := range c.AIProvider.Providers {
		if canonicalProviderName(name) == "" {
			customNames = append(customNames, name)
		}
	}
	sort.Strings(customNames)
	names = append(names, customNames...)
	return names
}

func (c *Config) GetConfiguredProviderNames() []string {
	c.mu.RLock()
	providers := make(map[string]ProviderSettings, len(c.AIProvider.Providers))
	for name, settings := range c.AIProvider.Providers {
		providers[name] = settings
	}
	c.mu.RUnlock()

	configured := make([]string, 0, len(providers))
	for name, settings := range providers {
		if strings.TrimSpace(settings.Model) == "" || strings.TrimSpace(settings.BaseURL) == "" {
			continue
		}
		if settings.RequiresAPIKey() {
			// A key this computer cannot read is still a key: dropping the provider would reset the actions using it.
			if apiKey, err := c.GetAPIKey(name); err == nil && strings.TrimSpace(apiKey) == "" {
				continue
			}
		}
		configured = append(configured, name)
	}

	sort.SliceStable(configured, func(i, j int) bool {
		leftBuiltIn := IsBuiltInProvider(configured[i])
		rightBuiltIn := IsBuiltInProvider(configured[j])
		if leftBuiltIn != rightBuiltIn {
			return leftBuiltIn
		}
		return strings.ToLower(configured[i]) < strings.ToLower(configured[j])
	})
	return configured
}

func isValidProviderName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

func (c *Config) AddCustomProvider(name string, settings ProviderSettings) error {
	if name == "" {
		return fmt.Errorf("provider name cannot be empty")
	}
	if !isValidProviderName(name) {
		return fmt.Errorf("provider name can only contain letters, numbers, hyphens, and underscores")
	}
	if IsBuiltInProvider(name) {
		return fmt.Errorf("cannot use built-in provider name: %s", name)
	}
	// Actions list "Default" for the current provider, so a provider by that name could never be picked.
	if strings.EqualFold(name, "default") {
		return fmt.Errorf("%q is reserved for the current provider", name)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.AIProvider.Providers == nil {
		c.AIProvider.Providers = make(map[string]ProviderSettings)
	}

	nameLower := strings.ToLower(name)
	for existingName := range c.AIProvider.Providers {
		if strings.ToLower(existingName) == nameLower {
			return fmt.Errorf("provider with name '%s' already exists", existingName)
		}
	}

	c.AIProvider.Providers[name] = settings
	return nil
}

func (c *Config) DeleteCustomProvider(name string) error {
	if IsBuiltInProvider(name) {
		return fmt.Errorf("cannot delete built-in provider: %s", name)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if _, exists := c.AIProvider.Providers[name]; !exists {
		return fmt.Errorf("provider '%s' not found", name)
	}

	delete(c.AIProvider.Providers, name)

	if c.AIProvider.Provider == name {
		c.AIProvider.Provider = BuiltInOpenAI
	}

	return nil
}

// A custom provider is any configured one that is not built in; the name decides.
func (c *Config) IsCustomProvider(name string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()

	_, exists := c.AIProvider.Providers[name]
	return exists && canonicalProviderName(name) == ""
}

func defaultTranslate() TranslateConfig {
	primary, secondary := language.Defaults(osLocale())
	return TranslateConfig{PrimaryLanguage: primary, SecondaryLanguage: secondary}
}

func osLocale() string {
	tag, err := locale.GetLocale()
	if err != nil {
		return "en"
	}
	return strings.ReplaceAll(tag, "_", "-")
}

// A hand-edited partial config still starts, not with zero-valued hotkeys and limits.
func (c *Config) applyDefaults() {
	if c.Actions == nil {
		c.Actions = DefaultActions()
	} else {
		// A saved empty hotkey is one the user cleared, so only a missing action gets the defaults.
		defaults := DefaultActions()
		for _, kind := range ActionOrder {
			if _, ok := c.Actions[kind]; !ok {
				c.Actions[kind] = defaults[kind]
			}
		}
	}

	if c.Operations == nil {
		c.Operations = DefaultOperations()
	} else {
		for _, op := range OperationOrder {
			c.Operations[op] = c.operationLocked(op)
		}
	}

	if c.Translate.PrimaryLanguage == "" || c.Translate.SecondaryLanguage == "" {
		c.Translate = defaultTranslate()
	}
	if c.Appearance.Indicators == nil {
		c.Appearance.Indicators = defaultIndicators()
	}
	if c.Appearance.Theme == "" {
		c.Appearance.Theme = defaultAppearance().Theme
	}
	if c.Speech.Engine == "" {
		c.Speech.Engine = defaultSpeech().Engine
	}
	if c.Paste == "" {
		c.Paste = PasteStandard
	}
	c.normaliseProviders()
}

// normaliseProviders folds a built-in stored under another spelling into the built-in.
func (c *Config) normaliseProviders() {
	renamed := map[string]string{}
	for name, settings := range c.AIProvider.Providers {
		canonical := canonicalProviderName(name)
		if canonical == "" {
			continue
		}

		settings.ProviderType = ""
		if canonical != name {
			delete(c.AIProvider.Providers, name)
			if _, taken := c.AIProvider.Providers[canonical]; taken {
				continue
			}
			renamed[name] = canonical
		}
		c.AIProvider.Providers[canonical] = settings
	}

	if to, ok := renamed[c.AIProvider.Provider]; ok {
		c.AIProvider.Provider = to
	}
	for op, operation := range c.Operations {
		if to, ok := renamed[operation.ProviderID]; ok {
			operation.ProviderID = to
			c.Operations[op] = operation
		}
	}
}

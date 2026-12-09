package ui

import (
	"testing"

	"github.com/paradoxe35/encre/internal/config"
	"github.com/paradoxe35/encre/internal/testhome"
)

// A restart reads the file back: what Save wrote must give back the key that was typed.
func TestASavedAPIKeySurvivesARestart(t *testing.T) {
	testhome.Use(t)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	w := newSettingsWindow(t, cfg)
	provider, _ := w.providerBinding.Get()
	w.apiKeyBinding.Set("sk-typed-by-the-user")
	w.markDirty()
	w.saveSettings()
	t.Logf("provider %q, status %q", provider, status(w))

	restarted, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	key, err := restarted.GetAPIKey(provider)
	if err != nil || key != "sk-typed-by-the-user" {
		t.Fatalf("after a restart the %s key is %q, %v", provider, key, err)
	}
}

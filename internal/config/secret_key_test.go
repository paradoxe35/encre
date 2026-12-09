package config

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"runtime"
	"testing"

	"github.com/paradoxe35/encre/internal/testhome"
	"github.com/paradoxe35/encre/internal/utils"
)

// The key once came from the hostname and $USER, which macOS changes between runs of the app.
func TestAKeySurvivesTheHostnameAndUserChanging(t *testing.T) {
	testhome.Use(t)
	t.Setenv("USER", "paradox")
	sealed, err := EncryptAPIKey("sk-or-secret")
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("USER", "")
	t.Setenv("USERNAME", "")
	if got, err := DecryptAPIKey(sealed); err != nil || got != "sk-or-secret" {
		t.Fatalf("after $USER changed the key is %q, %v", got, err)
	}
}

func TestTheKeyFileIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no POSIX modes on Windows")
	}
	testhome.Use(t)
	if _, err := EncryptAPIKey("sk"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(utils.AppHomeDir(secretKeyFile))
	if err != nil || info.Mode().Perm() != 0o600 || info.Size() != 32 {
		t.Fatalf("key file %v, %v", info, err)
	}
}

// sealedTheOldWay seals as builds before the key file did: with the hostname and $USER.
func sealedTheOldWay(t *testing.T, plain string) string {
	t.Helper()
	host, _ := os.Hostname()
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s-%s-%s", host, os.Getenv("USER"), runtime.GOOS)))
	gcm, err := newGCM(sum[:])
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, []byte(plain), nil))
}

func TestAKeySealedTheOldWayIsSealedAgainOnLoad(t *testing.T) {
	testhome.Use(t)
	utils.EnsureAppHomeDir()
	t.Setenv("USER", "paradox")
	cfg := Default()
	settings := cfg.GetProviderSettings(BuiltInOpenRouter)
	settings.APIKey = sealedTheOldWay(t, "sk-or-old")
	cfg.SetProviderSettings(BuiltInOpenRouter, settings)
	speech := cfg.SpeechSettings()
	speech.RemoteAPIKey = sealedTheOldWay(t, "sk-speech-old")
	cfg.SetSpeechSettings(speech)
	if err := cfg.write(); err != nil {
		t.Fatal(err)
	}

	loaded, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("USER", "someone-else")
	if got, err := loaded.GetAPIKey(BuiltInOpenRouter); err != nil || got != "sk-or-old" {
		t.Errorf("the provider key is %q, %v once the old derivation no longer matches", got, err)
	}
	if got, err := DecryptAPIKey(loaded.SpeechSettings().RemoteAPIKey); err != nil || got != "sk-speech-old" {
		t.Errorf("the speech key is %q, %v once the old derivation no longer matches", got, err)
	}

	reread, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := reread.GetAPIKey(BuiltInOpenRouter); err != nil || got != "sk-or-old" {
		t.Errorf("the resealed key was not saved: %q, %v", got, err)
	}
}

func TestAKeySealedTheOldWayStillOpensWhereItWasSealed(t *testing.T) {
	testhome.Use(t)
	t.Setenv("USER", "paradox")
	plain, legacy, err := decryptAPIKey(sealedTheOldWay(t, "sk-old"))
	if err != nil || plain != "sk-old" || !legacy {
		t.Fatalf("got %q, legacy %v, %v", plain, legacy, err)
	}
}

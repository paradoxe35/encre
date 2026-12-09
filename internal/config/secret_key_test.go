package config

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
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

// A key file that cannot be read is an error: replacing it would lose every key sealed with it.
func TestAnUnreadableKeyFileIsNeverReplaced(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs POSIX modes that bind the user")
	}
	testhome.Use(t)
	sealed, err := EncryptAPIKey("sk-keep")
	if err != nil {
		t.Fatal(err)
	}
	path := utils.AppHomeDir(secretKeyFile)
	before, _ := os.ReadFile(path)
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}

	if _, err := DecryptAPIKey(sealed); err == nil {
		t.Error("an unreadable key file still opened the key")
	}
	if _, err := EncryptAPIKey("sk-other"); err == nil {
		t.Error("a key was sealed though the key file could not be read")
	}

	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatal("the key file was replaced")
	}
	if got, err := DecryptAPIKey(sealed); err != nil || got != "sk-keep" {
		t.Fatalf("once readable again the key is %q, %v", got, err)
	}
}

func TestAKeyFileOfTheWrongSizeIsLeftAlone(t *testing.T) {
	testhome.Use(t)
	utils.EnsureAppHomeDir()
	path := utils.AppHomeDir(secretKeyFile)
	if err := os.WriteFile(path, []byte("edited\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := EncryptAPIKey("sk"); err == nil {
		t.Error("sealed with a key file that holds no key")
	}
	if got, _ := os.ReadFile(path); string(got) != "edited\n" {
		t.Fatalf("the key file became %q", got)
	}
}

// Another copy of Encre may make the key first; this one then uses it.
func TestAKeyFileAnotherCopyMadeIsUsed(t *testing.T) {
	testhome.Use(t)
	utils.EnsureAppHomeDir()
	theirs := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, theirs); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(utils.AppHomeDir(secretKeyFile), theirs, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := secretKey(); err != nil || string(got) != string(theirs) {
		t.Fatalf("got a different key, %v", err)
	}
	if _, err := createSecretKey(utils.AppHomeDir(secretKeyFile), make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(utils.AppHomeDir(secretKeyFile)); string(got) != string(theirs) {
		t.Fatal("creating the key replaced the one another copy made")
	}
}

// Re-entering a key cannot help while the key file itself is the trouble, so that is said instead.
func TestAKeyFileThatCannotBeUsedIsNamed(t *testing.T) {
	testhome.Use(t)
	if err := KeyFileProblem(); err != nil {
		t.Fatalf("no key file yet reported %v", err)
	}
	if _, err := EncryptAPIKey("sk"); err != nil {
		t.Fatal(err)
	}
	if err := KeyFileProblem(); err != nil {
		t.Fatalf("a good key file reported %v", err)
	}
	if err := os.WriteFile(utils.AppHomeDir(secretKeyFile), []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := KeyFileProblem(); err == nil || !strings.Contains(err.Error(), secretKeyFile) {
		t.Fatalf("a broken key file reported %v", err)
	}
}

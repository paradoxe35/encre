package config

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/paradoxe35/encre/internal/utils"
)

// secretKeyFile holds the random key API keys are sealed with, made on first use. The key used to
// come from the hostname and $USER, and macOS changes the one and leaves the other unset when the
// app is not started from a shell, so saved keys stopped opening.
const secretKeyFile = "secret.key"

var secretMu sync.Mutex

// secretKey is read from disk each time: tests and the app each point HOME at their own directory.
func secretKey() ([]byte, error) {
	secretMu.Lock()
	defer secretMu.Unlock()

	path := utils.AppHomeDir(secretKeyFile)
	if key, err := os.ReadFile(path); err == nil && len(key) == 32 {
		return key, nil
	}
	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := utils.WriteFileAtomic(path, key, 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

// legacyKeys are what the key used to be derived from, in every form the hostname and the user
// name take on macOS, Linux and Windows, so a key sealed by an older build still opens.
func legacyKeys() [][]byte {
	host, _ := os.Hostname()
	hosts := []string{host, strings.TrimSuffix(host, ".local")}
	if !strings.HasSuffix(host, ".local") {
		hosts = append(hosts, host+".local")
	}
	users := []string{os.Getenv("USER"), os.Getenv("USERNAME"), ""}
	if current, err := user.Current(); err == nil {
		users = append(users, current.Username, filepath.Base(current.Username))
	}

	seen := map[string]bool{}
	var keys [][]byte
	for _, h := range hosts {
		for _, u := range users {
			id := fmt.Sprintf("%s-%s-%s", h, u, runtime.GOOS)
			if seen[id] {
				continue
			}
			seen[id] = true
			sum := sha256.Sum256([]byte(id))
			keys = append(keys, sum[:])
		}
	}
	return keys
}

func EncryptAPIKey(apiKey string) (string, error) {
	if apiKey == "" {
		return "", nil
	}

	key, err := secretKey()
	if err != nil {
		return "", fmt.Errorf("failed to read the encryption key: %w", err)
	}
	gcm, err := newGCM(key)
	if err != nil {
		return "", err
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("failed to generate nonce: %w", err)
	}

	ciphertext := gcm.Seal(nonce, nonce, []byte(apiKey), nil)
	return base64.StdEncoding.EncodeToString(ciphertext), nil
}

func DecryptAPIKey(encryptedKey string) (string, error) {
	plain, _, err := decryptAPIKey(encryptedKey)
	return plain, err
}

// decryptAPIKey also reports whether the key was sealed the old way and is worth sealing again.
func decryptAPIKey(encryptedKey string) (plain string, legacy bool, err error) {
	if encryptedKey == "" {
		return "", false, nil
	}

	ciphertext, err := base64.StdEncoding.DecodeString(encryptedKey)
	if err != nil {
		return "", false, fmt.Errorf("failed to decode ciphertext: %w", err)
	}

	if key, err := secretKey(); err == nil {
		if plain, err := open(key, ciphertext); err == nil {
			return plain, false, nil
		}
	}
	for _, key := range legacyKeys() {
		if plain, err := open(key, ciphertext); err == nil {
			return plain, true, nil
		}
	}
	return "", false, errors.New("failed to decrypt: sealed with a key this computer does not have")
}

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("failed to create cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("failed to create GCM: %w", err)
	}
	return gcm, nil
}

func open(key, ciphertext []byte) (string, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return "", err
	}
	if len(ciphertext) < gcm.NonceSize() {
		return "", errors.New("ciphertext too short")
	}
	nonce, sealed := ciphertext[:gcm.NonceSize()], ciphertext[gcm.NonceSize():]
	plaintext, err := gcm.Open(nil, nonce, sealed, nil)
	if err != nil {
		return "", err
	}
	return string(plaintext), nil
}

// resealLegacyKeys seals again with the stored key every key an older build sealed with the
// hostname, so it keeps opening once the hostname changes. It reports whether any was.
func (c *Config) resealLegacyKeys() bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	reseal := func(stored string) (string, bool) {
		plain, legacy, err := decryptAPIKey(stored)
		if err != nil || !legacy {
			return stored, false
		}
		sealed, err := EncryptAPIKey(plain)
		if err != nil {
			return stored, false
		}
		return sealed, true
	}

	changed := false
	for name, settings := range c.AIProvider.Providers {
		if sealed, ok := reseal(settings.APIKey); ok {
			settings.APIKey = sealed
			c.AIProvider.Providers[name] = settings
			changed = true
		}
	}
	if sealed, ok := reseal(c.Speech.RemoteAPIKey); ok {
		c.Speech.RemoteAPIKey = sealed
		changed = true
	}
	return changed
}

// EncryptAPIKey writes standard base64 of a 12-byte nonce, the key, and a 16-byte tag.
func LooksEncrypted(stored string) bool {
	raw, err := base64.StdEncoding.DecodeString(stored)
	return err == nil && len(raw) > 12+16
}

// Memory only: saving would publish a config the caller is still applying.
func (c *Config) SetAPIKey(provider, apiKey string) error {
	encrypted, err := EncryptAPIKey(apiKey)
	if err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.AIProvider.Providers == nil {
		c.AIProvider.Providers = make(map[string]ProviderSettings)
	}

	settings := c.AIProvider.Providers[provider]
	settings.APIKey = encrypted
	c.AIProvider.Providers[provider] = settings
	return nil
}

func (c *Config) GetAPIKey(provider string) (string, error) {
	c.mu.RLock()
	encrypted := c.AIProvider.Providers[provider].APIKey
	c.mu.RUnlock()

	return DecryptAPIKey(encrypted)
}

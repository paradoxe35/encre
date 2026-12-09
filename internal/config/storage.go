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
	"io/fs"
	"os"
	"os/exec"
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
// It is made only when there is none, and never replaced: a new key would leave every key sealed
// with the old one unreadable for good, so a file that cannot be read is an error, not a reason.
func secretKey() ([]byte, error) {
	secretMu.Lock()
	defer secretMu.Unlock()

	path := utils.AppHomeDir(secretKeyFile)
	key, err := readSecretKey(path)
	if !errors.Is(err, fs.ErrNotExist) {
		return key, err
	}

	key = make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+secretKeyFile+".tmp-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(key)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, err
	}
	_ = utils.MakePrivate(tmp.Name())
	// A link, unlike a rename, refuses to replace: a second copy of Encre starting at the same
	// moment keeps the key the first one made.
	if err := os.Link(tmp.Name(), path); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return readSecretKey(path)
		}
		// Some filesystems have no links; creating it exclusively still never replaces one.
		return createSecretKey(path, key)
	}
	return key, nil
}

func createSecretKey(path string, key []byte) ([]byte, error) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return readSecretKey(path)
	}
	if err != nil {
		return nil, err
	}
	_, err = file.Write(key)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(path)
		return nil, err
	}
	return key, nil
}

// KeyFileProblem is why a key file that is there cannot be used, or nil: then keys only need
// entering again when they were sealed on another computer.
func KeyFileProblem() error {
	path := utils.AppHomeDir(secretKeyFile)
	if _, err := readSecretKey(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s cannot be read (%w); fix it and restart Encre, and the saved keys come back", path, err)
	}
	return nil
}

func readSecretKey(path string) ([]byte, error) {
	key, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("%s holds %d bytes, not a key; it is left as it is", path, len(key))
	}
	return key, nil
}

// legacyKeys are what the key used to be derived from, in every form the hostname and the user
// name take on macOS, Linux and Windows, so a key sealed by an older build still opens.
func legacyKeys() [][]byte {
	host, _ := os.Hostname()
	var hosts []string
	for _, name := range append([]string{host}, otherHostnames()...) {
		if name == "" {
			continue
		}
		hosts = append(hosts, name, strings.TrimSuffix(name, ".local"))
		if !strings.HasSuffix(name, ".local") {
			hosts = append(hosts, name+".local")
		}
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

// macOS keeps several names besides the one the network last gave it, and the hostname a key
// was sealed under was often one of them.
var otherHostnames = sync.OnceValue(func() []string {
	if runtime.GOOS != "darwin" {
		return nil
	}
	var names []string
	for _, kind := range []string{"LocalHostName", "HostName", "ComputerName"} {
		out, err := exec.Command("scutil", "--get", kind).Output()
		name := strings.TrimSpace(string(out))
		if err != nil || name == "" {
			continue
		}
		names = append(names, name, strings.ReplaceAll(name, " ", "-"))
	}
	return names
})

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

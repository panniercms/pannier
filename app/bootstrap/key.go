package bootstrap

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"go.laravel.com/crypt"
)

const cipherAES256GCM = crypt.AES256GCM

// keyFromFile reads the encryption key from path, creating the file with a
// new random key the first time. Containers use it (PANNIER_KEY_FILE) so a
// key survives restarts on a mounted volume without being baked into an
// image or committed to a repository.
func keyFromFile(path string, cipher crypt.Cipher) string {
	data, err := os.ReadFile(path)
	if err == nil {
		return strings.TrimSpace(string(data))
	}
	if !errors.Is(err, fs.ErrNotExist) {
		panic("bootstrap: read PANNIER_KEY_FILE: " + err.Error())
	}
	key := crypt.GenerateKey(cipher)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		panic("bootstrap: create PANNIER_KEY_FILE directory: " + err.Error())
	}
	if err := os.WriteFile(path, []byte(key+"\n"), 0o600); err != nil {
		panic("bootstrap: write PANNIER_KEY_FILE: " + err.Error())
	}
	return key
}

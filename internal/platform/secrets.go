package platform

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/zalando/go-keyring"
)

const KeyringService = "amb-local-setup-hub"

// ErrSecretNotFound is returned when a requested secret is missing.
var ErrSecretNotFound = errors.New("secret not found")

// SecretStore abstracts the OS keychain so tests can swap an in-memory store.
type SecretStore interface {
	Set(key, value string) error
	Get(key string) (string, error)
	Delete(key string) error
}

type keyringStore struct {
	service string
}

// NewSecretStore returns a cross-platform OS keychain-backed SecretStore.
func NewSecretStore() SecretStore {
	return &keyringStore{service: KeyringService}
}

func (k *keyringStore) Set(key, value string) error {
	if strings.TrimSpace(key) == "" {
		return fmt.Errorf("secret key cannot be empty")
	}
	return keyring.Set(k.service, key, value)
}

func (k *keyringStore) Get(key string) (string, error) {
	val, err := keyring.Get(k.service, key)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrSecretNotFound
	}
	return val, err
}

func (k *keyringStore) Delete(key string) error {
	err := keyring.Delete(k.service, key)
	if errors.Is(err, keyring.ErrNotFound) {
		return ErrSecretNotFound
	}
	return err
}

// MemorySecretStore is an in-memory SecretStore for tests.
type MemorySecretStore struct {
	values map[string]string
}

func NewMemorySecretStore() *MemorySecretStore {
	return &MemorySecretStore{values: map[string]string{}}
}

func (m *MemorySecretStore) Set(key, value string) error {
	m.values[key] = value
	return nil
}

func (m *MemorySecretStore) Get(key string) (string, error) {
	v, ok := m.values[key]
	if !ok {
		return "", ErrSecretNotFound
	}
	return v, nil
}

func (m *MemorySecretStore) Delete(key string) error {
	if _, ok := m.values[key]; !ok {
		return ErrSecretNotFound
	}
	delete(m.values, key)
	return nil
}

var secretRefPattern = regexp.MustCompile(`\$\{secret:([A-Za-z0-9_.-]+)\}`)

// ResolveSecretRefs expands ${secret:KEY} placeholders using the SecretStore.
// Plaintext secrets are never written back to config files.
func ResolveSecretRefs(input string, store SecretStore) (string, error) {
	if store == nil || !strings.Contains(input, "${secret:") {
		return input, nil
	}
	var resolveErr error
	out := secretRefPattern.ReplaceAllStringFunc(input, func(match string) string {
		if resolveErr != nil {
			return match
		}
		sub := secretRefPattern.FindStringSubmatch(match)
		if len(sub) != 2 {
			return match
		}
		val, err := store.Get(sub[1])
		if err != nil {
			resolveErr = fmt.Errorf("secret %q: %w", sub[1], err)
			return match
		}
		return val
	})
	if resolveErr != nil {
		return "", resolveErr
	}
	return out, nil
}

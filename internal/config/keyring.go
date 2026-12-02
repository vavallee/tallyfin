package config

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"
)

// keyIDPattern bounds a key id: it is stored with every ciphertext.
var keyIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

const keyBytes = 32 // AES-256

// parseKeyring reads "id:base64-key[,id:base64-key...]", active key first.
// Errors name entries by position or id, never by key material.
func parseKeyring(name, raw string) (Keyring, error) {
	var ring Keyring
	for i, entry := range strings.Split(raw, ",") {
		key, err := parseKey(name, i+1, strings.TrimSpace(entry))
		if err != nil {
			return Keyring{}, err
		}
		if err := ring.add(name, key); err != nil {
			return Keyring{}, err
		}
	}
	return ring, nil
}

func parseKey(name string, position int, entry string) (Key, error) {
	if entry == "" {
		return Key{}, fmt.Errorf("%s entry %d is empty", name, position)
	}
	id, encoded, ok := strings.Cut(entry, ":")
	if !ok {
		return Key{}, fmt.Errorf(`%s entry %d must be "id:base64-key"`, name, position)
	}
	if !keyIDPattern.MatchString(id) {
		return Key{}, fmt.Errorf("%s entry %d has an invalid id; use 1 to 32 of A-Z a-z 0-9 _ -", name, position)
	}
	material, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return Key{}, fmt.Errorf("%s key %s must be base64", name, id)
	}
	if len(material) != keyBytes {
		return Key{}, fmt.Errorf("%s key %s must decode to %d bytes; generate one with: openssl rand -base64 32", name, id, keyBytes)
	}
	return Key{ID: id, Material: Secret{material}}, nil
}

func (k *Keyring) add(name string, key Key) error {
	for _, existing := range k.keys {
		if existing.ID == key.ID {
			return fmt.Errorf("%s has the id %s twice", name, key.ID)
		}
		if bytes.Equal(existing.Material.value, key.Material.value) {
			return fmt.Errorf("%s keys %s and %s are the same key", name, existing.ID, key.ID)
		}
	}
	k.keys = append(k.keys, key)
	return nil
}

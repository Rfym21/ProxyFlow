package models

import (
	"strings"
	"testing"
)

func TestSettingsAPIKeyTransportValidation(t *testing.T) {
	for _, key := range []string{"review\x00key", "review\x01key", "review\tkey", "review\rkey", "review\nkey", "review\x7fkey", "review中文key", "reviewékey", " leading", "trailing ", "", strings.Repeat("a", 4097)} {
		cfg := DefaultSettings()
		cfg.APIKey = key
		if err := cfg.Validate(); err == nil {
			t.Errorf("untransportable key accepted: %q", key)
		}
	}
	for _, key := range []string{"visible-ASCII_123", "a b", "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", strings.Repeat("a", 4096)} {
		cfg := DefaultSettings()
		cfg.APIKey = key
		if err := cfg.Validate(); err != nil {
			t.Errorf("valid header key rejected: %q: %v", key, err)
		}
	}
}

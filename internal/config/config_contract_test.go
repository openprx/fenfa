package config

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestConfigExampleMatchesConfigStruct(t *testing.T) {
	examplePath := filepath.Join("..", "..", "docs", "config.example.json")
	raw, err := os.ReadFile(examplePath)
	if err != nil {
		t.Fatalf("read config.example.json: %v", err)
	}

	// Strict unmarshal rejects unknown/stale keys.
	var cfg Config
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		t.Fatalf("config.example.json contains invalid or unknown fields: %v", err)
	}

	// Ensure every non-deprecated server/auth JSON key in Config is present in config.example.json.
	var rawMap map[string]map[string]any
	if err := json.Unmarshal(raw, &rawMap); err != nil {
		t.Fatalf("unmarshal raw map: %v", err)
	}
	deprecated := map[string]bool{"base_url": true}
	checkSection := func(section string, structType reflect.Type) {
		secMap := rawMap[section]
		for i := 0; i < structType.NumField(); i++ {
			tag := strings.Split(structType.Field(i).Tag.Get("json"), ",")[0]
			if tag == "" || tag == "-" || deprecated[tag] {
				continue
			}
			if _, ok := secMap[tag]; !ok {
				t.Errorf("docs/config.example.json missing %s.%s", section, tag)
			}
		}
	}
	checkSection("server", reflect.TypeOf(cfg.Server))
	checkSection("auth", reflect.TypeOf(cfg.Auth))
}

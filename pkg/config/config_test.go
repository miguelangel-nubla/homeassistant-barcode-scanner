package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testKey = "px7tsbK3C7bpXHr2OevEV2ZMg/FrNBw2+O2pNPbedtA="

const minimalScannerYAML = `
esphome:
  encryption_key: "` + testKey + `"
scanners:
  test_scanner:
    name: "Test Scanner"
    identification:
      vendor_id: 0x60e
      product_id: 0x16c7
    termination_char: "enter"
`

func loadConfigFromString(t *testing.T, content string) (*Config, error) {
	t.Helper()

	tempFile := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(tempFile, []byte(content), 0o600); err != nil {
		t.Fatalf("failed to create temp config file: %v", err)
	}
	return LoadConfig(tempFile)
}

func mustLoadConfig(t *testing.T, content string) *Config {
	t.Helper()

	cfg, err := loadConfigFromString(t, content)
	if err != nil {
		t.Fatalf("LoadConfig() error: %v", err)
	}
	return cfg
}

func TestLoadConfig_Defaults(t *testing.T) {
	cfg := mustLoadConfig(t, minimalScannerYAML)

	if cfg.ESPHome.Port != DefaultPort {
		t.Errorf("expected default port %d, got %d", DefaultPort, cfg.ESPHome.Port)
	}
	if cfg.ESPHome.MDNS == nil || !*cfg.ESPHome.MDNS {
		t.Error("expected mDNS to be on by default")
	}
	if key, err := cfg.ESPHome.Key(); err != nil || len(key) != 32 {
		t.Errorf("expected a 32 byte key, got %d bytes, error %v", len(key), err)
	}
	if cfg.HomeAssistant.InstanceID == "" {
		t.Error("expected instance ID to default to hostname")
	}
	if cfg.Logging.Level != "info" || cfg.Logging.Format != "text" {
		t.Errorf("expected default logging info/text, got %s/%s", cfg.Logging.Level, cfg.Logging.Format)
	}
}

func TestLoadConfig_ESPHome(t *testing.T) {
	const scanners = "scanners:\n  gun:\n    identification: {vendor_id: 1, product_id: 2}\n" +
		"    keyboard: {termination_char: enter}\n"
	tests := []struct {
		name    string
		config  string
		wantErr string
	}{
		{"no key", "", "encryption_key is required"},
		{"short key", "esphome: {encryption_key: aGVsbG8=}\n", "32 bytes"},
		{"not base64", "esphome: {encryption_key: '!'}\n", "32 bytes"},
		{"bad port", "esphome: {port: 70000, encryption_key: " + testKey + "}\n", "esphome.port"},
		{"instance id without a name", "homeassistant: {instance_id: '___'}\nesphome: {encryption_key: " + testKey + "}\n", "instance_id"},
		{"old mqtt section", "mqtt: {broker_url: 'mqtt://localhost'}\n", "mqtt section is gone"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadConfigFromString(t, tt.config+scanners)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("expected error with %q, got %v", tt.wantErr, err)
			}
		})
	}
}

func TestLoadConfig_EncryptionKeyFile(t *testing.T) {
	const scanners = "scanners:\n  gun:\n    identification: {vendor_id: 1, product_id: 2}\n" +
		"    keyboard: {termination_char: enter}\n"
	keyFile := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(keyFile, []byte(testKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := mustLoadConfig(t, "esphome: {encryption_key_file: "+keyFile+"}\n"+scanners)
	if cfg.ESPHome.EncryptionKey != testKey {
		t.Errorf("expected the key of the file, got %q", cfg.ESPHome.EncryptionKey)
	}

	for config, wantErr := range map[string]string{
		"esphome: {encryption_key_file: " + keyFile + ", encryption_key: " + testKey + "}\n": "one or the other",
		"esphome: {encryption_key_file: " + keyFile + ".missing}\n":                          "encryption_key_file",
	} {
		if _, err := loadConfigFromString(t, config+scanners); err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Errorf("expected error with %q, got %v", wantErr, err)
		}
	}
}

func TestLoadConfig_ScannerIDDerivedFromMapKey(t *testing.T) {
	cfg := mustLoadConfig(t, minimalScannerYAML)

	scanner := cfg.Scanners["test_scanner"]
	if scanner.ID != "test_scanner" {
		t.Errorf("expected scanner ID 'test_scanner' from map key, got %q", scanner.ID)
	}
}

func TestLoadConfig_KeyboardLayoutDefaultIsPersisted(t *testing.T) {
	cfg := mustLoadConfig(t, minimalScannerYAML)

	scanner := cfg.Scanners["test_scanner"]
	if scanner.Keyboard.Layout != DefaultKeyboardLayout {
		t.Errorf("expected default keyboard layout %q persisted in config map, got %q",
			DefaultKeyboardLayout, scanner.Keyboard.Layout)
	}
}

func TestLoadConfig_ScannerOptionsAreNormalized(t *testing.T) {
	cfg := mustLoadConfig(t, `
esphome: {encryption_key: "`+testKey+`"}
scanners:
  test_scanner:
    identification:
      vendor_id: 0x60e
      product_id: 0x16c7
    termination_char: "ENTER"
    keyboard_layout: "ES"
`)

	scanner := cfg.Scanners["test_scanner"]
	if scanner.Keyboard.TerminationChar != "enter" {
		t.Errorf("expected termination char normalized to 'enter', got %q", scanner.Keyboard.TerminationChar)
	}
	if scanner.Keyboard.Layout != "es" {
		t.Errorf("expected keyboard layout normalized to 'es', got %q", scanner.Keyboard.Layout)
	}
}

func TestLoadConfig_UnknownKeyboardLayoutRejected(t *testing.T) {
	_, err := loadConfigFromString(t, `
esphome: {encryption_key: "`+testKey+`"}
scanners:
  test_scanner:
    identification:
      vendor_id: 0x60e
      product_id: 0x16c7
    termination_char: "enter"
    keyboard_layout: "klingon"
`)

	if err == nil || !strings.Contains(err.Error(), "keyboard.layout") {
		t.Errorf("expected keyboard layout validation error, got: %v", err)
	}
}

func TestLoadConfig_NoScannersRejected(t *testing.T) {
	_, err := loadConfigFromString(t, `
esphome:
  encryption_key: "`+testKey+`"
`)

	if err == nil || !strings.Contains(err.Error(), "scanner") {
		t.Errorf("expected error for missing scanners, got: %v", err)
	}
}

func TestLoadConfig_MissingFile(t *testing.T) {
	_, err := LoadConfig(filepath.Join(t.TempDir(), "does-not-exist.yaml"))
	if err == nil {
		t.Error("expected error for missing config file")
	}
}

func TestLoadConfig_MalformedYAML(t *testing.T) {
	_, err := loadConfigFromString(t, "scanners: [not: valid")
	if err == nil {
		t.Error("expected error for malformed YAML")
	}
}

func TestValidateTerminationChar(t *testing.T) {
	tests := []struct {
		name        string
		termChar    string
		expectError bool
	}{
		{"Valid enter", "enter", false},
		{"Valid tab", "tab", false},
		{"Valid none", "none", false},
		{"Invalid char", "invalid", true},
		{"Empty string", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			keyboard := &KeyboardConfig{Layout: "us", TerminationChar: tt.termChar}
			err := keyboard.validate("test")

			if tt.expectError && err == nil {
				t.Errorf("expected error for termination char %q", tt.termChar)
			}
			if !tt.expectError && err != nil {
				t.Errorf("expected no error for termination char %q, got: %v", tt.termChar, err)
			}
		})
	}
}

func TestValidateScannerIdentification(t *testing.T) {
	tests := []struct {
		name        string
		vendorID    uint16
		productID   uint16
		expectError bool
	}{
		{"Valid IDs", 0x60e, 0x16c7, false},
		{"Zero vendor ID", 0, 0x16c7, true},
		{"Zero product ID", 0x60e, 0, true},
		{"Both zero", 0, 0, true},
	}

	config := &Config{}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scanner := &ScannerConfig{
				Identification: ScannerIdentification{
					VendorID:  tt.vendorID,
					ProductID: tt.productID,
				},
			}

			err := config.validateScannerIdentification("test", scanner)

			if tt.expectError && err == nil {
				t.Errorf("expected error for VID:PID %04x:%04x", tt.vendorID, tt.productID)
			}
			if !tt.expectError && err != nil {
				t.Errorf("expected no error for VID:PID %04x:%04x, got: %v", tt.vendorID, tt.productID, err)
			}
		})
	}
}

func TestLoadConfig_InvalidLoggingRejected(t *testing.T) {
	_, err := loadConfigFromString(t, `
logging:
  level: "verbose"
`+minimalScannerYAML)

	if err == nil || !strings.Contains(err.Error(), "logging.level") {
		t.Errorf("expected logging level validation error, got: %v", err)
	}
}

func TestLoadConfig_ProtocolOptions(t *testing.T) {
	const head = "esphome: {encryption_key: " + testKey + "}\nscanners:\n  gun:\n    identification: {vendor_id: 1, product_id: 2}\n"
	tests := []struct {
		name    string
		options string
		wantErr string
	}{
		{"keyboard section", "    keyboard: {layout: es, termination_char: tab}\n", ""},
		{"old keyboard options", "    keyboard_layout: es\n    termination_char: tab\n", ""},
		{"snapi with feedback", "    protocol: snapi\n    feedback_timeout: 6s\n", ""},
		{"old and new together", "    keyboard: {termination_char: tab}\n    keyboard_layout: es\n", "keyboard section"},
		{"keyboard section with snapi", "    protocol: snapi\n    keyboard: {layout: es}\n", "keyboard is only for"},
		{"old keyboard options with snapi", "    protocol: snapi\n    termination_char: tab\n", "keyboard section"},
		{"feedback on a keyboard", "    feedback_timeout: 6s\n    keyboard: {termination_char: tab}\n", "no feedback"},
		{"unknown protocol", "    protocol: telepathy\n", "must be one of: keyboard, snapi"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(head+tt.options), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := LoadConfig(path)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("expected error with %q, got %v", tt.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if keyboard := cfg.Scanners["gun"].Keyboard; keyboard != nil && *keyboard != (KeyboardConfig{"es", "tab"}) {
				t.Errorf("unexpected keyboard options %+v", *keyboard)
			}
		})
	}
}

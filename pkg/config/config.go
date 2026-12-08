package config

import (
	"encoding/base64"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/esphome"
	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/layouts"
	"gopkg.in/yaml.v3"
)

const (
	// DefaultPort is not ESPHome's own 6053: ESPHome devices on the same machine
	// (voice assistants and the like) have that one.
	DefaultPort           = 6056
	DefaultKeyboardLayout = layouts.Fallback

	ProtocolKeyboard = "keyboard"
	ProtocolSNAPI    = "snapi"
)

// protocols lists the valid protocols and whether their scanners can play
// feedback.
var protocols = map[string]struct{ feedback bool }{
	ProtocolKeyboard: {feedback: false},
	ProtocolSNAPI:    {feedback: true},
}

type Config struct {
	ESPHome       ESPHomeConfig            `yaml:"esphome"`
	Scanners      map[string]ScannerConfig `yaml:"scanners"`
	HomeAssistant HomeAssistantConfig      `yaml:"homeassistant"`
	Logging       LoggingConfig            `yaml:"logging"`

	// OldMQTT is the connection before 2.0. Refused, to say what replaces it.
	OldMQTT *yaml.Node `yaml:"mqtt,omitempty"`
}

// ESPHomeConfig is about the ESPHome API server Home Assistant connects to.
type ESPHomeConfig struct {
	Port int `yaml:"port"`
	// EncryptionKey is 32 random bytes in base64, as on ESPHome devices.
	EncryptionKey string `yaml:"encryption_key"`
	// EncryptionKeyFile is a file with the key, instead of EncryptionKey.
	EncryptionKeyFile string `yaml:"encryption_key_file"`
	// MDNS announces the server for Home Assistant to find it. On by default.
	MDNS *bool `yaml:"mdns"`
}

// Key returns the decoded encryption key.
func (e *ESPHomeConfig) Key() ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(e.EncryptionKey)
	if err != nil || len(key) != 32 {
		return nil, fmt.Errorf("esphome.encryption_key must be 32 bytes in base64 (make one with: openssl rand -base64 32)")
	}
	return key, nil
}

type ScannerIdentification struct {
	VendorID  uint16 `yaml:"vendor_id"`
	ProductID uint16 `yaml:"product_id"`
	Serial    string `yaml:"serial,omitempty"`
	Interface *int   `yaml:"interface,omitempty"`
}

// ScannerConfig has the options every scanner shares. Those of one protocol
// go in a section named like it.
type ScannerConfig struct {
	ID             string                `yaml:"id"`
	Name           string                `yaml:"name,omitempty"`
	Identification ScannerIdentification `yaml:"identification"`
	// Protocol is how the scanner talks over USB, see protocols.
	Protocol string `yaml:"protocol,omitempty"`
	// FeedbackTimeout turns on sounds for the result of each scan: how long to
	// wait for Home Assistant before the offline one.
	FeedbackTimeout time.Duration `yaml:"feedback_timeout,omitempty"`

	Keyboard *KeyboardConfig `yaml:"keyboard,omitempty"`

	Old *OldKeyboardConfig `yaml:",inline"`
}

// KeyboardConfig has the options of the keyboard protocol.
type KeyboardConfig struct {
	Layout          string `yaml:"layout,omitempty"`
	TerminationChar string `yaml:"termination_char,omitempty"`
}

// OldKeyboardConfig is where the keyboard options were before 1.2. Still read.
type OldKeyboardConfig struct {
	Layout          string `yaml:"keyboard_layout,omitempty"`
	TerminationChar string `yaml:"termination_char,omitempty"`
}

type HomeAssistantConfig struct {
	// InstanceID names this instance in Home Assistant. The hostname by default.
	InstanceID string `yaml:"instance_id,omitempty"`
}

type LoggingConfig struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

func LoadConfig(configPath string) (*Config, error) {
	data, err := os.ReadFile(configPath) // #nosec G304
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	config := &Config{}
	if err := yaml.Unmarshal(data, config); err != nil {
		return nil, fmt.Errorf("failed to parse config file: %w", err)
	}

	config.setDefaults()

	if err := config.validate(); err != nil {
		return nil, err
	}

	return config, nil
}

func (c *Config) setDefaults() {
	c.setESPHomeDefaults()
	c.setLoggingDefaults()
	c.normalizeScanners()
}

func (c *Config) setESPHomeDefaults() {
	if c.ESPHome.Port == 0 {
		c.ESPHome.Port = DefaultPort
	}
	if c.ESPHome.MDNS == nil {
		enabled := true
		c.ESPHome.MDNS = &enabled
	}
}

func (c *Config) setLoggingDefaults() {
	if c.Logging.Level == "" {
		c.Logging.Level = "info"
	}
	if c.Logging.Format == "" {
		c.Logging.Format = "text"
	}
}

// normalizeScanners derives scanner IDs from the map keys and normalizes
// user-facing string options, writing the results back into the map.
func (c *Config) normalizeScanners() {
	for id, scanner := range c.Scanners {
		scanner.ID = id
		scanner.Protocol = strings.ToLower(scanner.Protocol)
		if scanner.Protocol == "" {
			scanner.Protocol = ProtocolKeyboard
		}
		if scanner.Protocol == ProtocolKeyboard {
			scanner.normalizeKeyboard()
		}
		c.Scanners[id] = scanner
	}
}

func (s *ScannerConfig) normalizeKeyboard() {
	if s.Keyboard == nil {
		s.Keyboard = &KeyboardConfig{}
		if s.Old != nil {
			*s.Keyboard = KeyboardConfig(*s.Old)
			s.Old = nil
		}
	}
	s.Keyboard.TerminationChar = strings.ToLower(s.Keyboard.TerminationChar)
	s.Keyboard.Layout = strings.ToLower(s.Keyboard.Layout)
	if s.Keyboard.Layout == "" {
		s.Keyboard.Layout = DefaultKeyboardLayout
	}
}

func (c *Config) validate() error {
	if err := c.validateESPHome(); err != nil {
		return err
	}
	if err := c.validateScanners(); err != nil {
		return err
	}
	if err := c.validateHomeAssistant(); err != nil {
		return err
	}
	return c.validateLogging()
}

func (c *Config) validateESPHome() error {
	if c.OldMQTT != nil {
		return fmt.Errorf("the mqtt section is gone: since 2.0 Home Assistant connects to this program " +
			"with its ESPHome integration, see the esphome section in the README")
	}
	if c.ESPHome.Port < 1 || c.ESPHome.Port > 65535 {
		return fmt.Errorf("esphome.port must be between 1 and 65535 (got %d)", c.ESPHome.Port)
	}
	if c.ESPHome.EncryptionKeyFile != "" {
		if c.ESPHome.EncryptionKey != "" {
			return fmt.Errorf("esphome.encryption_key and esphome.encryption_key_file are one or the other")
		}
		key, err := os.ReadFile(c.ESPHome.EncryptionKeyFile)
		if err != nil {
			return fmt.Errorf("esphome.encryption_key_file: %w", err)
		}
		c.ESPHome.EncryptionKey = strings.TrimSpace(string(key))
	}
	if c.ESPHome.EncryptionKey == "" {
		return fmt.Errorf("esphome.encryption_key is required (make one with: openssl rand -base64 32)")
	}
	_, err := c.ESPHome.Key()
	return err
}

func (c *Config) validateScanners() error {
	if len(c.Scanners) == 0 {
		return fmt.Errorf("at least one scanner must be configured")
	}

	for id, scanner := range c.Scanners {
		if err := c.validateScannerIdentification(id, &scanner); err != nil {
			return err
		}
		if err := c.validateProtocol(id, &scanner); err != nil {
			return err
		}
	}
	return nil
}

func (c *Config) validateScannerIdentification(id string, scanner *ScannerConfig) error {
	if scanner.Identification.VendorID == 0 {
		return fmt.Errorf("scanners[%s].identification.vendor_id is required", id)
	}
	if scanner.Identification.ProductID == 0 {
		return fmt.Errorf("scanners[%s].identification.product_id is required", id)
	}
	return nil
}

func (c *Config) validateProtocol(id string, scanner *ScannerConfig) error {
	protocol, known := protocols[scanner.Protocol]
	if !known {
		return fmt.Errorf("scanners[%s].protocol '%s' must be one of: %s",
			id, scanner.Protocol, strings.Join(slices.Sorted(maps.Keys(protocols)), ", "))
	}
	if scanner.FeedbackTimeout < 0 {
		return fmt.Errorf("scanners[%s].feedback_timeout must not be negative", id)
	}
	if scanner.FeedbackTimeout > 0 && !protocol.feedback {
		return fmt.Errorf("scanners[%s].feedback_timeout: protocol '%s' has no feedback", id, scanner.Protocol)
	}

	// Left over only when there was no place for them.
	if scanner.Old != nil {
		return fmt.Errorf("scanners[%s]: keyboard_layout and termination_char go in the keyboard section "+
			"(as layout and termination_char), with protocol '%s'", id, ProtocolKeyboard)
	}
	if scanner.Protocol == ProtocolKeyboard {
		return scanner.Keyboard.validate(id)
	}
	if scanner.Keyboard != nil {
		return fmt.Errorf("scanners[%s].keyboard is only for protocol '%s'", id, ProtocolKeyboard)
	}
	return nil
}

func (k *KeyboardConfig) validate(id string) error {
	validTermChars := []string{"enter", "tab", "none"}
	if !slices.Contains(validTermChars, k.TerminationChar) {
		return fmt.Errorf("scanners[%s].keyboard.termination_char '%s' must be one of: %s",
			id, k.TerminationChar, strings.Join(validTermChars, ", "))
	}

	availableLayouts, err := layouts.GetAvailableLayouts()
	if err != nil {
		return fmt.Errorf("failed to scan available keyboard layouts: %w", err)
	}
	if !slices.Contains(availableLayouts, k.Layout) {
		return fmt.Errorf("scanners[%s].keyboard.layout '%s' is not available. Available layouts: %s",
			id, k.Layout, strings.Join(availableLayouts, ", "))
	}
	return nil
}

func (c *Config) validateHomeAssistant() error {
	if c.HomeAssistant.InstanceID == "" {
		hostname, err := os.Hostname()
		if err != nil {
			return fmt.Errorf("failed to get hostname for instance_id: %w", err)
		}
		c.HomeAssistant.InstanceID = hostname
	}
	if esphome.NodeName(c.HomeAssistant.InstanceID) == "" {
		return fmt.Errorf("homeassistant.instance_id '%s' needs a letter or a digit", c.HomeAssistant.InstanceID)
	}

	return nil
}

func (c *Config) validateLogging() error {
	validLogLevels := []string{"debug", "info", "warn", "warning", "error", "fatal", "panic"}
	logLevel := strings.ToLower(c.Logging.Level)
	if !slices.Contains(validLogLevels, logLevel) {
		return fmt.Errorf("logging.level '%s' must be one of: %s",
			c.Logging.Level, strings.Join(validLogLevels, ", "))
	}

	validLogFormats := []string{"text", "json"}
	logFormat := strings.ToLower(c.Logging.Format)
	if !slices.Contains(validLogFormats, logFormat) {
		return fmt.Errorf("logging.format '%s' must be one of: %s",
			c.Logging.Format, strings.Join(validLogFormats, ", "))
	}

	return nil
}

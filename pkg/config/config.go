package config

import (
	"fmt"
	"maps"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/layouts"
	"gopkg.in/yaml.v3"
)

const (
	DefaultQoS            = byte(1)
	DefaultKeepAlive      = 60
	DefaultBrokerURL      = "mqtt://localhost:1883"
	DefaultClientID       = "ha-barcode-bridge"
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
	MQTT          MQTTConfig               `yaml:"mqtt"`
	Scanners      map[string]ScannerConfig `yaml:"scanners"`
	HomeAssistant HomeAssistantConfig      `yaml:"homeassistant"`
	Logging       LoggingConfig            `yaml:"logging"`
}

type MQTTConfig struct {
	BrokerURL string `yaml:"broker_url"`
	Username  string `yaml:"username,omitempty"`
	Password  string `yaml:"password,omitempty"`
	ClientID  string `yaml:"client_id"`
	// QoS is a pointer so an explicit `qos: 0` can be distinguished from an
	// absent key (which defaults to 1).
	QoS                *byte `yaml:"qos"`
	KeepAlive          int   `yaml:"keep_alive"`
	InsecureSkipVerify bool  `yaml:"insecure_skip_verify"`
}

// GetQoS returns the configured QoS level, defaulting to 1 when unset.
func (m *MQTTConfig) GetQoS() byte {
	if m.QoS == nil {
		return DefaultQoS
	}
	return *m.QoS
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
	DiscoveryPrefix string `yaml:"discovery_prefix"`
	InstanceID      string `yaml:"instance_id,omitempty"` // Unique identifier for this instance
}

type LoggingConfig struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

func (m *MQTTConfig) IsSecure() bool {
	return strings.HasPrefix(m.BrokerURL, "mqtts://") || strings.HasPrefix(m.BrokerURL, "wss://")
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
	c.setMQTTDefaults()
	c.setHomeAssistantDefaults()
	c.setLoggingDefaults()
	c.normalizeScanners()
}

func (c *Config) setMQTTDefaults() {
	if c.MQTT.BrokerURL == "" {
		c.MQTT.BrokerURL = DefaultBrokerURL
	}
	if c.MQTT.ClientID == "" {
		c.MQTT.ClientID = DefaultClientID
	}
	if c.MQTT.QoS == nil {
		qos := DefaultQoS
		c.MQTT.QoS = &qos
	}
	if c.MQTT.KeepAlive == 0 {
		c.MQTT.KeepAlive = DefaultKeepAlive
	}
}

func (c *Config) setHomeAssistantDefaults() {
	if c.HomeAssistant.DiscoveryPrefix == "" {
		c.HomeAssistant.DiscoveryPrefix = "homeassistant"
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
	if err := c.validateMQTT(); err != nil {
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

func (c *Config) validateMQTT() error {
	if c.MQTT.BrokerURL == "" {
		return fmt.Errorf("mqtt.broker_url is required")
	}

	if _, err := url.Parse(c.MQTT.BrokerURL); err != nil {
		return fmt.Errorf("invalid mqtt.broker_url '%s': %w", c.MQTT.BrokerURL, err)
	}

	validSchemes := []string{"mqtt://", "mqtts://", "ws://", "wss://"}
	for _, scheme := range validSchemes {
		if strings.HasPrefix(c.MQTT.BrokerURL, scheme) {
			return c.validateMQTTParams()
		}
	}

	return fmt.Errorf("mqtt.broker_url '%s' must use one of: %s", c.MQTT.BrokerURL, strings.Join(validSchemes, ", "))
}

func (c *Config) validateMQTTParams() error {
	if c.MQTT.GetQoS() > 2 {
		return fmt.Errorf("mqtt.qos must be 0, 1, or 2 (got %d)", c.MQTT.GetQoS())
	}
	if c.MQTT.KeepAlive < 10 {
		return fmt.Errorf("mqtt.keep_alive must be at least 10 seconds (got %d)", c.MQTT.KeepAlive)
	}
	return nil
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
	if c.HomeAssistant.DiscoveryPrefix == "" {
		return fmt.Errorf("homeassistant.discovery_prefix is required")
	}

	if c.HomeAssistant.InstanceID == "" {
		hostname, err := os.Hostname()
		if err != nil {
			return fmt.Errorf("failed to get hostname for instance_id: %w", err)
		}
		c.HomeAssistant.InstanceID = hostname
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

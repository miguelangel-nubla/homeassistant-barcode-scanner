package homeassistant

import (
	"encoding/json"
	"fmt"
)

// ScanEventType is the only event type of a scanner's event entity.
const ScanEventType = "scan"

const (
	connectedOn  = "ON"
	connectedOff = "OFF"
)

// EventConfig is the MQTT discovery config of a scanner's event entity.
type EventConfig struct {
	Name             string               `json:"name"`
	DefaultEntityID  string               `json:"default_entity_id"`
	UniqueID         string               `json:"unique_id"`
	StateTopic       string               `json:"state_topic"`
	EventTypes       []string             `json:"event_types"`
	Availability     []AvailabilityConfig `json:"availability"`
	AvailabilityMode string               `json:"availability_mode"`
	Device           *DeviceInfo          `json:"device"`
	Icon             string               `json:"icon"`
}

// BinarySensorConfig is the MQTT discovery config of a scanner's connected
// sensor. It has no name: Home Assistant takes it from the device class.
type BinarySensorConfig struct {
	DefaultEntityID string               `json:"default_entity_id"`
	UniqueID        string               `json:"unique_id"`
	StateTopic      string               `json:"state_topic"`
	DeviceClass     string               `json:"device_class"`
	Availability    []AvailabilityConfig `json:"availability"`
	Device          *DeviceInfo          `json:"device"`
	EntityCategory  string               `json:"entity_category"`
}

// ScanEvent is the payload of one scan.
type ScanEvent struct {
	EventType string `json:"event_type"`
	Barcode   string `json:"barcode"`
	ScanID    uint64 `json:"scan_id"`
}

func (integration *Integration) generateObjectID(scannerID string) string {
	return fmt.Sprintf("%s_%s", integration.config.InstanceID, scannerID)
}

func (integration *Integration) scannerAvailabilityTopic(scannerID string) string {
	return fmt.Sprintf("%s/sensor/%s/availability",
		integration.config.DiscoveryPrefix, integration.generateScannerDeviceID(scannerID))
}

func (integration *Integration) scanEventTopic(scannerID, suffix string) string {
	return fmt.Sprintf("%s/event/%s/%s",
		integration.config.DiscoveryPrefix, integration.generateScannerDeviceID(scannerID), suffix)
}

func (integration *Integration) connectedTopic(scannerID, suffix string) string {
	return fmt.Sprintf("%s/binary_sensor/%s-connected/%s",
		integration.config.DiscoveryPrefix, integration.generateScannerDeviceID(scannerID), suffix)
}

func (integration *Integration) publishScanEventDiscoveryConfig(scannerID string) error {
	scanner, exists := integration.scanners[scannerID]
	if !exists {
		return fmt.Errorf("scanner %s not found", scannerID)
	}

	return integration.publishConfig(integration.scanEventTopic(scannerID, "config"), EventConfig{
		Name:            "Scan",
		DefaultEntityID: "event." + integration.generateObjectID(scannerID),
		UniqueID:        integration.generateScannerDeviceID(scannerID) + "-scan",
		StateTopic:      integration.scanEventTopic(scannerID, "state"),
		EventTypes:      []string{ScanEventType},
		Availability: []AvailabilityConfig{
			{Topic: integration.scannerAvailabilityTopic(scannerID)},
			{Topic: integration.GenerateBridgeAvailabilityTopic()},
		},
		AvailabilityMode: "all",
		Device:           scanner.DeviceInfo,
		Icon:             "mdi:barcode-scan",
	})
}

func (integration *Integration) publishConnectedDiscoveryConfig(scannerID string) error {
	scanner, exists := integration.scanners[scannerID]
	if !exists {
		return fmt.Errorf("scanner %s not found", scannerID)
	}

	return integration.publishConfig(integration.connectedTopic(scannerID, "config"), BinarySensorConfig{
		DefaultEntityID: "binary_sensor." + integration.generateObjectID(scannerID) + "_connected",
		UniqueID:        integration.generateScannerDeviceID(scannerID) + "-connected",
		StateTopic:      integration.connectedTopic(scannerID, "state"),
		DeviceClass:     "connectivity",
		Availability:    []AvailabilityConfig{{Topic: integration.GenerateBridgeAvailabilityTopic()}},
		Device:          scanner.DeviceInfo,
		EntityCategory:  entityCategoryDiagnostic,
	})
}

// NotifyConfig is the MQTT discovery config of a scanner's feedback entity.
type NotifyConfig struct {
	Name             string               `json:"name"`
	DefaultEntityID  string               `json:"default_entity_id"`
	UniqueID         string               `json:"unique_id"`
	CommandTopic     string               `json:"command_topic"`
	Availability     []AvailabilityConfig `json:"availability"`
	AvailabilityMode string               `json:"availability_mode"`
	Device           *DeviceInfo          `json:"device"`
	Icon             string               `json:"icon"`
}

func (integration *Integration) feedbackTopic(scannerID string) string {
	return fmt.Sprintf("%s/sensor/%s/feedback",
		integration.config.DiscoveryPrefix, integration.generateScannerDeviceID(scannerID))
}

func (integration *Integration) hasFeedback(scannerID string) bool {
	scannerConfig := integration.scannerConfigs[scannerID]
	return scannerConfig != nil && scannerConfig.FeedbackTimeout > 0
}

// publishFeedbackDiscoveryConfig publishes the notify entity automations send
// a scan's result to, or removes it from a scanner without feedback.
func (integration *Integration) publishFeedbackDiscoveryConfig(scannerID string) error {
	scanner, exists := integration.scanners[scannerID]
	if !exists {
		return fmt.Errorf("scanner %s not found", scannerID)
	}

	topic := fmt.Sprintf("%s/notify/%s/config",
		integration.config.DiscoveryPrefix, integration.generateScannerDeviceID(scannerID))
	if !integration.hasFeedback(scannerID) {
		return integration.mqtt.Publish(topic, "", true)
	}

	return integration.publishConfig(topic, NotifyConfig{
		Name:            "Feedback",
		DefaultEntityID: "notify." + integration.generateObjectID(scannerID) + "_feedback",
		UniqueID:        integration.generateScannerDeviceID(scannerID) + "-feedback",
		CommandTopic:    integration.feedbackTopic(scannerID),
		Availability: []AvailabilityConfig{
			{Topic: integration.scannerAvailabilityTopic(scannerID)},
			{Topic: integration.GenerateBridgeAvailabilityTopic()},
		},
		AvailabilityMode: "all",
		Device:           scanner.DeviceInfo,
		Icon:             "mdi:volume-high",
	})
}

func (integration *Integration) publishConfig(topic string, discoveryConfig any) error {
	configJSON, err := json.Marshal(discoveryConfig)
	if err != nil {
		return fmt.Errorf("failed to marshal discovery config: %w", err)
	}
	return integration.mqtt.Publish(topic, string(configJSON), true)
}

// publishScannerConnection publishes whether a configured scanner is plugged
// in, including scanners not seen since the program started.
func (integration *Integration) publishScannerConnection(scannerID string) error {
	availability, connected := StatusOffline, connectedOff
	if scanner, exists := integration.scanners[scannerID]; exists && scanner.Connected {
		availability, connected = statusOnline, connectedOn
	}

	if err := integration.mqtt.Publish(integration.scannerAvailabilityTopic(scannerID), availability, true); err != nil {
		return err
	}
	return integration.mqtt.Publish(integration.connectedTopic(scannerID, "state"), connected, true)
}

// publishScanEvent sends a scan at most once: a scan delivered twice or after
// an outage would make automations act on a barcode nobody just scanned.
func (integration *Integration) publishScanEvent(scannerID, barcode string, scanID uint64) error {
	payload, err := json.Marshal(ScanEvent{EventType: ScanEventType, Barcode: barcode, ScanID: scanID})
	if err != nil {
		return fmt.Errorf("failed to marshal scan event: %w", err)
	}
	return integration.mqtt.PublishOnce(integration.scanEventTopic(scannerID, "state"), string(payload))
}

// removeLegacySensors clears what versions before 1.0 retained for the barcode
// and health sensors, which makes Home Assistant remove them.
func (integration *Integration) removeLegacySensors(scannerID string) {
	base := fmt.Sprintf("%s/sensor/%s", integration.config.DiscoveryPrefix, integration.generateScannerDeviceID(scannerID))
	for _, suffix := range []string{"/config", "-health/config", "-health/state", "-health/attributes"} {
		if err := integration.mqtt.Publish(base+suffix, "", true); err != nil {
			integration.logger.WithField("scanner_id", scannerID).WithError(err).Error("Failed to remove old sensors")
			return
		}
	}
}

package homeassistant

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/karalabe/hid"
	"github.com/sirupsen/logrus"

	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/config"
)

const (
	StatusOffline = "offline"
	statusOnline  = "online"

	entityCategoryDiagnostic = "diagnostic"

	// Relative to the "~" topic of a discovery config.
	relativeStateTopic      = "~/state"
	relativeAttributesTopic = "~/attributes"
)

// MQTTPublisher is the part of the MQTT client the integration depends on.
// *mqtt.Client satisfies it; tests use a fake.
type MQTTPublisher interface {
	Publish(topic, payload string, retain bool) error
	// PublishOnce delivers a message now or never: not retained, not resent.
	PublishOnce(topic, payload string) error
	IsConnected() bool
	// Subscribe receives new messages of a topic, not retained ones.
	Subscribe(topic string, handler func(payload string)) error
	SetOnConnectCallback(func())
	SetOnDisconnectCallback(func())
}

type DeviceInfo struct {
	Identifiers  []string `json:"identifiers"`
	Name         string   `json:"name"`
	Model        string   `json:"model,omitempty"`
	Manufacturer string   `json:"manufacturer,omitempty"`
	SWVersion    string   `json:"sw_version,omitempty"`
	ViaDevice    string   `json:"via_device,omitempty"`
}

type AvailabilityConfig struct {
	Topic string `json:"topic"`
}

type SensorConfig struct {
	Name              string               `json:"name"`
	UniqueID          string               `json:"unique_id"`
	TildeTopic        string               `json:"~,omitempty"`
	StateTopic        string               `json:"state_topic"`
	AttributesTopic   string               `json:"json_attributes_topic,omitempty"`
	AvailabilityTopic string               `json:"availability_topic,omitempty"`
	Availability      []AvailabilityConfig `json:"availability,omitempty"`
	AvailabilityMode  string               `json:"availability_mode,omitempty"`
	Device            *DeviceInfo          `json:"device,omitempty"`
	Icon              string               `json:"icon,omitempty"`
	ForceUpdate       bool                 `json:"force_update,omitempty"`
	EntityCategory    string               `json:"entity_category,omitempty"`
}

type Integration struct {
	mqtt             MQTTPublisher
	config           *config.HomeAssistantConfig
	logger           *logrus.Logger
	version          string
	bridgeDeviceInfo *DeviceInfo
	bridgeEntities   *BridgeEntityManager

	// mu guards scanners and scannerConfigs. Callbacks arrive concurrently from
	// per-scanner goroutines and from the MQTT client's goroutines, so every
	// exported method takes the lock; internal helpers assume it is held.
	mu             sync.Mutex
	scanners       map[string]*ScannerDevice
	scannerConfigs map[string]*config.ScannerConfig
	onFeedback     func(scannerID, message string)

	// stopped is set while Home Assistant is known to be down. Not under mu:
	// messages arrive while handleConnect holds it.
	stopped atomic.Bool
}

type ScannerDevice struct {
	ID         string
	Name       string
	Connected  bool
	DeviceInfo *DeviceInfo
}

type bridgeTopics struct {
	ConfigTopic     string
	StateTopic      string
	AttributesTopic string
}

type BridgeEntity struct {
	EntityType       string
	Name             string
	Icon             string
	Retain           bool
	GetStatus        func(*Integration) string
	GetAttributes    func(*Integration) map[string]any
	GetShutdownState func(*Integration) string
}

type BridgeEntityManager struct {
	integration *Integration
	entities    []BridgeEntity
}

func NewIntegration(
	mqttClient MQTTPublisher,
	haConfig *config.HomeAssistantConfig,
	version string,
	logger *logrus.Logger,
) *Integration {
	integration := &Integration{
		mqtt:           mqttClient,
		config:         haConfig,
		logger:         logger,
		version:        version,
		scanners:       make(map[string]*ScannerDevice),
		scannerConfigs: make(map[string]*config.ScannerConfig),
	}

	bridgeID := generateBridgeDeviceID(integration.config)
	integration.bridgeDeviceInfo = &DeviceInfo{
		Identifiers:  []string{bridgeID},
		Name:         fmt.Sprintf("HA Barcode Bridge - %s", integration.config.InstanceID),
		Model:        "https://github.com/miguelangel-nubla/homeassistant-barcode-scanner",
		Manufacturer: "Miguel Angel Nubla",
		SWVersion:    version,
	}

	integration.bridgeEntities = &BridgeEntityManager{
		integration: integration,
		entities: []BridgeEntity{
			{
				EntityType: "diagnostics",
				Name:       "Diagnostics",
				Icon:       "mdi:stethoscope",
				Retain:     true,
				GetStatus:  (*Integration).getScannerSummaryStatus,
				GetAttributes: func(i *Integration) map[string]any {
					return map[string]any{
						"connected_scanners": i.getConnectedScannerCount(),
						"total_scanners":     len(i.scanners),
						"scanner_list":       i.getScannerList(),
					}
				},
				GetShutdownState: func(i *Integration) string { return StatusOffline },
			},
		},
	}

	return integration
}

func (bem *BridgeEntityManager) publishAllDiscoveryConfigs() error {
	for i := range bem.entities {
		entity := &bem.entities[i]
		if err := bem.integration.publishBridgeEntityDiscoveryConfig(entity.EntityType, entity.Name, entity.Icon); err != nil {
			bem.integration.logger.WithError(err).Errorf("Failed to publish %s discovery config", entity.Name)
			return err
		}
	}
	return nil
}

func (bem *BridgeEntityManager) publishAllStates() {
	for i := range bem.entities {
		if err := bem.publishEntityState(&bem.entities[i]); err != nil {
			bem.integration.logger.WithError(err).Errorf("Failed to update %s", bem.entities[i].Name)
		}
	}
}

func (bem *BridgeEntityManager) publishEntityState(entity *BridgeEntity) error {
	topics, _ := bem.integration.generateBridgeEntityTopics(entity.EntityType)
	status := entity.GetStatus(bem.integration)

	if err := bem.integration.mqtt.Publish(topics.StateTopic, status, entity.Retain); err != nil {
		return err
	}

	attributes := entity.GetAttributes(bem.integration)
	attributesJSON, err := json.Marshal(attributes)
	if err != nil {
		return fmt.Errorf("failed to marshal %s attributes: %w", entity.Name, err)
	}

	return bem.integration.mqtt.Publish(topics.AttributesTopic, string(attributesJSON), entity.Retain)
}

func (bem *BridgeEntityManager) publishOfflineStates() {
	for i := range bem.entities {
		entity := &bem.entities[i]
		topics, _ := bem.integration.generateBridgeEntityTopics(entity.EntityType)
		shutdownState := entity.GetShutdownState(bem.integration)
		if err := bem.integration.mqtt.Publish(topics.StateTopic, shutdownState, entity.Retain); err != nil {
			bem.integration.logger.WithError(err).Errorf("Failed to publish %s shutdown state", entity.Name)
		}
	}
}

func (integration *Integration) Start() error {
	integration.logger.Info("Starting Home Assistant integration")

	integration.mqtt.SetOnConnectCallback(integration.handleConnect)
	integration.mqtt.SetOnDisconnectCallback(integration.handleDisconnect)

	if integration.mqtt.IsConnected() {
		integration.handleConnect()
	}

	return nil
}

func (integration *Integration) Stop() error {
	integration.logger.Info("Stopping Home Assistant integration")

	integration.mu.Lock()
	defer integration.mu.Unlock()

	if integration.mqtt.IsConnected() {
		for scannerID, scanner := range integration.scanners {
			scanner.Connected = false
			if err := integration.publishScannerConnection(scannerID); err != nil {
				integration.logger.WithField("scanner_id", scannerID).WithError(err).Error("Failed to publish offline status")
			}
		}

		if err := integration.publishBridgeAvailability(StatusOffline); err != nil {
			integration.logger.WithError(err).Error("Failed to publish bridge offline status")
		}

		integration.bridgeEntities.publishOfflineStates()
	}

	return nil
}

func (integration *Integration) AddScanner(scannerID, scannerName string, scannerConfig *config.ScannerConfig) {
	integration.logger.Debugf("Registering scanner configuration: %s", scannerID)

	integration.mu.Lock()
	defer integration.mu.Unlock()

	integration.scannerConfigs[scannerID] = scannerConfig
	integration.logger.Debugf("Stored config for scanner %s, will create HA device when hardware connects", scannerID)
}

func (integration *Integration) SetScannerDeviceInfo(scannerID string, deviceInfo *hid.DeviceInfo) {
	integration.mu.Lock()
	defer integration.mu.Unlock()

	if _, exists := integration.scannerConfigs[scannerID]; !exists {
		integration.logger.Errorf("Scanner config %s not found, cannot create HA device", scannerID)
		return
	}

	displayName := strings.TrimSpace(deviceInfo.Manufacturer)
	if deviceInfo.Product != "" {
		if displayName != "" {
			displayName = fmt.Sprintf("%s %s", displayName, strings.TrimSpace(deviceInfo.Product))
		} else {
			displayName = strings.TrimSpace(deviceInfo.Product)
		}
	}

	if displayName == "" {
		displayName = fmt.Sprintf("Scanner %s", scannerID)
	}

	bridgeID := generateBridgeDeviceID(integration.config)
	scannerDeviceID := integration.generateScannerDeviceID(scannerID)

	scanner := &ScannerDevice{
		ID:   scannerID,
		Name: displayName,
		DeviceInfo: &DeviceInfo{
			Identifiers:  []string{scannerDeviceID},
			Name:         displayName,
			Model:        strings.TrimSpace(deviceInfo.Product),
			Manufacturer: strings.TrimSpace(deviceInfo.Manufacturer),
			ViaDevice:    bridgeID,
		},
	}

	integration.scanners[scannerID] = scanner

	integration.logger.Infof("Created HA device for scanner %s: %s %s (VID:PID %04x:%04x)",
		scannerID, deviceInfo.Manufacturer, deviceInfo.Product, deviceInfo.VendorID, deviceInfo.ProductID)

	if integration.mqtt.IsConnected() {
		if err := integration.publishScannerConnection(scannerID); err != nil {
			integration.logger.Errorf("Failed to publish initial connection for scanner %s: %v", scannerID, err)
		}

		if err := integration.publishScanEventDiscoveryConfig(scannerID); err != nil {
			integration.logger.Errorf("Failed to publish scan event discovery config for scanner %s: %v", scannerID, err)
		}
		if err := integration.publishConnectedDiscoveryConfig(scannerID); err != nil {
			integration.logger.Errorf("Failed to publish connected discovery config for scanner %s: %v", scannerID, err)
		}
		if err := integration.publishFeedbackDiscoveryConfig(scannerID); err != nil {
			integration.logger.Errorf("Failed to publish feedback discovery config for scanner %s: %v", scannerID, err)
		}
	}
}

func (integration *Integration) SetScannerConnected(scannerID string, connected bool) error {
	integration.mu.Lock()
	defer integration.mu.Unlock()

	scanner, exists := integration.scanners[scannerID]
	if !exists {
		return fmt.Errorf("scanner %s not found", scannerID)
	}

	scanner.Connected = connected

	if err := integration.publishScannerConnection(scannerID); err != nil {
		return err
	}

	integration.bridgeEntities.publishAllStates()
	return nil
}

// SetOnFeedbackCallback sets what receives the messages sent to the scanners'
// feedback entities. Call it before Start.
func (integration *Integration) SetOnFeedbackCallback(callback func(scannerID, message string)) {
	integration.mu.Lock()
	defer integration.mu.Unlock()
	integration.onFeedback = callback
}

// PublishBarcode sends a scan. scanID goes with it, for the answer to name it.
func (integration *Integration) PublishBarcode(scannerID, barcode string, scanID uint64) error {
	integration.mu.Lock()
	defer integration.mu.Unlock()

	if _, exists := integration.scanners[scannerID]; !exists {
		return fmt.Errorf("scanner %s not found", scannerID)
	}

	if !integration.mqtt.IsConnected() {
		return fmt.Errorf("MQTT not connected")
	}

	// The person hears that it wasn't done, so it must not be.
	if integration.hasFeedback(scannerID) && integration.stopped.Load() {
		return fmt.Errorf("home assistant is down")
	}

	return integration.publishScanEvent(scannerID, barcode, scanID)
}

func (integration *Integration) GenerateBridgeAvailabilityTopic() string {
	return GenerateBridgeAvailabilityTopic(integration.config)
}

func GenerateBridgeAvailabilityTopic(haConfig *config.HomeAssistantConfig) string {
	bridgeID := generateBridgeDeviceID(haConfig)
	return fmt.Sprintf("%s/sensor/%s/availability", haConfig.DiscoveryPrefix, bridgeID)
}

func generateBridgeDeviceID(haConfig *config.HomeAssistantConfig) string {
	return fmt.Sprintf("ha-barcode-bridge-%s", haConfig.InstanceID)
}

func (integration *Integration) generateScannerDeviceID(scannerID string) string {
	bridgeID := generateBridgeDeviceID(integration.config)
	return fmt.Sprintf("%s-scanner-%s", bridgeID, scannerID)
}

func (integration *Integration) getScannerSummaryStatus() string {
	connectedCount := integration.getConnectedScannerCount()
	totalCount := len(integration.scanners)

	if connectedCount == 0 {
		return StatusOffline
	}
	if connectedCount == totalCount {
		return statusOnline
	}
	return "partial"
}

func (integration *Integration) handleConnect() {
	integration.logger.Info("MQTT connected, publishing bridge availability and discovery configs")

	integration.mu.Lock()
	defer integration.mu.Unlock()

	if err := integration.bridgeEntities.publishAllDiscoveryConfigs(); err != nil {
		integration.logger.WithError(err).Error("Failed to publish bridge entity discovery configs")
	}

	for scannerID := range integration.scanners {
		if err := integration.publishScanEventDiscoveryConfig(scannerID); err != nil {
			integration.logger.WithField("scanner_id", scannerID).WithError(err).Error("Failed to publish scan event discovery config")
		}
		if err := integration.publishConnectedDiscoveryConfig(scannerID); err != nil {
			integration.logger.WithField("scanner_id", scannerID).WithError(err).Error("Failed to publish connected discovery config")
		}
		if err := integration.publishFeedbackDiscoveryConfig(scannerID); err != nil {
			integration.logger.WithField("scanner_id", scannerID).WithError(err).Error("Failed to publish feedback discovery config")
		}
	}

	integration.watchHomeAssistant()

	// Scanners may have been plugged or unplugged while MQTT was down, or while
	// this program was not running: replace whatever the broker has retained.
	for scannerID := range integration.scannerConfigs {
		integration.removeLegacySensors(scannerID)
		if integration.hasFeedback(scannerID) && integration.onFeedback != nil {
			onFeedback := integration.onFeedback
			if err := integration.mqtt.Subscribe(integration.feedbackTopic(scannerID), func(message string) {
				onFeedback(scannerID, message)
			}); err != nil {
				integration.logger.WithField("scanner_id", scannerID).WithError(err).Error("Failed to subscribe to feedback")
			}
		}
		if err := integration.publishScannerConnection(scannerID); err != nil {
			integration.logger.WithField("scanner_id", scannerID).WithError(err).Error("Failed to publish scanner connection")
		}
	}

	if err := integration.publishBridgeAvailability(statusOnline); err != nil {
		integration.logger.WithError(err).Error("Failed to publish bridge availability")
	}

	integration.bridgeEntities.publishAllStates()
}

// watchHomeAssistant follows Home Assistant's own status messages, for
// scanners with feedback. Until one arrives it counts as running: it may have
// come back while MQTT was down.
func (integration *Integration) watchHomeAssistant() {
	integration.stopped.Store(false)

	for scannerID := range integration.scannerConfigs {
		if !integration.hasFeedback(scannerID) {
			continue
		}
		err := integration.mqtt.Subscribe(integration.config.DiscoveryPrefix+"/status", func(status string) {
			integration.logger.Infof("Home Assistant is %s", status)
			integration.stopped.Store(status == StatusOffline)
		})
		if err != nil {
			integration.logger.WithError(err).Warn("Failed to subscribe to Home Assistant's status")
		}
		return
	}
}

func (integration *Integration) handleDisconnect() {
	integration.logger.Warn("MQTT disconnected")
}

func (integration *Integration) publishBridgeAvailability(status string) error {
	topic := integration.GenerateBridgeAvailabilityTopic()
	return integration.mqtt.Publish(topic, status, true)
}

func (integration *Integration) generateBridgeEntityTopics(entityType string) (topics *bridgeTopics, baseTopic string) {
	bridgeID := generateBridgeDeviceID(integration.config)
	entityID := fmt.Sprintf("%s-%s", bridgeID, entityType)
	baseTopic = fmt.Sprintf("%s/sensor/%s", integration.config.DiscoveryPrefix, entityID)

	topics = &bridgeTopics{
		ConfigTopic:     fmt.Sprintf("%s/config", baseTopic),
		StateTopic:      fmt.Sprintf("%s/state", baseTopic),
		AttributesTopic: fmt.Sprintf("%s/attributes", baseTopic),
	}

	return
}

func (integration *Integration) publishBridgeEntityDiscoveryConfig(entityType, name, icon string) error {
	topics, baseTopic := integration.generateBridgeEntityTopics(entityType)
	bridgeID := generateBridgeDeviceID(integration.config)
	entityID := fmt.Sprintf("%s-%s", bridgeID, entityType)

	sensorConfig := SensorConfig{
		Name:            name,
		UniqueID:        entityID,
		TildeTopic:      baseTopic,
		StateTopic:      relativeStateTopic,
		AttributesTopic: relativeAttributesTopic,
		Availability: []AvailabilityConfig{
			{
				Topic: integration.GenerateBridgeAvailabilityTopic(),
			},
		},
		Device:         integration.bridgeDeviceInfo,
		Icon:           icon,
		ForceUpdate:    false,
		EntityCategory: entityCategoryDiagnostic,
	}

	configJSON, err := json.Marshal(sensorConfig)
	if err != nil {
		return fmt.Errorf("failed to marshal %s discovery config: %w", entityType, err)
	}

	return integration.mqtt.Publish(topics.ConfigTopic, string(configJSON), true)
}

func (integration *Integration) getScannerList() []string {
	scanners := make([]string, 0, len(integration.scanners))
	for scannerID := range integration.scanners {
		scanners = append(scanners, scannerID)
	}
	return scanners
}

func (integration *Integration) getConnectedScannerCount() int {
	count := 0
	for _, scanner := range integration.scanners {
		if scanner.Connected {
			count++
		}
	}
	return count
}

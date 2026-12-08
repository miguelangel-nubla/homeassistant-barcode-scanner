// Package homeassistant is what the scanners look like in Home Assistant: for
// each one a device with a connected sensor and, with feedback, an action;
// each scan is an event on Home Assistant's event bus.
package homeassistant

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/sirupsen/logrus"

	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/config"
	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/esphome"
)

// ScanEvent is the event fired in Home Assistant for every scan, with the data
// "scanner" (its id in the config), "barcode" and "scan_id".
const ScanEvent = "esphome.barcode_scan"

// API is the part of the ESPHome server the integration depends on.
// *esphome.Server satisfies it; tests use a fake.
type API interface {
	AddDevice(esphome.Device)
	AddBinarySensor(esphome.BinarySensor)
	AddService(esphome.Service)
	SetBinarySensor(objectID string, on bool)
	FireEvent(name string, data map[string]string) error
}

type Integration struct {
	api    API
	logger *logrus.Logger

	mu         sync.Mutex
	scanners   map[string]bool // known scanners
	onFeedback func(scannerID, result, scanID string)
}

func NewIntegration(api API, logger *logrus.Logger) *Integration {
	return &Integration{api: api, logger: logger, scanners: make(map[string]bool)}
}

func connectedObjectID(scannerID string) string { return scannerID + "_connected" }

var notSlugChars = regexp.MustCompile(`[^a-z0-9]+`)

// FeedbackAction is the name of a scanner's action. Home Assistant puts the
// device's name before it, and can only call names of a-z, 0-9 and "_".
func FeedbackAction(scannerID string) string {
	return strings.Trim(notSlugChars.ReplaceAllString(strings.ToLower(scannerID), "_"), "_") + "_feedback"
}

// AddScanner declares a scanner to Home Assistant. Call it before the API
// server starts.
func (integration *Integration) AddScanner(scannerID, scannerName string, scannerConfig *config.ScannerConfig) {
	integration.mu.Lock()
	integration.scanners[scannerID] = true
	integration.mu.Unlock()

	deviceID := esphome.Key(scannerID)
	integration.api.AddDevice(esphome.Device{ID: deviceID, Name: scannerName})
	integration.api.AddBinarySensor(esphome.BinarySensor{
		ObjectID:    connectedObjectID(scannerID),
		Name:        "Connected",
		DeviceClass: "connectivity",
		DeviceID:    deviceID,
	})

	if scannerConfig.FeedbackTimeout > 0 {
		integration.api.AddService(esphome.Service{
			Name: FeedbackAction(scannerID),
			Args: []string{"result", "scan_id"},
			Handler: func(args []string) {
				integration.mu.Lock()
				onFeedback := integration.onFeedback
				integration.mu.Unlock()
				if onFeedback != nil {
					onFeedback(scannerID, args[0], args[1])
				}
			},
		})
	}
}

func (integration *Integration) SetScannerConnected(scannerID string, connected bool) error {
	if !integration.known(scannerID) {
		return fmt.Errorf("scanner %s not found", scannerID)
	}
	integration.api.SetBinarySensor(connectedObjectID(scannerID), connected)
	return nil
}

// SetOnFeedbackCallback sets what receives the results Home Assistant sends
// with the scanners' feedback actions.
func (integration *Integration) SetOnFeedbackCallback(callback func(scannerID, result, scanID string)) {
	integration.mu.Lock()
	defer integration.mu.Unlock()
	integration.onFeedback = callback
}

// PublishBarcode sends a scan, at most once: a scan delivered twice or after
// an outage would make automations act on a barcode nobody just scanned.
// scanID goes with it, for the answer to name it.
func (integration *Integration) PublishBarcode(scannerID, barcode string, scanID uint64) error {
	if !integration.known(scannerID) {
		return fmt.Errorf("scanner %s not found", scannerID)
	}
	return integration.api.FireEvent(ScanEvent, map[string]string{
		"scanner": scannerID,
		"barcode": barcode,
		"scan_id": strconv.FormatUint(scanID, 10),
	})
}

func (integration *Integration) known(scannerID string) bool {
	integration.mu.Lock()
	defer integration.mu.Unlock()
	return integration.scanners[scannerID]
}

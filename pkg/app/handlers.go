package app

import (
	"fmt"
	"sync/atomic"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/homeassistant"
	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/scanner"
)

type EventHandlers struct {
	logger   *logrus.Logger
	feedback *Feedback
	lastScan atomic.Uint64
}

func NewEventHandlers(logger *logrus.Logger) *EventHandlers {
	return &EventHandlers{
		logger: logger,
	}
}

func (h *EventHandlers) SetupHandlers(
	services *ServiceManager,
	haManager *homeassistant.Integration,
	scannerManager *scanner.ScannerManager,
	feedbackTimeouts map[string]time.Duration,
) {
	h.feedback = NewFeedback(feedbackTimeouts, scannerManager.Signal, h.logger)
	haManager.SetOnFeedbackCallback(h.feedback.Answer)

	scannerManager.SetOnScanCallback(h.createBarcodeHandler(haManager))

	scannerManager.SetOnConnectionChangeCallback(h.createConnectionHandler(services, haManager))
}

// nextScanID returns the time in milliseconds, or the next number if taken.
// Automations can tell from it a scan that took too long to arrive.
func (h *EventHandlers) nextScanID() uint64 {
	for {
		last := h.lastScan.Load()
		next := max(last+1, uint64(time.Now().UnixMilli())) // #nosec G115 - never negative
		if h.lastScan.CompareAndSwap(last, next) {
			return next
		}
	}
}

func (h *EventHandlers) createBarcodeHandler(haManager *homeassistant.Integration) func(string, string) {
	return func(scannerID, barcode string) {
		logger := h.logger.WithFields(map[string]any{
			"scanner_id": scannerID,
			"barcode":    barcode,
			"length":     len(barcode),
		})
		logger.Info("Barcode scanned")

		scanID := h.nextScanID()
		publish := func() {
			h.publishScan(haManager, logger, scannerID, barcode, scanID)
		}

		if h.feedback.Expect(scannerID, scanID) {
			// Publishing can block while the connection is failing; the next
			// scan needs its feedback too.
			go publish()
		} else {
			publish()
		}
	}
}

func (h *EventHandlers) publishScan(
	haManager *homeassistant.Integration, logger *logrus.Entry, scannerID, barcode string, scanID uint64,
) {
	if err := haManager.PublishBarcode(scannerID, barcode, scanID); err != nil {
		logger.WithError(err).Error("Failed to publish barcode to Home Assistant")
		h.feedback.Offline(scannerID, scanID)
	}
}

func (h *EventHandlers) createConnectionHandler(
	services *ServiceManager,
	haManager *homeassistant.Integration,
) func(string, bool) {
	return func(scannerID string, connected bool) {
		logger := h.logger.WithField("scanner_id", scannerID)
		scannerManager := services.GetScannerManager()
		if scannerManager == nil {
			logger.Error("Scanner manager service not available in connection handler")
			return
		}

		if connected {
			scannerInstance := scannerManager.GetScanner(scannerID)
			if scannerInstance != nil && scannerInstance.IsConnected() {
				if deviceInfo := scannerInstance.GetConnectedDeviceInfo(); deviceInfo != nil {
					fields := map[string]any{
						"manufacturer": deviceInfo.Manufacturer,
						"product":      deviceInfo.Product,
						"vendor_id":    fmt.Sprintf("%04x", deviceInfo.VendorID),
						"product_id":   fmt.Sprintf("%04x", deviceInfo.ProductID),
						"interface":    deviceInfo.Interface,
						"serial":       deviceInfo.Serial,
					}
					logger.WithFields(fields).Info("Scanner device detected")
					haManager.SetScannerDeviceInfo(scannerID, deviceInfo)
				} else {
					logger.Warn("Scanner connected but device info unavailable")
				}
			} else {
				logger.Error("Scanner instance not found or not connected - this indicates a bug")
			}
		} else {
			logger.Warn("Scanner disconnected")
		}

		if err := haManager.SetScannerConnected(scannerID, connected); err != nil {
			logger.WithError(err).Error("Failed to update Home Assistant sensor state")
		}
	}
}

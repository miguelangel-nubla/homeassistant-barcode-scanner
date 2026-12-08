package app

import (
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/config"
	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/esphome"
	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/homeassistant"
	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/scanner"
)

// fakeAPI is Home Assistant: it keeps the events and can be down.
type fakeAPI struct {
	mu       sync.Mutex
	down     bool
	events   []map[string]string
	services []esphome.Service
}

func (f *fakeAPI) AddDevice(esphome.Device)             {}
func (f *fakeAPI) AddBinarySensor(esphome.BinarySensor) {}
func (f *fakeAPI) SetBinarySensor(string, bool)         {}
func (f *fakeAPI) AddService(service esphome.Service)   { f.services = append(f.services, service) }
func (f *fakeAPI) FireEvent(_ string, data map[string]string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return errors.New("down")
	}
	f.events = append(f.events, data)
	return nil
}

// scanAndAnswer scans on a gun with feedback and a plain one, and answers
// each event as an automation would. It returns the sounds of the gun.
func scanAndAnswer(t *testing.T, down bool) (signals []scanner.Signal, events int) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		logger := logrus.New()
		logger.SetLevel(logrus.PanicLevel)
		api := &fakeAPI{down: down}
		ha := homeassistant.NewIntegration(api, logger)
		ha.AddScanner("gun", "Gun", &config.ScannerConfig{FeedbackTimeout: 6 * time.Second})
		ha.AddScanner("plain", "Plain", &config.ScannerConfig{})

		var mu sync.Mutex
		handlers := NewEventHandlers(logger)
		handlers.feedback = NewFeedback(map[string]time.Duration{"gun": 6 * time.Second},
			func(_ string, signal scanner.Signal) error {
				mu.Lock()
				defer mu.Unlock()
				signals = append(signals, signal)
				return nil
			}, logger)
		ha.SetOnFeedbackCallback(handlers.feedback.Answer)

		scan := handlers.createBarcodeHandler(ha)
		scan("gun", "8410000012345")
		scan("plain", "111")
		synctest.Wait()

		api.mu.Lock()
		events = len(api.events)
		for _, event := range api.events {
			if event["scanner"] == "gun" {
				if event["barcode"] != "8410000012345" {
					t.Errorf("unexpected event %v", event)
				}
				api.services[0].Handler([]string{"ok", event["scan_id"]})
			}
		}
		api.mu.Unlock()

		time.Sleep(time.Minute) // past the timeout: nothing more may play
		synctest.Wait()
	})
	return signals, events
}

func TestScanIsAnswered(t *testing.T) {
	signals, events := scanAndAnswer(t, false)
	if events != 2 || !slices.Equal(signals, []scanner.Signal{scanner.SignalOK}) {
		t.Errorf("got %d events and sounds %v", events, signals)
	}
}

func TestScanWhileHomeAssistantIsDown(t *testing.T) {
	// The offline sound, at once and only for the gun with feedback.
	signals, events := scanAndAnswer(t, true)
	if events != 0 || !slices.Equal(signals, []scanner.Signal{scanner.SignalOffline}) {
		t.Errorf("got %d events and sounds %v", events, signals)
	}
}

func TestNextScanID(t *testing.T) {
	handlers := NewEventHandlers(logrus.New())
	before := uint64(time.Now().UnixMilli()) // #nosec G115
	last := uint64(0)
	for range 1000 {
		id := handlers.nextScanID()
		if id <= last || id < before {
			t.Fatalf("scan id %s after %s", strconv.FormatUint(id, 10), strconv.FormatUint(last, 10))
		}
		last = id
	}
}

package homeassistant

import (
	"maps"
	"testing"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/config"
	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/esphome"
)

type fakeAPI struct {
	devices  []esphome.Device
	sensors  []esphome.BinarySensor
	services []esphome.Service
	states   map[string]bool
	event    string
	data     map[string]string
	err      error
}

func (f *fakeAPI) AddDevice(device esphome.Device)             { f.devices = append(f.devices, device) }
func (f *fakeAPI) AddBinarySensor(sensor esphome.BinarySensor) { f.sensors = append(f.sensors, sensor) }
func (f *fakeAPI) AddService(service esphome.Service)          { f.services = append(f.services, service) }
func (f *fakeAPI) SetBinarySensor(objectID string, on bool)    { f.states[objectID] = on }
func (f *fakeAPI) FireEvent(name string, data map[string]string) error {
	f.event, f.data = name, data
	return f.err
}

func newTestIntegration() (*Integration, *fakeAPI) {
	api := &fakeAPI{states: make(map[string]bool)}
	integration := NewIntegration(api, logrus.New())
	integration.AddScanner("gun", "Kitchen", &config.ScannerConfig{FeedbackTimeout: 6 * time.Second})
	integration.AddScanner("plain", "Plain", &config.ScannerConfig{})
	return integration, api
}

func TestAddScanner(t *testing.T) {
	_, api := newTestIntegration()

	if len(api.devices) != 2 || api.devices[0].Name != "Kitchen" || api.devices[0].ID == api.devices[1].ID {
		t.Errorf("unexpected devices %+v", api.devices)
	}
	if len(api.sensors) != 2 || api.sensors[0].ObjectID != "gun_connected" || api.sensors[0].DeviceID != api.devices[0].ID {
		t.Errorf("unexpected sensors %+v", api.sensors)
	}
	// Only the scanner with feedback has the action.
	if len(api.services) != 1 || api.services[0].Name != "gun_feedback" {
		t.Errorf("unexpected services %+v", api.services)
	}
}

func TestFeedbackAction(t *testing.T) {
	integration, api := newTestIntegration()

	api.services[0].Handler([]string{"ok", "1"}) // no callback yet: ignored

	var got []string
	integration.SetOnFeedbackCallback(func(scannerID, result, scanID string) {
		got = []string{scannerID, result, scanID}
	})
	api.services[0].Handler([]string{"error", "42"})
	if len(got) != 3 || got[0] != "gun" || got[1] != "error" || got[2] != "42" {
		t.Errorf("unexpected feedback %v", got)
	}
}

func TestSetScannerConnected(t *testing.T) {
	integration, api := newTestIntegration()

	if err := integration.SetScannerConnected("gun", true); err != nil || !api.states["gun_connected"] {
		t.Errorf("expected gun connected, got %v, error %v", api.states, err)
	}
	if err := integration.SetScannerConnected("nope", true); err == nil {
		t.Error("expected an error for an unknown scanner")
	}
}

func TestPublishBarcode(t *testing.T) {
	integration, api := newTestIntegration()

	if err := integration.PublishBarcode("gun", "8410000000000", 1765200000000); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"scanner": "gun", "barcode": "8410000000000", "scan_id": "1765200000000"}
	if api.event != "esphome.barcode_scan" || !maps.Equal(api.data, want) {
		t.Errorf("unexpected event %q %v", api.event, api.data)
	}

	api.err = esphome.ErrNotConnected
	if err := integration.PublishBarcode("gun", "1", 2); err == nil {
		t.Error("expected the error of a scan not delivered")
	}
	if err := integration.PublishBarcode("nope", "1", 3); err == nil {
		t.Error("expected an error for an unknown scanner")
	}
}

func TestFeedbackActionName(t *testing.T) {
	for id, want := range map[string]string{"gun": "gun_feedback", "Kitchen-Gun.1": "kitchen_gun_1_feedback"} {
		if got := FeedbackAction(id); got != want {
			t.Errorf("FeedbackAction(%q) = %q, want %q", id, got, want)
		}
	}
}

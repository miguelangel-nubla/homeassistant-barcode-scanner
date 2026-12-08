package homeassistant

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/config"
)

const (
	eventStateTopic      = "homeassistant/event/ha-barcode-bridge-testhost-scanner-front_desk/state"
	eventConfigTopic     = "homeassistant/event/ha-barcode-bridge-testhost-scanner-front_desk/config"
	connectedStateTopic  = "homeassistant/binary_sensor/ha-barcode-bridge-testhost-scanner-front_desk-connected/state"
	connectedConfigTopic = "homeassistant/binary_sensor/ha-barcode-bridge-testhost-scanner-front_desk-connected/config"
)

func TestScanEvent_OneMessagePerScan(t *testing.T) {
	integration, publisher := newTestIntegration(t)
	_ = integration.SetScannerConnected("front_desk", true)

	barcodes := []string{"0012345678905", "0012345678905", `https://x.es/?a=1&b="ñ"`}
	for _, barcode := range barcodes {
		if err := integration.PublishBarcode("front_desk", barcode, 7); err != nil {
			t.Fatalf("PublishBarcode() error: %v", err)
		}
	}
	_ = integration.SetScannerConnected("front_desk", false)
	_ = integration.SetScannerConnected("front_desk", true)
	integration.handleConnect()
	_ = integration.Stop()

	payloads := publisher.payloadsFor(eventStateTopic)
	if len(payloads) != len(barcodes) {
		t.Fatalf("expected %d scan events and none from reconnects, got %q", len(barcodes), payloads)
	}
	for i, payload := range payloads {
		var got map[string]any
		if err := json.Unmarshal([]byte(payload), &got); err != nil {
			t.Fatalf("scan event is not valid JSON: %v", err)
		}
		// The barcode must be a JSON string: leading zeros matter.
		if got["event_type"] != "scan" || got["barcode"] != barcodes[i] {
			t.Errorf("scan %d: unexpected payload %s", i, payload)
		}
	}

	if msg, _ := publisher.lastPayload(eventStateTopic); !msg.Once || msg.Retain {
		t.Errorf("expected scans to be sent at most once and not retained, got %+v", msg)
	}
}

func TestDiscovery_EventAndConnected(t *testing.T) {
	_, publisher := newTestIntegration(t)

	for topic, want := range map[string]map[string]string{
		eventConfigTopic:     {"default_entity_id": "event.testhost_front_desk", "state_topic": eventStateTopic},
		connectedConfigTopic: {"default_entity_id": "binary_sensor.testhost_front_desk_connected", "state_topic": connectedStateTopic},
	} {
		msg, ok := publisher.lastPayload(topic)
		if !ok || !msg.Retain {
			t.Errorf("expected a retained config on %s, got %+v", topic, msg)
			continue
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(msg.Payload), &got); err != nil {
			t.Fatalf("%s: invalid JSON: %v", topic, err)
		}
		for key, value := range want {
			if got[key] != value {
				t.Errorf("%s: expected %s %q, got %v", topic, key, value, got[key])
			}
		}
	}
}

func TestReconnect_RepublishesConnection(t *testing.T) {
	integration, publisher := newTestIntegration(t)
	_ = integration.SetScannerConnected("front_desk", true)

	expect := func(availability, connected string) {
		t.Helper()
		if msg, _ := publisher.lastPayload(scannerAvailabilityTopic); msg.Payload != availability || !msg.Retain {
			t.Errorf("expected retained availability %q, got %+v", availability, msg)
		}
		if msg, _ := publisher.lastPayload(connectedStateTopic); msg.Payload != connected || !msg.Retain {
			t.Errorf("expected retained connected %q, got %+v", connected, msg)
		}
	}
	setMQTT := func(connected bool) {
		publisher.mu.Lock()
		publisher.connected = connected
		publisher.mu.Unlock()
	}
	expect("online", "ON")

	// Unplugged while MQTT is down.
	setMQTT(false)
	_ = integration.SetScannerConnected("front_desk", false)
	setMQTT(true)
	integration.handleConnect()
	expect("offline", "OFF")
}

func TestStart_UnseenScannerIsOffline(t *testing.T) {
	publisher := newFakePublisher()
	integration := NewIntegration(publisher, testHAConfig(), "1.2.3", testLogger())
	integration.AddScanner("front_desk", "Front Desk", &config.ScannerConfig{ID: "front_desk"})
	_ = integration.Start()

	if msg, _ := publisher.lastPayload(scannerAvailabilityTopic); msg.Payload != "offline" {
		t.Errorf("expected a scanner that is not plugged in to be offline, got %+v", msg)
	}
}

func TestStart_RemovesLegacySensors(t *testing.T) {
	integration, publisher := newTestIntegration(t)
	_ = integration.Start()

	for _, suffix := range []string{"/config", "-health/config", "-health/state", "-health/attributes"} {
		topic := "homeassistant/sensor/ha-barcode-bridge-testhost-scanner-front_desk" + suffix
		if msg, ok := publisher.lastPayload(topic); !ok || msg.Payload != "" || !msg.Retain {
			t.Errorf("expected %s to be cleared, got %+v", topic, msg)
		}
	}
}

func TestFeedbackEntity(t *testing.T) {
	integration, publisher := newTestIntegration(t)
	integration.scannerConfigs["front_desk"].FeedbackTimeout = time.Second

	var got []string
	integration.SetOnFeedbackCallback(func(scannerID, message string) {
		got = append(got, scannerID+":"+message)
	})
	integration.handleConnect()

	topic := integration.feedbackTopic("front_desk")
	handler := publisher.subscriptions[topic]
	if handler == nil {
		t.Fatalf("expected a subscription to %s", topic)
	}
	handler("ok 7")
	if len(got) != 1 || got[0] != "front_desk:ok 7" {
		t.Errorf("unexpected feedback %v", got)
	}

	message, found := publisher.lastPayload("homeassistant/notify/" + integration.generateScannerDeviceID("front_desk") + "/config")
	if !found || !strings.Contains(message.Payload, topic) {
		t.Errorf("expected a notify entity with topic %s, got %q", topic, message.Payload)
	}
}

func TestHomeAssistantDown(t *testing.T) {
	const statusTopic = "homeassistant/status"
	publish := func(integration *Integration) error { return integration.PublishBarcode("front_desk", "123", 1) }

	integration, publisher := newTestIntegration(t)
	integration.handleConnect()
	if publisher.subscriptions[statusTopic] != nil {
		t.Error("expected no status subscription without feedback")
	}

	integration.scannerConfigs["front_desk"].FeedbackTimeout = time.Second
	integration.handleConnect()
	status := publisher.subscriptions[statusTopic]
	if err := publish(integration); err != nil {
		t.Errorf("unknown status must count as running: %v", err)
	}

	status("offline")
	if publish(integration) == nil {
		t.Error("expected an error with Home Assistant down")
	}
	status("online")
	if err := publish(integration); err != nil {
		t.Errorf("after coming back: %v", err)
	}

	status("offline")
	integration.handleConnect()
	if err := publish(integration); err != nil {
		t.Errorf("a reconnection must forget the status: %v", err)
	}
}

// The harness of the end-to-end test: the bridge's real ESPHome server and
// Home Assistant integration, with scans and scanners plugged over a local
// HTTP control instead of USB. See tests/e2e/test_bridge.py.
package main

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/config"
	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/esphome"
	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/homeassistant"
)

func main() {
	logger := logrus.New()
	logger.SetLevel(logrus.DebugLevel)
	server := esphome.NewServer(&esphome.Config{
		Port: 16053, Key: bytes.Repeat([]byte{0x5a}, 32), Name: "bridge-e2e",
		FriendlyName: "Barcode Bridge e2e", Version: "e2e",
	}, logger)
	ha := homeassistant.NewIntegration(server, logger)
	ha.AddScanner("gun_a", "Gun A", &config.ScannerConfig{FeedbackTimeout: 6 * time.Second})
	ha.AddScanner("gun_b", "Gun B", &config.ScannerConfig{})
	var mu sync.Mutex
	var feedback []string
	ha.SetOnFeedbackCallback(func(id, result, scan string) {
		mu.Lock()
		defer mu.Unlock()
		feedback = append(feedback, id+" "+result+" "+scan)
	})
	http.HandleFunc("/feedback", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		_, _ = fmt.Fprintln(w, strings.Join(feedback, ","))
	})
	if err := server.Start(); err != nil {
		logger.Fatal(err)
	}
	http.HandleFunc("/scan", func(w http.ResponseWriter, r *http.Request) {
		err := ha.PublishBarcode(r.URL.Query().Get("scanner"), r.URL.Query().Get("barcode"), 42)
		_, _ = fmt.Fprintf(w, "%v\n", err)
	})
	http.HandleFunc("/connected", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintln(w, ha.SetScannerConnected(r.URL.Query().Get("scanner"), r.URL.Query().Get("on") == "1"))
	})
	control := &http.Server{Addr: "127.0.0.1:16080", ReadHeaderTimeout: time.Second}
	logger.Fatal(control.ListenAndServe())
}

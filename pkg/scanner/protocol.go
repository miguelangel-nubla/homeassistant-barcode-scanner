package scanner

import (
	"github.com/sirupsen/logrus"

	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/config"
)

// Signal is something to tell the person scanning. Each protocol decides how.
type Signal int

const (
	SignalOK Signal = iota
	SignalError
	SignalOffline
)

// Protocol is how a kind of scanner talks over USB HID. To support another
// one, implement it, add it to newProtocol and to the config's protocols.
type Protocol interface {
	// ProcessData handles one report from the scanner.
	ProcessData(report []byte)
	// CheckTimeout is called every few milliseconds.
	CheckTimeout()
	// Reset discards a partial scan.
	Reset()
	SetOnScanCallback(callback func(barcode string))

	// Ack returns the report to answer a report with, or nil.
	Ack(report []byte) []byte
	// SignalReport returns the report that plays a signal, or nil if the
	// scanner can't.
	SignalReport(signal Signal) []byte
}

func newProtocol(cfg *config.ScannerConfig, logger *logrus.Logger) Protocol {
	if cfg.Protocol == config.ProtocolSNAPI {
		return NewSNAPIProcessor(logger)
	}
	return NewHIDProcessor(cfg.Keyboard.TerminationChar, cfg.Keyboard.Layout, logger)
}

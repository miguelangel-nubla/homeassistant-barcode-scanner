package scanner

import (
	"encoding/binary"
	"strings"
	"unicode/utf8"

	"github.com/sirupsen/logrus"
)

// SNAPI is the protocol of Symbol/Zebra scanners in their "SNAPI" USB mode
// (05e0:1900). Unlike a keyboard, the scanner can be told to beep.
const (
	snapiInScan      = 0x22
	snapiInScanLarge = 0x26
	snapiInResponse  = 0x27

	snapiOutStatus  = 0x01
	snapiOutCommand = 0x0d

	snapiStatusSuccess = 0x01
	snapiCommandSize   = 32
)

// snapiSounds are values of the scanner's attribute 6000.
var snapiSounds = map[Signal]byte{
	SignalOK:      23, // low-high: unlike the scanner's own beep
	SignalError:   16, // two long low
	SignalOffline: 21, // slow warble
}

// SNAPIProcessor assembles scans from SNAPI reports.
type SNAPIProcessor struct {
	onScan func(string)
	logger *logrus.Logger
	data   []byte
	next   int
}

func NewSNAPIProcessor(logger *logrus.Logger) *SNAPIProcessor {
	return &SNAPIProcessor{logger: logger}
}

// SignalReport sets attribute 6000 (0x1770, type 'X') to the signal's sound.
func (p *SNAPIProcessor) SignalReport(signal Signal) []byte {
	sound, known := snapiSounds[signal]
	if !known {
		return nil
	}
	command := make([]byte, snapiCommandSize)
	copy(command, []byte{snapiOutCommand, 0x40, 0x00, 0x08, 0x00, 0x08, 0x05, 0x00, 0x17, 0x70, 'X', sound})
	return command
}

// Ack returns the acknowledgement a report needs, or nil. A scanner whose
// scan is not acknowledged reports a transmission error to the user.
func (p *SNAPIProcessor) Ack(report []byte) []byte {
	if len(report) == 0 {
		return nil
	}
	switch report[0] {
	case snapiInScan, snapiInScanLarge, snapiInResponse:
		return []byte{snapiOutStatus, report[0], snapiStatusSuccess, 0}
	}
	return nil
}

func (p *SNAPIProcessor) SetOnScanCallback(callback func(string)) {
	p.onScan = callback
}

func (p *SNAPIProcessor) ProcessData(report []byte) {
	if len(report) == 0 {
		return
	}

	// Both carry: packet count, packet index, data length, code type, data.
	var count, index, length, header int
	switch {
	case report[0] == snapiInScan && len(report) >= 6:
		count, index, length, header = int(report[1]), int(report[2]), int(report[3]), 6
	case report[0] == snapiInScanLarge && len(report) >= 8:
		count = int(binary.BigEndian.Uint16(report[1:]))
		index = int(binary.BigEndian.Uint16(report[3:]))
		length, header = int(report[5]), 8
	default:
		return
	}

	if header+length > len(report) {
		p.logger.Warn("Discarding malformed SNAPI scan")
		p.Reset()
		return
	}
	if index == 0 {
		p.Reset()
	}
	if index != p.next {
		p.logger.Warnf("Discarding incomplete SNAPI scan: got packet %d, expected %d", index, p.next)
		p.Reset()
		return
	}

	p.data = append(p.data, report[header:header+length]...)
	p.next++
	if p.next < count {
		return
	}

	barcode := strings.TrimSpace(decodeText(p.data))
	p.Reset()
	if barcode != "" && p.onScan != nil {
		p.onScan(barcode)
	}
}

// CheckTimeout does nothing: SNAPI marks the end of a scan.
func (p *SNAPIProcessor) CheckTimeout() {}

func (p *SNAPIProcessor) Reset() {
	p.data = nil
	p.next = 0
}

// decodeText reads the bytes of a barcode as UTF-8, or else as Latin-1.
func decodeText(data []byte) string {
	if utf8.Valid(data) {
		return string(data)
	}
	runes := make([]rune, len(data))
	for i, b := range data {
		runes[i] = rune(b)
	}
	return string(runes)
}

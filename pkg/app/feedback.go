package app

import (
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/scanner"
)

const (
	feedbackOK    = "ok"
	feedbackError = "error"
)

// Feedback plays the result of each scan on the scanner: what Home Assistant
// answers, or the offline sound when no answer arrives in time.
type Feedback struct {
	timeouts map[string]time.Duration // by scanner; only those with feedback
	send     func(scannerID string, signal scanner.Signal) error
	logger   *logrus.Logger

	mu      sync.Mutex
	pending map[string]map[uint64]*time.Timer
}

func NewFeedback(
	timeouts map[string]time.Duration, send func(string, scanner.Signal) error, logger *logrus.Logger,
) *Feedback {
	return &Feedback{
		timeouts: timeouts,
		send:     send,
		logger:   logger,
		pending:  make(map[string]map[uint64]*time.Timer),
	}
}

// Expect starts waiting for the answer to a scan. It returns false for a
// scanner without feedback.
func (f *Feedback) Expect(scannerID string, scanID uint64) bool {
	timeout, enabled := f.timeouts[scannerID]
	if !enabled {
		return false
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pending[scannerID] == nil {
		f.pending[scannerID] = make(map[uint64]*time.Timer)
	}
	f.pending[scannerID][scanID] = time.AfterFunc(timeout, func() { f.Offline(scannerID, scanID) })
	return true
}

// Offline plays the offline sound, once, for a scan still without an answer.
func (f *Feedback) Offline(scannerID string, scanID uint64) {
	if f.settle(scannerID, scanID) {
		f.logger.WithField("scanner_id", scannerID).Warn("No answer from Home Assistant for the scan")
		f.play(scannerID, scanner.SignalOffline)
	}
}

// Answer handles a message from Home Assistant: "ok <scan_id>" or
// "error <scan_id>". A late answer is played too: it is what really happened.
func (f *Feedback) Answer(scannerID, message string) {
	if _, enabled := f.timeouts[scannerID]; !enabled {
		return
	}

	result, id, _ := strings.Cut(strings.TrimSpace(message), " ")
	scanID, err := strconv.ParseUint(strings.TrimSpace(id), 10, 64)

	signal := scanner.SignalOK
	if result == feedbackError {
		signal = scanner.SignalError
	}
	if err != nil || (result != feedbackOK && result != feedbackError) {
		f.logger.WithField("scanner_id", scannerID).Warnf("Ignoring unknown feedback %q", message)
		return
	}

	f.settle(scannerID, scanID)
	f.play(scannerID, signal)
}

// settle stops waiting for a scan and reports whether it was being waited for.
func (f *Feedback) settle(scannerID string, scanID uint64) bool {
	f.mu.Lock()
	defer f.mu.Unlock()

	timer, waiting := f.pending[scannerID][scanID]
	if waiting {
		timer.Stop()
		delete(f.pending[scannerID], scanID)
	}
	return waiting
}

func (f *Feedback) play(scannerID string, signal scanner.Signal) {
	if err := f.send(scannerID, signal); err != nil {
		f.logger.WithField("scanner_id", scannerID).WithError(err).Warn("Failed to play the result")
	}
}

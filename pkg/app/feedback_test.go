package app

import (
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/scanner"
)

func TestFeedback(t *testing.T) {
	const gun = "gun"
	tests := []struct {
		name string
		run  func(f *Feedback)
		want []scanner.Signal
	}{
		{"ok", func(f *Feedback) { f.Expect(gun, 1); f.Answer(gun, "ok", "1") }, []scanner.Signal{scanner.SignalOK}},
		{"error", func(f *Feedback) { f.Expect(gun, 1); f.Answer(gun, "error", "1") }, []scanner.Signal{scanner.SignalError}},
		{"no answer", func(f *Feedback) { f.Expect(gun, 1) }, []scanner.Signal{scanner.SignalOffline}},
		{"offline plays once", func(f *Feedback) { f.Expect(gun, 1); f.Offline(gun, 1) }, []scanner.Signal{scanner.SignalOffline}},
		{
			"answers only its scan",
			func(f *Feedback) { f.Expect(gun, 1); f.Expect(gun, 2); f.Answer(gun, "ok", "2") },
			[]scanner.Signal{scanner.SignalOK, scanner.SignalOffline},
		},
		{
			"late answer",
			func(f *Feedback) { f.Expect(gun, 1); time.Sleep(7 * time.Second); f.Answer(gun, "ok", "1") },
			[]scanner.Signal{scanner.SignalOffline, scanner.SignalOK},
		},
		{"unknown messages", func(f *Feedback) { f.Answer(gun, "ok", ""); f.Answer(gun, "hello", "1") }, nil},
		{"scanner without feedback", func(f *Feedback) { f.Expect("other", 1); f.Answer("other", "ok", "1") }, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var mu sync.Mutex
				var got []scanner.Signal
				logger := logrus.New()
				logger.SetLevel(logrus.PanicLevel)
				f := NewFeedback(map[string]time.Duration{gun: 6 * time.Second}, func(_ string, signal scanner.Signal) error {
					mu.Lock()
					defer mu.Unlock()
					got = append(got, signal)
					return nil
				}, logger)

				tt.run(f)
				time.Sleep(time.Minute)
				synctest.Wait()
				mu.Lock()
				defer mu.Unlock()
				if !slices.Equal(got, tt.want) {
					t.Errorf("got %v, want %v", got, tt.want)
				}
			})
		})
	}
}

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
		want []scanner.Beep
	}{
		{"ok", func(f *Feedback) { f.Expect(gun, 1); f.Answer(gun, "ok 1") }, []scanner.Beep{scanner.BeepShortHigh}},
		{"error", func(f *Feedback) { f.Expect(gun, 1); f.Answer(gun, "error 1") }, []scanner.Beep{scanner.BeepTwoLongLow}},
		{"no answer", func(f *Feedback) { f.Expect(gun, 1) }, []scanner.Beep{scanner.BeepSlowWarble}},
		{"offline plays once", func(f *Feedback) { f.Expect(gun, 1); f.Offline(gun, 1) }, []scanner.Beep{scanner.BeepSlowWarble}},
		{
			"answers only its scan",
			func(f *Feedback) { f.Expect(gun, 1); f.Expect(gun, 2); f.Answer(gun, "ok 2") },
			[]scanner.Beep{scanner.BeepShortHigh, scanner.BeepSlowWarble},
		},
		{
			"late answer",
			func(f *Feedback) { f.Expect(gun, 1); time.Sleep(7 * time.Second); f.Answer(gun, "ok 1") },
			[]scanner.Beep{scanner.BeepSlowWarble, scanner.BeepShortHigh},
		},
		{"unknown messages", func(f *Feedback) { f.Answer(gun, "ok"); f.Answer(gun, "hello 1") }, nil},
		{"scanner without feedback", func(f *Feedback) { f.Expect("other", 1); f.Answer("other", "ok 1") }, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var mu sync.Mutex
				var got []scanner.Beep
				logger := logrus.New()
				logger.SetLevel(logrus.PanicLevel)
				f := NewFeedback(map[string]time.Duration{gun: 6 * time.Second}, func(_ string, beep scanner.Beep) error {
					mu.Lock()
					defer mu.Unlock()
					got = append(got, beep)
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

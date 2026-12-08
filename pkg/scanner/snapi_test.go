package scanner

import (
	"bytes"
	"testing"
)

func snapiScan(count, index byte, data string) []byte {
	report := make([]byte, 64)
	copy(report, []byte{snapiInScan, count, index, byte(len(data)), 11, 0}) // #nosec G115 - short test data
	copy(report[6:], data)
	return report
}

func TestSNAPIProcessor(t *testing.T) {
	tests := []struct {
		name    string
		reports [][]byte
		want    []string
	}{
		{"single packet, trailing tab", [][]byte{snapiScan(1, 0, "8015673029861\t")}, []string{"8015673029861"}},
		{"two packets", [][]byte{snapiScan(2, 0, "https://"), snapiScan(2, 1, "x.es")}, []string{"https://x.es"}},
		{"lost first packet", [][]byte{snapiScan(2, 1, "b"), snapiScan(1, 0, "ok")}, []string{"ok"}},
		{"restarted scan", [][]byte{snapiScan(2, 0, "a"), snapiScan(1, 0, "ok")}, []string{"ok"}},
		{"latin-1", [][]byte{snapiScan(1, 0, "\xf1")}, []string{"ñ"}},
		{
			"large",
			[][]byte{append([]byte{snapiInScanLarge, 0, 1, 0, 0, 2, 28, 0}, "ab"...)},
			[]string{barcodeAB},
		},
		{"malformed", [][]byte{{}, {snapiInScan}, {snapiInScan, 1, 0, 60, 11, 0, 'a'}, {0x21, 0x0d, 1, 0}}, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			p := NewSNAPIProcessor(testLogger())
			p.SetOnScanCallback(func(barcode string) { got = append(got, barcode) })
			for _, report := range tt.reports {
				p.ProcessData(report)
			}
			if len(got) != len(tt.want) || (len(got) > 0 && got[0] != tt.want[0]) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// The bytes Zebra's own software sends a DS9208, recorded with usbmon.
func TestSNAPIMessages(t *testing.T) {
	p := NewSNAPIProcessor(testLogger())
	want := append([]byte{0x0d, 0x40, 0, 8, 0, 8, 5, 0, 0x17, 0x70, 0x58, 0x15}, make([]byte, 20)...)
	if got := p.SignalReport(SignalOffline); !bytes.Equal(got, want) {
		t.Errorf("beep: got % x, want % x", got, want)
	}
	if got := p.Ack([]byte{0x27, 0, 4}); !bytes.Equal(got, []byte{1, 0x27, 1, 0}) {
		t.Errorf("ack: got % x", got)
	}
	if got := p.Ack([]byte{0x21, 0x0d, 1, 0}); got != nil {
		t.Errorf("a status must not be acknowledged, got % x", got)
	}
}

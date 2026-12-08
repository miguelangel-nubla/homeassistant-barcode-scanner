package esphome

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/flynn/noise"
	"google.golang.org/protobuf/proto"
)

const (
	frameIndicator = 0x01 // first byte of every frame of the encrypted protocol
	writeTimeout   = 5 * time.Second
	// A connection that does not finish the handshake in this time is dropped.
	handshakeTimeout = 10 * time.Second
	// Clients ping every 20 seconds; one silent for this long is gone.
	readTimeout = 90 * time.Second

	handshakeOK      = 0x00
	handshakeFailure = 0x01
	protocolNoise    = 0x01 // Noise_NNpsk0_25519_ChaChaPoly_SHA256, the only one
)

var errIndicator = errors.New("bad indicator byte: the client does not use encryption")

// conn is one client connection after the Noise handshake.
type conn struct {
	net.Conn
	dec *noise.CipherState

	wmu sync.Mutex // guards enc and the order of frames on the wire
	enc *noise.CipherState

	// Guarded by Server.mu.
	states  bool // wants entity states
	actions bool // takes events for Home Assistant
}

func readFrame(r io.Reader) ([]byte, error) {
	var header [3]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, err
	}
	if header[0] != frameIndicator {
		return nil, errIndicator
	}
	payload := make([]byte, binary.BigEndian.Uint16(header[1:]))
	_, err := io.ReadFull(r, payload)
	return payload, err
}

func writeFrame(w io.Writer, payload []byte) error {
	if len(payload) > 0xffff {
		return fmt.Errorf("frame of %d bytes is too long", len(payload))
	}
	frame := make([]byte, 3, 3+len(payload))
	frame[0] = frameIndicator
	binary.BigEndian.PutUint16(frame[1:], uint16(len(payload))) // #nosec G115 - checked above
	_, err := w.Write(append(frame, payload...))
	return err
}

// handshake does the server side of ESPHome's Noise handshake.
func handshake(c net.Conn, key []byte, name, mac string) (*conn, error) {
	clientHello, err := readFrame(c)
	if err != nil {
		if errors.Is(err, errIndicator) {
			// Clients tell from this frame that they need a key.
			_ = writeFrame(c, append([]byte{handshakeFailure}, "Bad indicator byte"...))
		}
		return nil, err
	}

	serverHello := []byte{protocolNoise}
	serverHello = append(append(serverHello, name...), 0)
	serverHello = append(append(serverHello, mac...), 0)
	if err := writeFrame(c, serverHello); err != nil {
		return nil, err
	}

	prologue := binary.BigEndian.AppendUint16([]byte("NoiseAPIInit"), uint16(len(clientHello))) // #nosec G115
	state, err := noise.NewHandshakeState(noise.Config{
		CipherSuite:           noise.NewCipherSuite(noise.DH25519, noise.CipherChaChaPoly, noise.HashSHA256),
		Pattern:               noise.HandshakeNN,
		Prologue:              append(prologue, clientHello...),
		PresharedKey:          key,
		PresharedKeyPlacement: 0,
	})
	if err != nil {
		return nil, err
	}

	message, err := readFrame(c)
	if err != nil {
		return nil, err
	}
	if len(message) == 0 || message[0] != handshakeOK {
		return nil, errors.New("bad handshake message")
	}
	if _, _, _, err := state.ReadMessage(nil, message[1:]); err != nil {
		// These exact words mean a wrong key to clients.
		_ = writeFrame(c, append([]byte{handshakeFailure}, "Handshake MAC failure"...))
		return nil, fmt.Errorf("wrong encryption key: %w", err)
	}

	reply, fromClient, toClient, err := state.WriteMessage([]byte{handshakeOK}, nil)
	if err != nil {
		return nil, err
	}
	if err := writeFrame(c, reply); err != nil {
		return nil, err
	}
	_ = c.SetDeadline(time.Time{})
	return &conn{Conn: c, dec: fromClient, enc: toClient}, nil
}

func (c *conn) read() (messageType uint16, data []byte, err error) {
	if err := c.SetReadDeadline(time.Now().Add(readTimeout)); err != nil {
		return 0, nil, err
	}
	frame, err := readFrame(c.Conn)
	if err != nil {
		return 0, nil, err
	}
	plain, err := c.dec.Decrypt(nil, nil, frame)
	if err != nil {
		return 0, nil, err
	}
	if len(plain) < 4 || len(plain)-4 < int(binary.BigEndian.Uint16(plain[2:])) {
		return 0, nil, errors.New("short message")
	}
	return binary.BigEndian.Uint16(plain), plain[4 : 4+binary.BigEndian.Uint16(plain[2:])], nil
}

func (c *conn) write(messageType uint16, message proto.Message) error {
	data, err := proto.Marshal(message)
	if err != nil {
		return err
	}
	if len(data) > 0xff00 {
		return fmt.Errorf("message of %d bytes is too long", len(data))
	}
	plain := binary.BigEndian.AppendUint16(nil, messageType)
	plain = binary.BigEndian.AppendUint16(plain, uint16(len(data))) // #nosec G115 - checked above

	c.wmu.Lock()
	defer c.wmu.Unlock()
	frame, err := c.enc.Encrypt(nil, nil, append(plain, data...))
	if err != nil {
		return err
	}
	if err := c.SetWriteDeadline(time.Now().Add(writeTimeout)); err != nil {
		return err
	}
	if err := writeFrame(c.Conn, frame); err != nil {
		// The next frame would not decrypt after a partial one.
		_ = c.Close()
		return err
	}
	return nil
}

package esphome

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/flynn/noise"
	"github.com/sirupsen/logrus"
	"google.golang.org/protobuf/proto"

	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/esphome/pb"
)

var testKey = bytes.Repeat([]byte{7}, 32)

// testClient is the client side of the protocol, as Home Assistant speaks it.
type testClient struct {
	t    *testing.T
	conn net.Conn
	enc  *noise.CipherState
	dec  *noise.CipherState
}

func startServer(t *testing.T) *Server {
	t.Helper()
	logger := logrus.New()
	logger.SetLevel(logrus.PanicLevel)
	server := NewServer(&Config{Key: testKey, Name: "bridge", FriendlyName: "Bridge", Version: "test"}, logger)
	server.AddDevice(Device{ID: 5, Name: "Gun"})
	server.AddBinarySensor(BinarySensor{ObjectID: "gun_connected", Name: "Connected", DeviceID: 5})
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Stop() })
	return server
}

// dial connects and does the handshake; the error is the server's refusal.
func dial(t *testing.T, server *Server, key []byte) (*testClient, error) {
	t.Helper()
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", server.listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	state, err := noise.NewHandshakeState(noise.Config{
		CipherSuite:  noise.NewCipherSuite(noise.DH25519, noise.CipherChaChaPoly, noise.HashSHA256),
		Pattern:      noise.HandshakeNN,
		Initiator:    true,
		Prologue:     []byte("NoiseAPIInit\x00\x00"),
		PresharedKey: key,
	})
	if err != nil {
		t.Fatal(err)
	}
	message, _, _, err := state.WriteMessage([]byte{handshakeOK}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(writeFrame(conn, nil), writeFrame(conn, message)); err != nil {
		t.Fatal(err)
	}

	hello, err := readFrame(conn)
	if err != nil {
		t.Fatal(err)
	}
	if want := "\x01bridge\x00" + server.mac + "\x00"; string(hello) != want {
		t.Fatalf("server hello %q, want %q", hello, want)
	}
	reply, err := readFrame(conn)
	if err != nil {
		t.Fatal(err)
	}
	if reply[0] != handshakeOK {
		return nil, errors.New(string(reply[1:]))
	}
	_, enc, dec, err := state.ReadMessage(nil, reply[1:])
	if err != nil {
		t.Fatal(err)
	}
	return &testClient{t: t, conn: conn, enc: enc, dec: dec}, nil
}

func (c *testClient) send(messageType uint16, message proto.Message) {
	c.t.Helper()
	data, _ := proto.Marshal(message)
	plain := binary.BigEndian.AppendUint16(nil, messageType)
	plain = binary.BigEndian.AppendUint16(plain, uint16(len(data))) // #nosec G115
	frame, err := c.enc.Encrypt(nil, nil, append(plain, data...))
	if err == nil {
		err = writeFrame(c.conn, frame)
	}
	if err != nil {
		c.t.Fatal(err)
	}
}

// expect reads the next message, which must be of a type.
func (c *testClient) expect(messageType uint16, message proto.Message) {
	c.t.Helper()
	frame, err := readFrame(c.conn)
	if err != nil {
		c.t.Fatal(err)
	}
	plain, err := c.dec.Decrypt(nil, nil, frame)
	if err != nil {
		c.t.Fatal(err)
	}
	if got := binary.BigEndian.Uint16(plain); got != messageType {
		c.t.Fatalf("got message %d, want %d", got, messageType)
	}
	if err := proto.Unmarshal(plain[4:], message); err != nil {
		c.t.Fatal(err)
	}
}

// ping makes sure the server has handled everything sent before.
func (c *testClient) ping() {
	c.t.Helper()
	c.send(msgPingRequest, &pb.PingRequest{})
	c.expect(msgPingResponse, &pb.PingResponse{})
}

func TestHandshakeRefusals(t *testing.T) {
	server := startServer(t)

	if _, err := dial(t, server, bytes.Repeat([]byte{8}, 32)); err == nil || err.Error() != "Handshake MAC failure" {
		t.Errorf("wrong key: got %v", err)
	}

	// A client without encryption starts with a zero byte.
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", server.listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_, _ = conn.Write([]byte{0, 0, 0})
	if reply, err := readFrame(conn); err != nil || reply[0] != handshakeFailure {
		t.Errorf("plaintext client: got %q, %v", reply, err)
	}
}

func TestDescribesItself(t *testing.T) {
	server := startServer(t)
	server.AddService(Service{Name: "gun_feedback", Args: []string{"result", "scan_id"}})
	client, err := dial(t, server, testKey)
	if err != nil {
		t.Fatal(err)
	}

	hello := &pb.HelloResponse{}
	client.send(msgHelloRequest, &pb.HelloRequest{ClientInfo: "test"})
	client.expect(msgHelloResponse, hello)
	if hello.GetApiVersionMajor() != 1 || hello.GetName() != "bridge" {
		t.Errorf("unexpected hello %v", hello)
	}

	info := &pb.DeviceInfoResponse{}
	client.send(msgDeviceInfoRequest, &pb.DeviceInfoRequest{})
	client.expect(msgDeviceInfoResponse, info)
	if len(info.GetMacAddress()) != 17 || len(info.GetDevices()) != 1 || info.GetDevices()[0].GetName() != "Gun" {
		t.Errorf("unexpected device info %v", info)
	}

	sensor, service := &pb.ListEntitiesBinarySensorResponse{}, &pb.ListEntitiesServicesResponse{}
	client.send(msgListEntitiesRequest, &pb.ListEntitiesRequest{})
	client.expect(msgListEntitiesBinarySensor, sensor)
	client.expect(msgListEntitiesServices, service)
	client.expect(msgListEntitiesDone, &pb.ListEntitiesDoneResponse{})
	if sensor.GetKey() != Key("gun_connected") || sensor.GetDeviceId() != 5 {
		t.Errorf("unexpected sensor %v", sensor)
	}
	if service.GetKey() != Key("gun_feedback") || len(service.GetArgs()) != 2 {
		t.Errorf("unexpected service %v", service)
	}
}

func TestStates(t *testing.T) {
	server := startServer(t)
	server.SetBinarySensor("gun_connected", true)
	client, err := dial(t, server, testKey)
	if err != nil {
		t.Fatal(err)
	}

	// The state of before the subscription, then each change.
	state := &pb.BinarySensorStateResponse{}
	client.send(msgSubscribeStatesRequest, &pb.SubscribeStatesRequest{})
	client.expect(msgBinarySensorState, state)
	if !state.GetState() || state.GetKey() != Key("gun_connected") || state.GetDeviceId() != 5 {
		t.Errorf("unexpected state %v", state)
	}

	server.SetBinarySensor("gun_connected", false)
	client.expect(msgBinarySensorState, state)
	if state.GetState() {
		t.Errorf("unexpected state %v", state)
	}
}

func TestFireEvent(t *testing.T) {
	server := startServer(t)
	if err := server.FireEvent("esphome.test", nil); !errors.Is(err, ErrNotConnected) {
		t.Errorf("with no client: got %v", err)
	}

	client, err := dial(t, server, testKey)
	if err != nil {
		t.Fatal(err)
	}
	client.ping()
	// Only a client that asked for them is Home Assistant.
	if err := server.FireEvent("esphome.test", nil); !errors.Is(err, ErrNotConnected) {
		t.Errorf("with no subscription: got %v", err)
	}

	client.send(msgSubscribeActionsRequest, &pb.SubscribeHomeassistantServicesRequest{})
	client.ping()
	if err := server.FireEvent("esphome.test", map[string]string{"barcode": "123"}); err != nil {
		t.Fatal(err)
	}
	event := &pb.HomeassistantActionRequest{}
	client.expect(msgHomeassistantAction, event)
	if event.GetService() != "esphome.test" || !event.GetIsEvent() ||
		len(event.GetData()) != 1 || event.GetData()[0].GetValue() != "123" {
		t.Errorf("unexpected event %v", event)
	}

	_ = client.conn.Close()
	deadline := time.Now().Add(5 * time.Second)
	for server.FireEvent("esphome.test", nil) == nil {
		if time.Now().After(deadline) {
			t.Fatal("events still accepted after Home Assistant left")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestExecuteService(t *testing.T) {
	server := startServer(t)
	got := make(chan []string, 1)
	server.AddService(Service{Name: "gun_feedback", Args: []string{"result", "scan_id"}, Handler: func(args []string) {
		got <- args
	}})
	client, err := dial(t, server, testKey)
	if err != nil {
		t.Fatal(err)
	}

	client.send(msgExecuteServiceRequest, &pb.ExecuteServiceRequest{
		Key:  Key("gun_feedback"),
		Args: []*pb.ExecuteServiceArgument{{String_: "ok"}}, // one short: empty
	})
	client.send(msgExecuteServiceRequest, &pb.ExecuteServiceRequest{Key: 1}) // unknown: ignored
	client.ping()
	if args := <-got; len(args) != 2 || args[0] != "ok" || args[1] != "" {
		t.Errorf("unexpected arguments %q", args)
	}
}

func TestNodeName(t *testing.T) {
	for text, want := range map[string]string{
		"Kitchen_TV.local": "kitchen-tv-local",
		"--x--":            "x",
		"a-very-long-hostname-that-does-not-fit-in-a-name": "a-very-long-hostname-that-does",
	} {
		if got := NodeName(text); got != want {
			t.Errorf("NodeName(%q) = %q, want %q", text, got, want)
		}
	}
}

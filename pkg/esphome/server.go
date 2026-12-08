// Package esphome is the device side of the ESPHome native API: Home
// Assistant's ESPHome integration connects to it as it does to any ESPHome
// device. Only the encrypted protocol, and only what a barcode bridge needs.
package esphome

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/fnv"
	"net"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/libp2p/zeroconf/v2"
	"github.com/sirupsen/logrus"
	"google.golang.org/protobuf/proto"

	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/esphome/pb"
)

const (
	// ProtocolVersion is the ESPHome release pkg/esphome/pb/api.proto is from.
	ProtocolVersion = "2026.11.2"
	apiVersionMajor = 1
	apiVersionMinor = 19

	noiseProtocol = "Noise_NNpsk0_25519_ChaChaPoly_SHA256"
	projectName   = "miguelangel-nubla.homeassistant-barcode-scanner"
	maxNameLength = 31
)

// Message ids, from the (id) option of each message in ESPHome's api.proto.
const (
	msgHelloRequest             = 1
	msgHelloResponse            = 2
	msgAuthenticationRequest    = 3
	msgAuthenticationResponse   = 4
	msgDisconnectRequest        = 5
	msgDisconnectResponse       = 6
	msgPingRequest              = 7
	msgPingResponse             = 8
	msgDeviceInfoRequest        = 9
	msgDeviceInfoResponse       = 10
	msgListEntitiesRequest      = 11
	msgListEntitiesBinarySensor = 12
	msgListEntitiesDone         = 19
	msgSubscribeStatesRequest   = 20
	msgBinarySensorState        = 21
	msgSubscribeActionsRequest  = 34
	msgHomeassistantAction      = 35
	msgListEntitiesServices     = 41
	msgExecuteServiceRequest    = 42
	msgDeviceCapabilitiesReq    = 149
	msgDeviceCapabilitiesResp   = 150
)

var ErrNotConnected = errors.New("home assistant is not connected")

type Config struct {
	Port int
	Key  []byte // 32 bytes
	// Name identifies the device: see NodeName.
	Name         string
	FriendlyName string
	Version      string
	MDNS         bool
}

// Device is a sub-device: its entities show under it in Home Assistant.
type Device struct {
	ID   uint32
	Name string
}

type BinarySensor struct {
	ObjectID    string
	Name        string
	DeviceClass string
	DeviceID    uint32
}

// Service is an action Home Assistant can run, with string arguments.
type Service struct {
	Name    string
	Args    []string
	Handler func(args []string)
}

type Server struct {
	config Config
	mac    string // lowercase hex, no separators
	logger *logrus.Logger

	listener net.Listener
	mdns     *zeroconf.Server

	mu       sync.Mutex
	devices  []Device
	sensors  []BinarySensor
	services []Service
	states   map[uint32]bool
	conns    map[*conn]struct{}
	stopped  bool
}

func NewServer(config *Config, logger *logrus.Logger) *Server {
	// Home Assistant knows an ESPHome device by its MAC address: make one up
	// that lasts as long as the name. Locally administered, not multicast.
	sum := sha256.Sum256([]byte(projectName + "/" + config.Name))
	sum[0] = sum[0]&^0x01 | 0x02

	return &Server{
		config: *config,
		mac:    hex.EncodeToString(sum[:6]),
		logger: logger,
		states: make(map[uint32]bool),
		conns:  make(map[*conn]struct{}),
	}
}

var notNameChars = regexp.MustCompile(`[^a-z0-9]+`)

// NodeName makes a valid ESPHome device name of any text.
func NodeName(text string) string {
	name := strings.Trim(notNameChars.ReplaceAllString(strings.ToLower(text), "-"), "-")
	if len(name) > maxNameLength {
		name = strings.Trim(name[:maxNameLength], "-")
	}
	return name
}

// Key is the key of an entity or service in the protocol.
func Key(objectID string) uint32 {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(objectID))
	return hash.Sum32()
}

// AddDevice, AddBinarySensor and AddService are for before Start.
func (s *Server) AddDevice(device Device) { s.devices = append(s.devices, device) }

func (s *Server) AddBinarySensor(sensor BinarySensor) { s.sensors = append(s.sensors, sensor) }

func (s *Server) AddService(service Service) { s.services = append(s.services, service) }

func (s *Server) Start() error {
	listener, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", fmt.Sprintf(":%d", s.config.Port))
	if err != nil {
		return fmt.Errorf("failed to listen for Home Assistant: %w", err)
	}
	s.listener = listener
	s.logger.Infof("Waiting for Home Assistant on port %d as ESPHome device %q", s.config.Port, s.config.Name)

	if s.config.MDNS {
		s.mdns, err = zeroconf.Register(s.config.Name, "_esphomelib._tcp", "local.", s.config.Port, []string{
			"friendly_name=" + s.config.FriendlyName,
			"version=" + ProtocolVersion,
			"mac=" + s.mac,
			"api_encryption=" + noiseProtocol,
			"project_name=" + projectName,
			"project_version=" + s.config.Version,
		}, nil)
		if err != nil {
			s.logger.WithError(err).Warn("Not announced by mDNS: add the device to Home Assistant by address")
		}
	}

	go s.accept()
	return nil
}

func (s *Server) Stop() error {
	s.mu.Lock()
	s.stopped = true
	conns := s.connections(func(*conn) bool { return true })
	s.mu.Unlock()

	if s.mdns != nil {
		s.mdns.Shutdown()
	}
	if s.listener != nil {
		_ = s.listener.Close()
	}
	for _, c := range conns {
		_ = c.write(msgDisconnectRequest, &pb.DisconnectRequest{})
		_ = c.Close()
	}
	return nil
}

// SetBinarySensor sets the state of the sensor with an object id.
func (s *Server) SetBinarySensor(objectID string, on bool) {
	key := Key(objectID)

	s.mu.Lock()
	if old, known := s.states[key]; known && old == on {
		s.mu.Unlock()
		return
	}
	s.states[key] = on
	conns := s.connections(func(c *conn) bool { return c.states })
	s.mu.Unlock()

	for _, c := range conns {
		_ = c.write(msgBinarySensorState, s.stateMessage(key, on))
	}
}

// FireEvent fires an event in Home Assistant, at most once. The name must
// start with "esphome.".
func (s *Server) FireEvent(name string, data map[string]string) error {
	message := &pb.HomeassistantActionRequest{Service: name, IsEvent: true}
	for key, value := range data {
		message.Data = append(message.Data, &pb.HomeassistantServiceMap{Key: key, Value: value})
	}

	s.mu.Lock()
	conns := s.connections(func(c *conn) bool { return c.actions })
	s.mu.Unlock()

	err := ErrNotConnected
	for _, c := range conns {
		if writeErr := c.write(msgHomeassistantAction, message); writeErr == nil {
			err = nil
		}
	}
	return err
}

// connections needs s.mu.
func (s *Server) connections(want func(*conn) bool) []*conn {
	var conns []*conn
	for c := range s.conns {
		if want(c) {
			conns = append(conns, c)
		}
	}
	return conns
}

func (s *Server) accept() {
	for {
		c, err := s.listener.Accept()
		if err != nil {
			if !errors.Is(err, net.ErrClosed) {
				s.logger.WithError(err).Error("Stopped listening for Home Assistant")
			}
			return
		}
		go s.serve(c)
	}
}

func (s *Server) serve(netConn net.Conn) {
	defer func() { _ = netConn.Close() }()
	logger := s.logger.WithField("client", netConn.RemoteAddr().String())

	_ = netConn.SetDeadline(time.Now().Add(handshakeTimeout))
	c, err := handshake(netConn, s.config.Key, s.config.Name, s.mac)
	if err != nil {
		logger.WithError(err).Warn("Client refused")
		return
	}

	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return
	}
	s.conns[c] = struct{}{}
	s.mu.Unlock()
	logger.Info("Client connected")

	for {
		messageType, data, err := c.read()
		if err == nil {
			err = s.handle(c, messageType, data)
		}
		if err != nil {
			s.mu.Lock()
			delete(s.conns, c)
			s.mu.Unlock()
			logger.WithError(err).Info("Client disconnected")
			return
		}
	}
}

var errDisconnect = errors.New("asked to")

func (s *Server) handle(c *conn, messageType uint16, data []byte) error {
	switch messageType {
	case msgHelloRequest:
		return c.write(msgHelloResponse, &pb.HelloResponse{
			ApiVersionMajor: apiVersionMajor,
			ApiVersionMinor: apiVersionMinor,
			ServerInfo:      "homeassistant-barcode-scanner " + s.config.Version,
			Name:            s.config.Name,
		})
	case msgAuthenticationRequest:
		return c.write(msgAuthenticationResponse, &pb.AuthenticationResponse{})
	case msgDisconnectRequest:
		_ = c.write(msgDisconnectResponse, &pb.DisconnectResponse{})
		return errDisconnect
	case msgPingRequest:
		return c.write(msgPingResponse, &pb.PingResponse{})
	case msgDeviceInfoRequest:
		return c.write(msgDeviceInfoResponse, s.deviceInfo())
	case msgDeviceCapabilitiesReq:
		return c.write(msgDeviceCapabilitiesResp, &pb.DeviceCapabilitiesResponse{})
	case msgListEntitiesRequest:
		return s.listEntities(c)
	case msgSubscribeStatesRequest:
		return s.subscribeStates(c)
	case msgSubscribeActionsRequest:
		s.mu.Lock()
		c.actions = true
		s.mu.Unlock()
	case msgExecuteServiceRequest:
		request := &pb.ExecuteServiceRequest{}
		if err := proto.Unmarshal(data, request); err != nil {
			return err
		}
		s.execute(request)
	default:
		// A client waiting for an answer to one of these gives up and
		// reconnects: this line is how to find out which.
		s.logger.Debugf("Ignoring message %d from %s", messageType, c.RemoteAddr())
	}
	return nil
}

func (s *Server) deviceInfo() *pb.DeviceInfoResponse {
	mac := strings.ToUpper(s.mac)
	info := &pb.DeviceInfoResponse{
		Name:                   s.config.Name,
		FriendlyName:           s.config.FriendlyName,
		MacAddress:             strings.Join([]string{mac[0:2], mac[2:4], mac[4:6], mac[6:8], mac[8:10], mac[10:12]}, ":"),
		EsphomeVersion:         ProtocolVersion,
		Model:                  "Barcode scanner bridge",
		Manufacturer:           "Miguel Angel Nubla",
		ProjectName:            projectName,
		ProjectVersion:         s.config.Version,
		ApiEncryptionSupported: true,
	}
	for _, device := range s.devices {
		info.Devices = append(info.Devices, &pb.DeviceInfo{DeviceId: device.ID, Name: device.Name})
	}
	return info
}

func (s *Server) listEntities(c *conn) error {
	for _, sensor := range s.sensors {
		if err := c.write(msgListEntitiesBinarySensor, &pb.ListEntitiesBinarySensorResponse{
			ObjectId:       sensor.ObjectID,
			Key:            Key(sensor.ObjectID),
			Name:           sensor.Name,
			DeviceClass:    sensor.DeviceClass,
			EntityCategory: pb.EntityCategory_ENTITY_CATEGORY_DIAGNOSTIC,
			DeviceId:       sensor.DeviceID,
		}); err != nil {
			return err
		}
	}
	for _, service := range s.services {
		message := &pb.ListEntitiesServicesResponse{Name: service.Name, Key: Key(service.Name)}
		for _, arg := range service.Args {
			message.Args = append(message.Args, &pb.ListEntitiesServicesArgument{
				Name: arg, Type: pb.ServiceArgType_SERVICE_ARG_TYPE_STRING,
			})
		}
		if err := c.write(msgListEntitiesServices, message); err != nil {
			return err
		}
	}
	return c.write(msgListEntitiesDone, &pb.ListEntitiesDoneResponse{})
}

func (s *Server) subscribeStates(c *conn) error {
	// Under the lock, so that no change is sent before these and then undone.
	s.mu.Lock()
	defer s.mu.Unlock()
	c.states = true
	for _, sensor := range s.sensors {
		key := Key(sensor.ObjectID)
		if err := c.write(msgBinarySensorState, s.stateMessage(key, s.states[key])); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) stateMessage(key uint32, on bool) *pb.BinarySensorStateResponse {
	message := &pb.BinarySensorStateResponse{Key: key, State: on}
	for _, sensor := range s.sensors {
		if Key(sensor.ObjectID) == key {
			message.DeviceId = sensor.DeviceID
		}
	}
	return message
}

func (s *Server) execute(request *pb.ExecuteServiceRequest) {
	for _, service := range s.services {
		if Key(service.Name) != request.GetKey() {
			continue
		}
		args := make([]string, len(service.Args))
		for i := range args {
			if i < len(request.GetArgs()) {
				args[i] = request.GetArgs()[i].GetString_()
			}
		}
		service.Handler(args)
		return
	}
}

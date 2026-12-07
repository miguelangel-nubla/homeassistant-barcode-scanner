package mqtt

import (
	"crypto/tls"
	"fmt"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/sirupsen/logrus"

	"github.com/miguelangel-nubla/homeassistant-barcode-scanner/pkg/config"
)

const (
	DefaultMaxReconnectInterval = 60 * time.Second
	DefaultConnectRetryInterval = 2 * time.Second
	DefaultConnectTimeout       = 10 * time.Second
	DefaultPingTimeout          = 5 * time.Second
	DefaultWriteTimeout         = 5 * time.Second
	DefaultWaitForConnTimeout   = 100 * time.Millisecond
	DefaultDisconnectTimeout    = 250 // milliseconds
)

type Client struct {
	client       mqtt.Client
	config       *config.MQTTConfig
	logger       *logrus.Logger
	connected    bool
	mutex        sync.RWMutex
	willTopic    string
	onConnect    func()
	onDisconnect func()
}

func NewClient(cfg *config.MQTTConfig, willTopic string, logger *logrus.Logger) *Client {
	c := &Client{
		config:    cfg,
		logger:    logger,
		willTopic: willTopic,
	}

	opts := c.buildClientOptions()
	c.client = mqtt.NewClient(opts)

	return c
}

func (c *Client) buildClientOptions() *mqtt.ClientOptions {
	opts := mqtt.NewClientOptions().
		AddBroker(c.config.BrokerURL).
		SetClientID(c.config.ClientID).
		SetKeepAlive(time.Duration(c.config.KeepAlive) * time.Second).
		SetCleanSession(true).
		SetAutoReconnect(true).
		SetMaxReconnectInterval(DefaultMaxReconnectInterval).
		SetConnectRetryInterval(DefaultConnectRetryInterval).
		SetConnectRetry(true).
		SetConnectTimeout(DefaultConnectTimeout).
		SetPingTimeout(DefaultPingTimeout).
		SetWriteTimeout(DefaultWriteTimeout).
		SetOnConnectHandler(c.handleConnect).
		SetConnectionLostHandler(c.handleDisconnect)

	if c.config.Username != "" {
		opts.SetUsername(c.config.Username)
		if c.config.Password != "" {
			opts.SetPassword(c.config.Password)
		}
	}

	if c.config.IsSecure() {
		opts.SetTLSConfig(&tls.Config{
			InsecureSkipVerify: c.config.InsecureSkipVerify, // #nosec G402 - configurable for dev environments
		})
	}

	if c.willTopic != "" {
		opts.SetWill(c.willTopic, "offline", c.config.GetQoS(), true)
	}

	return opts
}

func (c *Client) SetOnConnectCallback(callback func()) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.onConnect = callback
}

func (c *Client) SetOnDisconnectCallback(callback func()) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.onDisconnect = callback
}

func (c *Client) Start() error {
	return c.Connect()
}

// Connect waits a while for the broker. Without an answer it returns anyway
// and the connection is retried in the background until it works: scanners
// with feedback can then tell that a scan went nowhere.
func (c *Client) Connect() error {
	c.logger.Infof("Connecting to MQTT broker: %s", c.config.BrokerURL)

	token := c.client.Connect()
	if !token.WaitTimeout(DefaultConnectTimeout) {
		c.logger.Warn("MQTT broker not reachable yet, retrying in the background")
		return nil
	}
	if err := token.Error(); err != nil {
		return fmt.Errorf("failed to connect to MQTT broker: %w", err)
	}

	c.logger.Info("Successfully connected to MQTT broker")
	return nil
}

func (c *Client) Stop() error {
	c.Disconnect()
	return nil
}

func (c *Client) Disconnect() {
	c.logger.Debug("Disconnecting from MQTT broker")

	c.client.Disconnect(DefaultDisconnectTimeout)
	c.setConnected(false)
}

// Publish sends a message with the configured QoS. With QoS 1 or 2 a message
// in flight when the connection drops is resent after reconnecting.
func (c *Client) Publish(topic, payload string, retain bool) error {
	return c.publish(topic, payload, c.config.GetQoS(), retain)
}

// PublishOnce sends a message with QoS 0 and without retain, so it is never
// delivered twice nor resent after reconnecting.
func (c *Client) PublishOnce(topic, payload string) error {
	return c.publish(topic, payload, 0, false)
}

// Subscribe receives new messages of a topic. Retained ones are ignored: they
// are from before. Subscribe again after each reconnection.
func (c *Client) Subscribe(topic string, handler func(payload string)) error {
	token := c.client.Subscribe(topic, 0, func(_ mqtt.Client, message mqtt.Message) {
		if !message.Retained() {
			handler(string(message.Payload()))
		}
	})
	if !token.WaitTimeout(DefaultConnectTimeout) {
		return fmt.Errorf("timeout subscribing to %s", topic)
	}
	return token.Error()
}

func (c *Client) publish(topic, payload string, qos byte, retain bool) error {
	if !c.IsConnected() {
		return fmt.Errorf("MQTT client is not connected")
	}

	token := c.client.Publish(topic, qos, retain, payload)
	token.Wait()
	if err := token.Error(); err != nil {
		c.logger.WithFields(map[string]any{
			"topic":  topic,
			"retain": retain,
		}).WithError(err).Error("MQTT publish failed")
		return err
	}

	return nil
}

func (c *Client) IsConnected() bool {
	c.mutex.RLock()
	defer c.mutex.RUnlock()
	return c.connected && c.client.IsConnected()
}

func (c *Client) setConnected(connected bool) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.connected = connected
}

func (c *Client) handleConnect(client mqtt.Client) {
	c.logger.Debug("MQTT client connected")
	c.setConnected(true)

	if c.willTopic != "" {
		if err := c.Publish(c.willTopic, "online", true); err != nil {
			c.logger.Errorf("Failed to publish online status: %v", err)
		}
	}

	c.mutex.RLock()
	callback := c.onConnect
	c.mutex.RUnlock()
	if callback != nil {
		callback()
	}
}

func (c *Client) handleDisconnect(client mqtt.Client, err error) {
	c.logger.Errorf("MQTT connection lost: %v", err)
	c.logger.Info("MQTT client will attempt automatic reconnection...")
	c.setConnected(false)

	c.mutex.RLock()
	callback := c.onDisconnect
	c.mutex.RUnlock()
	if callback != nil {
		callback()
	}
}

func (c *Client) WaitForConnection(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if c.IsConnected() {
			return nil
		}
		time.Sleep(DefaultWaitForConnTimeout)
	}
	return fmt.Errorf("timeout waiting for MQTT connection")
}

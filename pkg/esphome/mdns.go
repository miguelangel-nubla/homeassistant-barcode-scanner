package esphome

import (
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/libp2p/zeroconf/v2"
	"github.com/sirupsen/logrus"
)

const serviceType = "_esphomelib._tcp"

// A machine has one mDNS responder, which answers for its host name. Where avahi runs, the
// service is registered with it and avahi announces it, under the machine's name, with the
// machine's addresses. Two responders announcing the machine's name disagree as soon as an address
// changes, and avahi takes that for a host name conflict and renames the machine
// (kitchen-tv-pc-2.local). With no avahi (in a container, on a minimal system) the program is the
// machine's responder for the service itself.
type announcer interface {
	Shutdown()
}

// announce announces the service by mDNS: through avahi if it runs, else by itself.
func announce(name string, port int, text []string, logger *logrus.Logger) (announcer, error) {
	a, err := announceWithAvahi(name, port, text, logger)
	if err == nil {
		logger.Info("Announced by mDNS through avahi")
		return a, nil
	}
	logger.WithError(err).Debug("No avahi: announcing by mDNS with the program's own responder")
	host, err := os.Hostname()
	if err != nil {
		return nil, fmt.Errorf("failed to get the host name: %w", err)
	}
	// The machine's name in .local is its first label (os.Hostname can be a whole domain name).
	host, _, _ = strings.Cut(host, ".")
	// No addresses given: each answer carries the addresses of its interface then, not those of
	// the start, so an IPv6 address that changed isn't announced after it is gone.
	server, err := zeroconf.RegisterProxy(name, serviceType, "local.", port, host, nil, text, nil)
	if err != nil {
		return nil, err
	}
	logger.Info("Announced by mDNS with the program's own responder")
	return server, nil
}

const (
	avahiService   = "org.freedesktop.Avahi"
	avahiServer    = avahiService + ".Server"
	avahiGroup     = avahiService + ".EntryGroup"
	avahiRunning   = 2 // AVAHI_SERVER_RUNNING
	groupCollision = 3 // AVAHI_ENTRY_GROUP_COLLISION
	groupFailure   = 4 // AVAHI_ENTRY_GROUP_FAILURE
)

// avahi holds the service registered with avahi over D-Bus, and registers it again when avahi
// starts over (restarted) or comes back to running (after its host name changed, when it drops
// what clients registered).
type avahi struct {
	conn    *dbus.Conn
	name    string
	port    uint16
	text    [][]byte
	logger  *logrus.Logger
	signals chan *dbus.Signal

	mu    sync.Mutex
	group dbus.ObjectPath
	done  bool
}

func announceWithAvahi(name string, port int, text []string, logger *logrus.Logger) (*avahi, error) {
	if port <= 0 || port > 65535 {
		return nil, fmt.Errorf("port %d is not a TCP port", port)
	}
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, err
	}
	var running bool
	if err := conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, avahiService).Store(&running); err != nil || !running {
		_ = conn.Close()
		if err == nil {
			err = fmt.Errorf("%s is not on the system bus", avahiService)
		}
		return nil, err
	}
	a := &avahi{
		conn:    conn,
		name:    name,
		port:    uint16(port),
		logger:  logger,
		signals: make(chan *dbus.Signal, 16),
	}
	for _, t := range text {
		a.text = append(a.text, []byte(t))
	}
	// Watched before registering, so no change in between is missed.
	for _, match := range [][]dbus.MatchOption{
		{dbus.WithMatchSender("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, avahiService)},
		{dbus.WithMatchInterface(avahiServer), dbus.WithMatchMember("StateChanged")},
		{dbus.WithMatchInterface(avahiGroup), dbus.WithMatchMember("StateChanged")},
	} {
		if err := conn.AddMatchSignal(match...); err != nil {
			_ = conn.Close()
			return nil, err
		}
	}
	conn.Signal(a.signals)
	if err := a.register(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	go a.watch()
	return a, nil
}

// register adds the service in a new entry group, in place of the one before, if any.
func (a *avahi) register() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.done {
		return nil
	}
	if a.group != "" {
		_ = a.conn.Object(avahiService, a.group).Call(avahiGroup+".Free", 0).Err
		a.group = ""
	}
	var group dbus.ObjectPath
	if err := a.conn.Object(avahiService, "/").Call(avahiServer+".EntryGroupNew", 0).Store(&group); err != nil {
		return fmt.Errorf("avahi: new entry group: %w", err)
	}
	object := a.conn.Object(avahiService, group)
	// Any interface and protocol, no flags, the default domain, and the machine's host name.
	err := object.Call(avahiGroup+".AddService", 0, int32(-1), int32(-1), uint32(0),
		a.name, serviceType, "", "", a.port, a.text).Err
	if err == nil {
		err = object.Call(avahiGroup+".Commit", 0).Err
	}
	if err != nil {
		_ = object.Call(avahiGroup+".Free", 0).Err
		return fmt.Errorf("avahi: add the service: %w", err)
	}
	a.group = group
	return nil
}

func (a *avahi) watch() {
	for signal := range a.signals {
		again := false
		switch {
		case signal.Name == "org.freedesktop.DBus.NameOwnerChanged" && len(signal.Body) == 3:
			// avahi started (again): the groups of the one before are gone.
			owner, _ := signal.Body[2].(string)
			again = owner != ""
		case signal.Name == avahiServer+".StateChanged" && len(signal.Body) > 0:
			state, _ := signal.Body[0].(int32)
			again = state == avahiRunning
		case signal.Name == avahiGroup+".StateChanged" && len(signal.Body) > 0:
			a.mu.Lock()
			ours := signal.Path == a.group
			a.mu.Unlock()
			state, _ := signal.Body[0].(int32)
			if ours && (state == groupCollision || state == groupFailure) {
				a.logger.Warnf("avahi could not announce %q by mDNS (state %d): another device has the name", a.name, state)
			}
		}
		if again {
			if err := a.register(); err != nil {
				a.logger.WithError(err).Warn("Not announced by mDNS again after avahi restarted")
			} else {
				a.logger.Debug("Announced by mDNS through avahi again")
			}
		}
	}
}

func (a *avahi) Shutdown() {
	a.mu.Lock()
	a.done = true
	if a.group != "" {
		_ = a.conn.Object(avahiService, a.group).Call(avahiGroup+".Free", 0).Err
		a.group = ""
	}
	a.mu.Unlock()
	a.conn.RemoveSignal(a.signals)
	close(a.signals)
	_ = a.conn.Close()
}

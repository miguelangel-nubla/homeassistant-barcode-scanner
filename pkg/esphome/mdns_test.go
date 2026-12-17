package esphome

import (
	"context"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/libp2p/zeroconf/v2"
	"github.com/sirupsen/logrus"
)

func startAnnounced(t *testing.T) (server *Server, name string, port int) {
	t.Helper()
	logger := logrus.New()
	logger.SetLevel(logrus.PanicLevel)
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port = listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	name = NodeName("mdns-test-" + time.Now().Format("150405.000000"))
	server = NewServer(&Config{Key: testKey, Name: name, FriendlyName: "Test", Version: "test", Port: port, MDNS: true}, logger)
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Stop() })
	if server.mdns == nil {
		t.Skip("no multicast interface to announce on")
	}
	return server, name, port
}

// lookup finds the service by mDNS, as Home Assistant does.
func lookup(t *testing.T, name string) *zeroconf.ServiceEntry {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	entries := make(chan *zeroconf.ServiceEntry, 4)
	go func() {
		// It closes entries when ctx ends.
		_ = zeroconf.Lookup(ctx, name, serviceType, "local.", entries)
	}()
	for entry := range entries {
		if len(entry.AddrIPv4)+len(entry.AddrIPv6) > 0 {
			return entry
		}
	}
	t.Fatal("the bridge was not found by mDNS, with its addresses")
	return nil
}

func avahiRuns() bool {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return false
	}
	defer func() { _ = conn.Close() }()
	var owned bool
	return conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, avahiService).Store(&owned) == nil && owned
}

// With no avahi, the program answers for the service itself, under the machine's name and with
// the addresses its interfaces have now.
func TestMDNSWithoutAvahiAnswersAsTheMachine(t *testing.T) {
	if avahiRuns() {
		t.Skip("avahi runs here: TestMDNSThroughAvahi")
	}
	_, name, port := startAnnounced(t)
	entry := lookup(t, name)

	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	host, _, _ = strings.Cut(host, ".")
	if want := host + ".local."; entry.HostName != want {
		t.Errorf("announced under host name %q, want the machine's, %q", entry.HostName, want)
	}
	if entry.Port != port {
		t.Errorf("announced port %d, want %d", entry.Port, port)
	}
	own := map[string]bool{}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, addr := range addrs {
		if ipnet, ok := addr.(*net.IPNet); ok {
			own[ipnet.IP.String()] = true
		}
	}
	for _, ip := range append(entry.AddrIPv4, entry.AddrIPv6...) {
		if !own[ip.String()] {
			t.Errorf("announced %s, which no interface has", ip)
		}
	}
}

// Where avahi runs, avahi announces the service, under its host name: the program has no
// responder of its own to disagree with avahi about the machine's addresses.
func TestMDNSThroughAvahi(t *testing.T) {
	if !avahiRuns() {
		t.Skip("no avahi on the system bus")
	}
	server, name, port := startAnnounced(t)
	if _, ok := server.mdns.(*avahi); !ok {
		t.Fatalf("announced by %T, not through avahi", server.mdns)
	}

	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	avahiServer := conn.Object(avahiService, "/")
	var fqdn string
	if err := avahiServer.Call(avahiServer.Destination()+".Server.GetHostNameFqdn", 0).Store(&fqdn); err != nil {
		t.Fatal(err)
	}
	// avahi's own answer for the service: what it announces on the network.
	var (
		iface, proto                   int32
		gotName, gotType, domain, host string
		aproto                         int32
		address                        string
		gotPort                        uint16
		txt                            [][]byte
		flags                          uint32
	)
	err = avahiServer.Call(avahiService+".Server.ResolveService", 0, int32(-1), int32(-1), name, serviceType, "", int32(-1), uint32(0)).
		Store(&iface, &proto, &gotName, &gotType, &domain, &host, &aproto, &address, &gotPort, &txt, &flags)
	if err != nil {
		t.Fatal(err)
	}
	if host != fqdn {
		t.Errorf("avahi announces the service on host %q, want its own, %q", host, fqdn)
	}
	if int(gotPort) != port {
		t.Errorf("announced port %d, want %d", gotPort, port)
	}
	found := false
	for _, entry := range txt {
		found = found || strings.HasPrefix(string(entry), "mac=")
	}
	if !found {
		t.Errorf("the TXT record has no mac: %q", txt)
	}
}

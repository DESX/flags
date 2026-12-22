package app

import (
	"fmt"
	"net"
	"strconv"
)

// portAttempts is how many consecutive ports are tried before letting the
// operating system choose one.
const portAttempts = 100

// Listen opens the bind address on the first free port at or after port.
//
// Binding "localhost" covers both 127.0.0.1 and ::1. A port held by another
// program on just one of them counts as busy; otherwise the browser, which may
// try either address for "localhost", could reach that other program.
func Listen(bind string, port int) ([]net.Listener, int, error) {
	hosts := []string{bind}
	if bind == "localhost" {
		hosts = []string{"127.0.0.1"}
		if probe, err := net.Listen("tcp6", "[::1]:0"); err == nil {
			probe.Close()
			hosts = append(hosts, "::1")
		}
	}
	// Fail straight away, with the real reason, if the address itself is bad.
	for _, host := range hosts {
		probe, err := listenOn(host, 0)
		if err != nil {
			return nil, 0, fmt.Errorf("cannot listen on %s: %w", host, err)
		}
		probe.Close()
	}
	for p := port; p < port+portAttempts && p <= 65535; p++ {
		if listeners, err := listenAll(hosts, p); err == nil {
			return listeners, p, nil
		}
	}
	var lastErr error
	for i := 0; i < 10; i++ {
		first, err := listenOn(hosts[0], 0)
		if err != nil {
			return nil, 0, err
		}
		p := first.Addr().(*net.TCPAddr).Port
		rest, err := listenAll(hosts[1:], p)
		if err == nil {
			return append([]net.Listener{first}, rest...), p, nil
		}
		first.Close()
		lastErr = err
	}
	return nil, 0, fmt.Errorf("no free port found: %w", lastErr)
}

func listenOn(host string, port int) (net.Listener, error) {
	network := "tcp"
	if ip := net.ParseIP(host); ip != nil && ip.To4() != nil {
		network = "tcp4" // otherwise Go turns 0.0.0.0 into the IPv6 wildcard too
	}
	return net.Listen(network, net.JoinHostPort(host, strconv.Itoa(port)))
}

func listenAll(hosts []string, port int) ([]net.Listener, error) {
	var listeners []net.Listener
	for _, host := range hosts {
		l, err := listenOn(host, port)
		if err != nil {
			for _, open := range listeners {
				open.Close()
			}
			return nil, err
		}
		listeners = append(listeners, l)
	}
	return listeners, nil
}

// isLoopback reports whether bind is reachable from this machine only.
func isLoopback(bind string) bool {
	if bind == "localhost" {
		return true
	}
	ip := net.ParseIP(bind)
	return ip != nil && ip.IsLoopback()
}

// browseURL is the address to open on this machine for a given bind address.
func browseURL(bind string, port int) string {
	host := bind
	if ip := net.ParseIP(bind); ip != nil && ip.IsUnspecified() {
		host = "localhost"
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(port))
}

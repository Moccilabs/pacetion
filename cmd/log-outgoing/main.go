// Command log-outgoing runs next to Pacetion in the browser tests and writes a line for everything
// that the container asks of a server outside of its own network: each name that it looks up, and
// each address that it connects to. It is part of no release.
package main

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"log"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

func main() {
	log.SetFlags(0)
	// Docker asks this server for the names that belong to none of its containers: see offline.yaml.
	names, err := net.ListenPacket("udp", "127.0.0.1:53")
	if err != nil {
		log.Fatal(err)
	}
	go logNames(names)
	logAddresses()
}

func logNames(server net.PacketConn) {
	query := make([]byte, 1500)
	for {
		n, client, err := server.ReadFrom(query)
		if err != nil {
			log.Fatal(err)
		}
		name, ok := nameIn(query[:n])
		if !ok {
			continue
		}
		log.Printf("outgoing name %s", name)
		// The same query as an answer: this name does not exist.
		query[2], query[3] = query[2]|0x80, 0x83
		if _, err := server.WriteTo(query[:n], client); err != nil {
			log.Print(err)
		}
	}
}

// nameIn returns the name that a DNS query asks for. It follows a header of 12 bytes, in parts that
// begin with their length.
func nameIn(query []byte) (string, bool) {
	var parts []string
	for i := 12; i < len(query); {
		size := int(query[i])
		if size == 0 {
			return strings.Join(parts, "."), len(parts) > 0
		}
		if i+1+size > len(query) {
			break
		}
		parts = append(parts, string(query[i+1:i+1+size]))
		i += 1 + size
	}
	return "", false
}

// logAddresses looks often enough: nothing outside answers, so a connection stays for as long as its
// program waits.
func logAddresses() {
	seen := map[netip.AddrPort]bool{}
	for ; ; time.Sleep(20 * time.Millisecond) {
		own := ownNetworks()
		for _, table := range []string{"tcp", "tcp6", "udp", "udp6"} {
			for _, remote := range remotes("/proc/net/" + table) {
				a := remote.Addr()
				if seen[remote] || a.IsUnspecified() || a.IsLoopback() || slices.ContainsFunc(own, func(p netip.Prefix) bool { return p.Contains(a) }) {
					continue
				}
				seen[remote] = true
				log.Printf("outgoing address %s", remote)
			}
		}
	}
}

func ownNetworks() (own []netip.Prefix) {
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		log.Fatal(err)
	}
	for _, a := range addresses {
		if prefix, err := netip.ParsePrefix(a.String()); err == nil {
			own = append(own, prefix.Masked())
		}
	}
	return own
}

func remotes(table string) (found []netip.AddrPort) {
	file, err := os.Open(table) //nolint:gosec // one of four names
	if err != nil {
		return nil // no IPv6 here
	}
	defer func() { _ = file.Close() }()
	lines := bufio.NewScanner(file)
	lines.Scan() // the titles
	for lines.Scan() {
		fields := strings.Fields(lines.Text())
		if len(fields) < 3 {
			continue
		}
		remote, err := parseRemote(fields[2])
		if err != nil {
			log.Fatal(err)
		}
		found = append(found, remote)
	}
	return found
}

// parseRemote reads an address as the kernel prints it: groups of 4 bytes, each of them backwards.
func parseRemote(s string) (netip.AddrPort, error) {
	digits, port, _ := strings.Cut(s, ":")
	raw, err := hex.DecodeString(digits)
	if err != nil {
		return netip.AddrPort{}, fmt.Errorf("read the address %q: %w", s, err)
	}
	for group := range slices.Chunk(raw, 4) {
		slices.Reverse(group)
	}
	address, ok := netip.AddrFromSlice(raw)
	if !ok {
		return netip.AddrPort{}, fmt.Errorf("read the address %q", s)
	}
	number, err := strconv.ParseUint(port, 16, 16)
	if err != nil {
		return netip.AddrPort{}, fmt.Errorf("read the port of %q: %w", s, err)
	}
	return netip.AddrPortFrom(address.Unmap(), uint16(number)), nil
}

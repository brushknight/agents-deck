package main

import "strings"

// Boards can store only four hosts. Explicit preferences come first so a LAN
// address remains reachable on computers with several virtual network adapters.
func advertisedDeviceHosts(preferred []string, hostname string, ips []string) []string {
	var hosts []string
	seen := make(map[string]bool)
	add := func(host string) {
		host = strings.TrimSpace(host)
		key := strings.ToLower(host)
		if host != "" && !seen[key] {
			seen[key] = true
			hosts = append(hosts, host)
		}
	}
	for _, host := range preferred {
		add(host)
	}
	add(hostname)
	for _, ip := range ips {
		add(ip)
	}
	return hosts
}

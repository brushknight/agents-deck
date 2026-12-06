package main

import (
	"reflect"
	"testing"
)

func TestAdvertisedDeviceHosts(t *testing.T) {
	ips := []string{"192.0.2.1", "192.0.2.2", "192.0.2.3", "192.0.2.4"}
	t.Run("preferred LAN survives board host limit", func(t *testing.T) {
		got := advertisedDeviceHosts([]string{"192.0.2.4", " DECK.local ", "", "deck.local"}, "deck.local", ips)
		want := []string{"192.0.2.4", "DECK.local", "192.0.2.1", "192.0.2.2", "192.0.2.3"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("hosts = %v; want %v", got, want)
		}
	})
	t.Run("automatic addresses remain the default", func(t *testing.T) {
		got := advertisedDeviceHosts(nil, "deck.local", ips)
		want := append([]string{"deck.local"}, ips...)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("hosts = %v; want %v", got, want)
		}
	})
}

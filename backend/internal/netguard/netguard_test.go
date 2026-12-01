package netguard

import (
	"net/netip"
	"testing"
)

func TestBlockedAddr(t *testing.T) {
	tests := []struct {
		ip   string
		want bool
	}{
		// Alamat publik boleh.
		{ip: "8.8.8.8", want: false},
		{ip: "1.1.1.1", want: false},
		{ip: "2606:4700:4700::1111", want: false},
		{ip: "100.63.255.255", want: false}, // tepat di bawah CGNAT
		{ip: "100.128.0.0", want: false},    // tepat di atas CGNAT
		{ip: "172.15.255.255", want: false}, // tepat di bawah 172.16.0.0/12
		{ip: "172.32.0.0", want: false},     // tepat di atas 172.16.0.0/12
		{ip: "223.255.255.255", want: false},

		// Loopback, privat, link-local.
		{ip: "127.0.0.1", want: true},
		{ip: "127.255.255.254", want: true},
		{ip: "::1", want: true},
		{ip: "10.0.0.1", want: true},
		{ip: "172.16.0.1", want: true},
		{ip: "172.31.255.255", want: true},
		{ip: "192.168.1.1", want: true},
		{ip: "fc00::1", want: true}, // IPv6 ULA
		{ip: "fd12:3456::1", want: true},
		{ip: "169.254.169.254", want: true}, // metadata cloud
		{ip: "fe80::1", want: true},
		{ip: "fe80::1%eth0", want: true},

		// Unspecified, multicast, rentang khusus.
		{ip: "0.0.0.0", want: true},
		{ip: "0.1.2.3", want: true},
		{ip: "::", want: true},
		{ip: "224.0.0.1", want: true},
		{ip: "ff02::1", want: true},
		{ip: "100.64.0.1", want: true}, // CGNAT
		{ip: "192.0.0.8", want: true},
		{ip: "198.18.0.1", want: true},
		{ip: "240.0.0.1", want: true},
		{ip: "255.255.255.255", want: true},
		{ip: "fec0::1", want: true},

		// IPv4 privat yang ditulis atau dibungkus sebagai IPv6.
		{ip: "::ffff:127.0.0.1", want: true},
		{ip: "::ffff:169.254.169.254", want: true},
		{ip: "::ffff:100.64.0.1", want: true}, // rentang dari blockedPrefixes
		{ip: "::ffff:8.8.8.8", want: false},
		{ip: "64:ff9b::7f00:1", want: true}, // NAT64 dari 127.0.0.1
		{ip: "64:ff9b:1::1", want: true},
		{ip: "2002:7f00:1::", want: true}, // 6to4 dari 127.0.0.1
		{ip: "2001::1", want: true},       // Teredo
	}
	for _, tt := range tests {
		t.Run(tt.ip, func(t *testing.T) {
			if got := BlockedAddr(netip.MustParseAddr(tt.ip)); got != tt.want {
				t.Errorf("BlockedAddr(%s) = %v, want %v", tt.ip, got, tt.want)
			}
		})
	}
}

func TestBlockedAddr_Invalid(t *testing.T) {
	if !BlockedAddr(netip.Addr{}) {
		t.Error("BlockedAddr(zero Addr) = false, want true")
	}
}

func TestBlockedHost(t *testing.T) {
	tests := []struct {
		host string
		want bool
	}{
		// Nama domain dan IP publik boleh; alamat nama domain diperiksa lagi saat dial.
		{host: "toko.example", want: false},
		{host: "hooks.toko.example", want: false},
		{host: "TOKO.EXAMPLE.", want: false},
		{host: "8.8.8.8", want: false},
		{host: "2606:4700:4700::1111", want: false},
		{host: "localhost.toko.example", want: false},
		{host: "123.toko.example", want: false}, // label angka di depan tetap nama domain
		{host: "toko-0x1.example", want: false},

		// IP literal yang diblokir.
		{host: "127.0.0.1", want: true},
		{host: "10.1.2.3", want: true},
		{host: "169.254.169.254", want: true},
		{host: "::1", want: true},
		{host: "::ffff:127.0.0.1", want: true},
		{host: "fe80::1%eth0", want: true},

		// localhost dalam berbagai tulisan.
		{host: "localhost", want: true},
		{host: "LOCALHOST", want: true},
		{host: "localhost.", want: true},
		{host: "api.localhost", want: true},

		// Bentuk angka yang dibaca sebagian resolver sebagai 127.0.0.1.
		{host: "2130706433", want: true},
		{host: "127.1", want: true},
		{host: "0x7f.0.0.1", want: true},
		{host: "0x7f000001", want: true},
		{host: "017700000001", want: true},
		{host: "1.2.3", want: true},

		{host: "", want: true},
		{host: ".", want: true},
	}
	for _, tt := range tests {
		t.Run(tt.host, func(t *testing.T) {
			if got := BlockedHost(tt.host); got != tt.want {
				t.Errorf("BlockedHost(%q) = %v, want %v", tt.host, got, tt.want)
			}
		})
	}
}

// Package netguard menentukan alamat jaringan yang tidak boleh dituju webhook PayWaySim (SSRF).
//
// callback_url diisi merchant, jadi tanpa penjaga server PayWaySim bisa dipakai sebagai perantara
// ke jaringan internal: metadata cloud (169.254.169.254), PostgreSQL/Redis di network compose,
// atau localhost. Aturan yang sama dipakai di dua tempat:
//   - BlockedHost saat callback_url diisi (usecase/callbackurl), supaya merchant langsung tahu;
//   - BlockedAddr saat koneksi webhook dibuat (T2.15b), pada IP yang benar-benar dihubungi.
//
// Penjaga kedua yang menentukan: nama domain publik bisa diarahkan DNS ke IP privat kapan saja
// setelah URL diperiksa (DNS rebinding), jadi pemeriksaan input saja tidak cukup.
package netguard

import (
	"net/netip"
	"strings"
)

// blockedPrefixes melengkapi method netip.Addr untuk rentang yang tidak punya method sendiri.
var blockedPrefixes = []netip.Prefix{
	// IPv4
	netip.MustParsePrefix("0.0.0.0/8"),     // "jaringan ini"; 0.0.0.0 bisa sampai ke localhost
	netip.MustParsePrefix("100.64.0.0/10"), // CGNAT, sering dipakai jaringan internal cloud
	netip.MustParsePrefix("192.0.0.0/24"),  // IETF protocol assignments
	netip.MustParsePrefix("198.18.0.0/15"), // benchmarking
	netip.MustParsePrefix("240.0.0.0/4"),   // dicadangkan, termasuk broadcast 255.255.255.255
	// IPv6 yang menyimpan alamat IPv4 di dalamnya, jadi bisa sampai ke IPv4 privat
	netip.MustParsePrefix("64:ff9b::/96"),   // NAT64
	netip.MustParsePrefix("64:ff9b:1::/48"), // NAT64 lokal
	netip.MustParsePrefix("2001::/32"),      // Teredo
	netip.MustParsePrefix("2002::/16"),      // 6to4
	// IPv6 lain
	netip.MustParsePrefix("fec0::/10"), // site-local lama, setara jaringan privat
}

// BlockedAddr melaporkan apakah ip tidak boleh dituju: loopback, privat (RFC 1918, IPv6 ULA),
// link-local (termasuk metadata cloud 169.254.169.254), unspecified (0.0.0.0, ::), multicast,
// dan rentang khusus di blockedPrefixes. Alamat tidak sah juga diblokir.
func BlockedAddr(ip netip.Addr) bool {
	if !ip.IsValid() {
		return true
	}
	// ::ffff:100.64.0.1 adalah 100.64.0.1 yang ditulis sebagai IPv6. Method seperti IsLoopback
	// sudah membukanya sendiri, tetapi Prefix.Contains tidak, jadi dibuka dulu supaya rentang
	// IPv4 di blockedPrefixes berlaku. Zona (fe80::1%eth0) tidak mengubah jenis alamat.
	ip = ip.Unmap().WithZone("")
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() {
		return true
	}
	for _, p := range blockedPrefixes {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// BlockedHost memeriksa host dari URL (tanpa port; IPv6 tanpa kurung siku, seperti hasil
// url.URL.Hostname). Yang diblokir:
//   - IP literal yang diblokir BlockedAddr;
//   - localhost dan subdomain-nya (RFC 6761: selalu loopback);
//   - host berbentuk angka yang bukan IPv4 baku, mis. "2130706433", "127.1", "0x7f.0.0.1".
//     Sebagian resolver (getaddrinfo/inet_aton) membacanya sebagai 127.0.0.1, sedangkan
//     netip.ParseAddr menolaknya; nama domain sungguhan tidak pernah diakhiri label angka.
//
// Nama domain lain dianggap boleh, karena alamatnya baru diketahui saat DNS di-resolve; itu
// urusan BlockedAddr saat dial.
func BlockedHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "" {
		return true
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return BlockedAddr(ip)
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	labels := strings.Split(host, ".")
	return isNumericLabel(labels[len(labels)-1])
}

// isNumericLabel melaporkan apakah label berisi angka saja (desimal) atau berawalan 0x (heksa).
func isNumericLabel(label string) bool {
	if strings.HasPrefix(label, "0x") {
		return true
	}
	if label == "" {
		return false
	}
	for _, r := range label {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

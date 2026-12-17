package main

import (
	"encoding/hex"
	"net"
	"net/netip"
	"os"
	"sort"
	"strconv"
	"strings"
)

func detectIPv6() string {
	data, err := os.ReadFile("/proc/net/if_inet6")
	if err != nil {
		return ""
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	up := map[string]bool{}
	for _, i := range interfaces {
		up[i.Name] = i.Flags&net.FlagUp != 0 && i.Flags&(net.FlagLoopback|net.FlagPointToPoint) == 0
	}
	return ipv6Candidates(string(data), up)
}

func ipv6Candidates(data string, up map[string]bool) string {
	var found []string
	for _, line := range strings.Split(data, "\n") {
		f := strings.Fields(line)
		if len(f) != 6 || !up[f[5]] || f[3] != "00" {
			continue
		}
		flags, err := strconv.ParseUint(f[4], 16, 32)
		// Linux IFA_F_TEMPORARY, OPTIMISTIC, DADFAILED, DEPRECATED, TENTATIVE.
		if err != nil || flags&(1|4|8|32|64) != 0 {
			continue
		}
		b, err := hex.DecodeString(f[0])
		if err != nil || len(b) != 16 || b[0]>>5 != 1 {
			continue
		} // 2000::/3
		found = append(found, netip.AddrFrom16([16]byte(b)).String())
	}
	sort.Strings(found)
	if len(found) > 8 {
		found = found[:8]
	}
	return strings.Join(found, ",")
}

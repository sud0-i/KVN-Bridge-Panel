package main

import "testing"

func TestIPv6Candidates(t *testing.T) {
	data := "20010db8000000000000000000000002 02 40 00 80 eth0\n" +
		"20010db8000000000000000000000001 02 40 00 00 eth0\n" +
		"fd000000000000000000000000000003 02 40 00 80 eth0\n" +
		"20010db8000000000000000000000004 02 40 00 80 down\n"
	for _, flag := range []string{"01", "84", "08", "20", "c0", "zz"} {
		data += "20010db8000000000000000000000005 02 40 00 " + flag + " eth0\n"
	}
	if got := ipv6Candidates(data, map[string]bool{"eth0": true}); got != "2001:db8::1,2001:db8::2" {
		t.Fatal(got)
	}
}

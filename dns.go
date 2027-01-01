package main

import (
	"context"
	"net"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
)

var dnsTurn uint32

// useAndroidDNS: Android has no /etc/resolv.conf, so Go can't find a DNS server by itself.
// The Android app passes the phone's DNS servers in HB_DNS ("1.2.3.4,8.8.8.8"); public DNS is the fallback.
func useAndroidDNS() {
	list := os.Getenv("HB_DNS")
	if list == "" {
		if runtime.GOOS != "android" {
			if _, err := os.Stat("/etc/resolv.conf"); err == nil || runtime.GOOS == "windows" {
				return
			}
		}
	}
	var servers []string
	for _, s := range strings.Split(list, ",") {
		if s = strings.TrimSpace(s); s != "" {
			if strings.Contains(s, ":") && !strings.HasPrefix(s, "[") {
				s = "[" + s + "]" // IPv6
			}
			servers = append(servers, s+":53")
		}
	}
	servers = append(servers, "1.1.1.1:53", "8.8.8.8:53")
	net.DefaultResolver = &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			// each attempt starts at the next server, so a server that stopped answering
			// (e.g. after switching from Wi-Fi to mobile data) is skipped on the retry
			d := net.Dialer{Timeout: 4 * time.Second}
			start := int(atomic.AddUint32(&dnsTurn, 1))
			var last error
			for i := range servers {
				c, err := d.DialContext(ctx, network, servers[(start+i)%len(servers)])
				if err == nil {
					return c, nil
				}
				last = err
			}
			return nil, last
		},
	}
}

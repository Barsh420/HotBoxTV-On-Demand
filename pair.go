package main

// LAN "Import from PC" pairing. One device (the source, e.g. the PC) shows a short code;
// another device on the same network discovers it and pulls the accounts over the local network.
// No cloud: accounts (incl. the Real-Debrid key, Torrentio config and saved logins) copy directly.

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	pairMu   sync.Mutex
	pairCode string
	pairExp  time.Time
	pairUses int
)

const pairTTL = 10 * time.Minute

// genPairCode mints a fresh 6-digit code valid for a short while and a few uses.
func genPairCode() (string, int) {
	pairMu.Lock()
	defer pairMu.Unlock()
	b := make([]byte, 3)
	rand.Read(b)
	n := int(b[0])<<16 | int(b[1])<<8 | int(b[2])
	pairCode = padCode(n%1000000, 6)
	pairExp = time.Now().Add(pairTTL)
	pairUses = 10
	return pairCode, int(pairTTL.Seconds())
}

func validPairCode(code string) bool {
	code = strings.TrimSpace(code)
	pairMu.Lock()
	defer pairMu.Unlock()
	if pairCode == "" || pairUses <= 0 || time.Now().After(pairExp) {
		return false
	}
	if subtle.ConstantTimeCompare([]byte(code), []byte(pairCode)) != 1 {
		return false
	}
	pairUses--
	return true
}

func padCode(n, width int) string {
	s := strconv.Itoa(n)
	for len(s) < width {
		s = "0" + s
	}
	return s
}

func isLoopbackReq(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// isPrivateHost allows only LAN / loopback targets, so the import can't be pointed at the internet.
func isPrivateHost(host string) bool {
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

var pairClient = &http.Client{Timeout: 8 * time.Second}

// GET /api/pair/info — tiny unauthenticated fingerprint so other devices can recognise a HotBoxTV server.
func pairInfo(w http.ResponseWriter) {
	writeJSON(w, 200, map[string]interface{}{"app": "hotboxtv", "name": "HotBoxTV On Demand", "build": buildID})
}

// POST /api/pair/code — loopback only: this device chooses to let another device import from it.
func pairCodeGen(w http.ResponseWriter, r *http.Request) {
	if !isLoopbackReq(r) {
		fail(w, 403, "Not allowed")
		return
	}
	code, ttl := genPairCode()
	writeJSON(w, 200, map[string]interface{}{"code": code, "ttl": ttl, "address": lanAddr()})
}

// lanAddr returns this device's first LAN http address (for the other device to type in if needed).
func lanAddr() string {
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil && !ipn.IP.IsLoopback() {
				return "http://" + ipn.IP.String() + ":" + strconv.Itoa(port)
			}
		}
	}
	return ""
}

// GET /api/pair/export?code=XXXXXX — hand over the account records if the code checks out.
func pairExport(w http.ResponseWriter, r *http.Request) {
	if !validPairCode(r.URL.Query().Get("code")) {
		fail(w, 403, "Wrong or expired code")
		return
	}
	mu.Lock()
	out, err := json.Marshal(map[string]interface{}{"users": users})
	mu.Unlock()
	if err != nil {
		fail(w, 500, "Could not read accounts")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	w.Write(out)
}

type pairCandidate struct {
	Address string `json:"address"`
	Build   string `json:"build"`
}

// GET /api/pair/discover — loopback only: scan the local network for other HotBoxTV servers.
func pairDiscover(w http.ResponseWriter, r *http.Request) {
	if !isLoopbackReq(r) {
		fail(w, 403, "Not allowed")
		return
	}
	writeJSON(w, 200, map[string]interface{}{"devices": scanLAN()})
}

func scanLAN() []pairCandidate {
	ports := map[int]bool{7878: true, port: true}
	selfIPs := map[string]bool{}
	var targets []string
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil || ipn.IP.IsLoopback() {
				continue
			}
			selfIPs[ipn.IP.String()] = true
			ip4 := ipn.IP.To4()
			base := net.IPv4(ip4[0], ip4[1], ip4[2], 0).To4() // scan the /24 around us
			for h := 1; h < 255; h++ {
				targets = append(targets, net.IPv4(base[0], base[1], base[2], byte(h)).String())
			}
		}
	}
	type res struct{ c pairCandidate }
	found := make([]pairCandidate, 0, 4)
	var mu2 sync.Mutex
	sem := make(chan struct{}, 64)
	var wg sync.WaitGroup
	client := &http.Client{Timeout: 500 * time.Millisecond}
	for _, host := range targets {
		if selfIPs[host] {
			continue
		}
		for p := range ports {
			wg.Add(1)
			sem <- struct{}{}
			go func(host string, p int) {
				defer wg.Done()
				defer func() { <-sem }()
				addr := "http://" + host + ":" + strconv.Itoa(p)
				resp, err := client.Get(addr + "/api/pair/info")
				if err != nil {
					return
				}
				defer resp.Body.Close()
				if resp.StatusCode != 200 {
					return
				}
				var info struct{ App, Build string }
				if json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&info) != nil || info.App != "hotboxtv" {
					return
				}
				mu2.Lock()
				found = append(found, pairCandidate{Address: addr, Build: info.Build})
				mu2.Unlock()
			}(host, p)
		}
	}
	wg.Wait()
	return found
}

// POST /api/pair/import {address, code} — loopback only: pull accounts from another device and merge them in.
func pairImport(w http.ResponseWriter, r *http.Request) {
	if !isLoopbackReq(r) {
		fail(w, 403, "Not allowed")
		return
	}
	var req struct{ Address, Code string }
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	if json.Unmarshal(body, &req) != nil || req.Address == "" || req.Code == "" {
		fail(w, 400, "Need the PC address and the code")
		return
	}
	u, err := url.Parse(strings.TrimSpace(req.Address))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		fail(w, 400, "That address doesn't look right")
		return
	}
	if !isPrivateHost(u.Hostname()) {
		fail(w, 400, "Import only works with a device on your own network")
		return
	}
	resp, err := pairClient.Get(strings.TrimRight(u.String(), "/") + "/api/pair/export?code=" + url.QueryEscape(strings.TrimSpace(req.Code)))
	if err != nil {
		fail(w, 502, "Couldn't reach that device - check it's on and the address is right")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == 403 {
		fail(w, 403, "Wrong or expired code - make a new one on the PC and try again")
		return
	}
	if resp.StatusCode != 200 {
		fail(w, 502, "That device refused the import")
		return
	}
	var payload struct {
		Users map[string]*User `json:"users"`
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if json.Unmarshal(data, &payload) != nil || payload.Users == nil {
		fail(w, 502, "The data from that device wasn't readable")
		return
	}

	imported := []string{}
	skipped := []string{}
	mu.Lock()
	have := map[string]bool{}
	for _, lu := range users {
		have[strings.ToLower(lu.Username)] = true
	}
	for _, su := range payload.Users {
		if su == nil || strings.TrimSpace(su.Username) == "" {
			continue
		}
		if have[strings.ToLower(su.Username)] {
			skipped = append(skipped, su.Username)
			continue
		}
		id := su.ID
		if id == "" || users[id] != nil {
			id = randHex(8)
		}
		su.ID = id
		for _, p := range su.Profiles {
			fixProfile(p)
		}
		users[id] = su
		have[strings.ToLower(su.Username)] = true
		imported = append(imported, su.Username)
	}
	flush()
	mu.Unlock()

	writeJSON(w, 200, map[string]interface{}{"imported": imported, "skipped": skipped})
}

// HotBoxTV On Demand - native Windows server (Go port of server.js).
// One self-contained exe: embeds the web app, keeps accounts/profiles in ./data, same data format as the Node version.
package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

//go:embed public
var content embed.FS

// buildID identifies this build (set with -ldflags "-X main.buildID=..."). The LG TV app uses it to replace
// a server from an older install that is still running.
var buildID = "dev"

var (
	port          = 7878
	allowRegister = true
	allowPrivate  = false
	traktID       string
	traktSecret   string
	dataDir       string
	usersFile     string
	secret        []byte
	pubFS         fs.FS
	proxyClient   *http.Client

	mu    sync.Mutex
	users = map[string]*User{}

	failMu sync.Mutex
	fails  = map[string][]time.Time{}

	nameRe   = regexp.MustCompile(`^[a-z0-9_.-]{3,32}$`)
	nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)
	rdKeyRe  = regexp.MustCompile(`^[A-Za-z0-9]{20,80}$`)
	profRe   = regexp.MustCompile(`^/api/profiles/([a-f0-9]+)$`)
	rdClient = &http.Client{Timeout: 12 * time.Second}
)

type RD struct {
	Key   string `json:"key"`
	Nocam bool   `json:"nocam"` // legacy (pre-options); kept so old saved data still loads
	No4k  bool   `json:"no4k"`  // legacy
	// Torrentio options (see torrentioURL). Codes match torrentio.strem.fun exactly.
	Sort       string   `json:"sort"`       // qualityseeders(default)|qualitysize|seeders|size
	Limit      int      `json:"limit"`      // max results per quality (0 = all)
	Languages  []string `json:"languages"`  // priority languages, e.g. japanese,russian
	Exclude    []string `json:"exclude"`    // qualityfilter codes, e.g. scr,cam,4k
	Providers  []string `json:"providers"`  // selected provider subset (empty = all)
	MinSeeders int      `json:"minseeders"` // hide torrents with fewer seeders (0 = off; only without debrid)
	SizeLimit  string   `json:"sizelimit"`  // sizefilter value, e.g. "2GB" or "2GB,500MB"
	Provider   string   `json:"provider"`   // debrid provider code (realdebrid default); "none" = no debrid
	Username   string   `json:"username"`
	Premium    bool     `json:"premium"`
	Expires    string   `json:"expires"`
}

// debrid providers Torrentio supports; the code is the URL param name (value is the key).
var debridProviders = map[string]bool{"realdebrid": true, "premiumize": true, "alldebrid": true, "debridlink": true, "easydebrid": true, "offcloud": true, "torbox": true, "putio": true, "highway": true}

var sizeChars = regexp.MustCompile(`[^0-9.,A-Za-z]`)

func sanitizeSize(s string) string {
	s = sizeChars.ReplaceAllString(strings.TrimSpace(s), "")
	if len(s) > 20 {
		s = s[:20]
	}
	return s
}

type Profile struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Emoji    string          `json:"emoji"`
	Addons   json.RawMessage `json:"addons"`
	Favs     json.RawMessage `json:"favs"`
	Progress json.RawMessage `json:"progress"`
}

type User struct {
	ID       string          `json:"id"`
	Username string          `json:"username"`
	Salt     string          `json:"salt"`
	Hash     string          `json:"hash"`
	Profiles []*Profile      `json:"profiles"`
	RD       *RD             `json:"rd"`
	Settings json.RawMessage `json:"settings"`
}

// ---------- small helpers ----------

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func sign(s string) string {
	h := hmac.New(sha256.New, secret)
	h.Write([]byte(s))
	return b64(h.Sum(nil))
}

func makeToken(uid string) string {
	p, _ := json.Marshal(map[string]interface{}{"u": uid, "e": time.Now().UnixMilli() + 90*86400*1000})
	ps := b64(p)
	return ps + "." + sign(ps)
}

func readToken(t string) string {
	parts := strings.Split(t, ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return ""
	}
	if !hmac.Equal([]byte(parts[1]), []byte(sign(parts[0]))) {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return ""
	}
	var o struct {
		U string `json:"u"`
		E int64  `json:"e"`
	}
	if json.Unmarshal(raw, &o) != nil || o.E <= time.Now().UnixMilli() {
		return ""
	}
	return o.U
}

// Same scrypt parameters as Node's crypto.scryptSync (N=16384, r=8, p=1), so existing data keeps working.
func hashPw(pw, salt string) string {
	k, err := scryptKey([]byte(pw), []byte(salt), 16384, 8, 1, 64)
	if err != nil {
		return ""
	}
	return hex.EncodeToString(k)
}

func sameHash(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func trunc(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

func clientIP(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

func tooMany(ip string) bool {
	failMu.Lock()
	defer failMu.Unlock()
	cut := time.Now().Add(-10 * time.Minute)
	var keep []time.Time
	for _, t := range fails[ip] {
		if t.After(cut) {
			keep = append(keep, t)
		}
	}
	fails[ip] = keep
	return len(keep) >= 10
}

func noteFail(ip string) {
	failMu.Lock()
	defer failMu.Unlock()
	fails[ip] = append(fails[ip], time.Now())
}

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	b, err := json.Marshal(v)
	if err != nil {
		code = 500
		b = []byte(`{"error":"Server error"}`)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	w.Write(b)
}

func fail(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]interface{}{"error": msg})
}

func readBody(w http.ResponseWriter, r *http.Request) (map[string]json.RawMessage, error) {
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, errors.New("Body too large")
	}
	m := map[string]json.RawMessage{}
	if len(bytes.TrimSpace(data)) == 0 {
		return m, nil
	}
	if err := json.Unmarshal(data, &m); err != nil || m == nil {
		return nil, errors.New("Bad JSON")
	}
	return m, nil
}

func str(m map[string]json.RawMessage, k string) (string, bool) {
	raw, ok := m[k]
	if !ok {
		return "", false
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return "", false
	}
	return s, true
}

func boolean(m map[string]json.RawMessage, k string) bool {
	raw, ok := m[k]
	if !ok {
		return false
	}
	var b bool
	json.Unmarshal(raw, &b)
	return b
}

func isArray(raw []byte) bool  { return bytes.HasPrefix(bytes.TrimSpace(raw), []byte("[")) }
func isObject(raw []byte) bool { return bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) }

func capArray(raw json.RawMessage, n int) (json.RawMessage, bool) {
	if !isArray(raw) {
		return nil, false
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return nil, false
	}
	if items == nil {
		items = []json.RawMessage{}
	}
	if len(items) > n {
		items = items[:n]
	}
	out, err := json.Marshal(items)
	if err != nil {
		return nil, false
	}
	return out, true
}

// ---------- data ----------

func fixProfile(p *Profile) {
	if len(p.Addons) == 0 {
		p.Addons = json.RawMessage("null")
	}
	if len(p.Favs) == 0 || string(p.Favs) == "null" {
		p.Favs = json.RawMessage("[]")
	}
	if len(p.Progress) == 0 || string(p.Progress) == "null" {
		p.Progress = json.RawMessage("{}")
	}
}

func newProfile(name, emoji string, addons json.RawMessage) *Profile {
	name = trunc(name, 24)
	if name == "" {
		name = "Profile"
	}
	emoji = trunc(emoji, 8)
	if emoji == "" {
		emoji = "🎯"
	}
	p := &Profile{ID: randHex(6), Name: name, Emoji: emoji, Addons: addons}
	fixProfile(p)
	return p
}

func loadUsers() {
	if b, err := os.ReadFile(usersFile); err == nil {
		json.Unmarshal(b, &users)
	}
	if users == nil {
		users = map[string]*User{}
	}
	for _, u := range users {
		for _, p := range u.Profiles {
			fixProfile(p)
		}
	}
}

// flush writes users.json; the caller must hold mu.
func flush() {
	b, err := json.Marshal(users)
	if err != nil {
		return
	}
	tmp := usersFile + ".tmp"
	if os.WriteFile(tmp, b, 0600) == nil {
		os.Rename(tmp, usersFile)
	}
}

const torrentio = "https://torrentio.strem.fun/"

var validSort = map[string]bool{"qualitysize": true, "qualityseeders": true, "seeders": true, "size": true}

// torrentioURL builds the Torrentio manifest URL from the saved options, in the same
// format as torrentio.strem.fun/configure: providers|sort|language|qualityfilter|limit then realdebrid.
// All option values are sanitised to [a-z0-9]+ tokens when stored, so they are URL-safe here.
func torrentioURL(rd *RD) string {
	var parts []string
	if len(rd.Providers) > 0 {
		parts = append(parts, "providers="+strings.Join(rd.Providers, ","))
	}
	if rd.Sort != "" && rd.Sort != "qualityseeders" && validSort[rd.Sort] {
		parts = append(parts, "sort="+rd.Sort)
	}
	if len(rd.Languages) > 0 {
		parts = append(parts, "language="+strings.Join(rd.Languages, ","))
	}
	if len(rd.Exclude) > 0 {
		parts = append(parts, "qualityfilter="+strings.Join(rd.Exclude, ","))
	}
	if rd.Limit > 0 {
		parts = append(parts, "limit="+strconv.Itoa(rd.Limit))
	}
	if rd.MinSeeders > 0 {
		parts = append(parts, "minseeders="+strconv.Itoa(rd.MinSeeders))
	}
	if rd.SizeLimit != "" {
		parts = append(parts, "sizefilter="+rd.SizeLimit)
	}
	// debrid: <provider>=<key> (putio key is "clientid@token"); empty provider means realdebrid (legacy data)
	prov := rd.Provider
	if prov == "" {
		prov = "realdebrid"
	}
	if prov != "none" && debridProviders[prov] && rd.Key != "" {
		parts = append(parts, prov+"="+rd.Key)
	}
	if len(parts) > 0 {
		return torrentio + strings.Join(parts, "|") + "/manifest.json"
	}
	return torrentio + "manifest.json"
}

var safeToken = regexp.MustCompile(`^[a-z0-9]+$`)

// tokenList reads a JSON string array and keeps only safe lowercase [a-z0-9] tokens (max 60).
func tokenList(m map[string]json.RawMessage, k string) []string {
	raw, ok := m[k]
	if !ok {
		return nil
	}
	var a []string
	if json.Unmarshal(raw, &a) != nil {
		return nil
	}
	out := []string{}
	for _, s := range a {
		s = strings.ToLower(strings.TrimSpace(s))
		if safeToken.MatchString(s) {
			out = append(out, s)
		}
		if len(out) >= 60 {
			break
		}
	}
	return out
}

func intOf(m map[string]json.RawMessage, k string) int {
	raw, ok := m[k]
	if !ok {
		return 0
	}
	var n int
	if json.Unmarshal(raw, &n) == nil {
		return n
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if v, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
			return v
		}
	}
	return 0
}

// applyTorrentioOpts copies any Torrentio options present in the request body onto rd.
func applyTorrentioOpts(rd *RD, b map[string]json.RawMessage) {
	if s, ok := str(b, "sort"); ok {
		s = strings.ToLower(strings.TrimSpace(s))
		if validSort[s] {
			rd.Sort = s
		} else {
			rd.Sort = ""
		}
	}
	if _, ok := b["limit"]; ok {
		n := intOf(b, "limit")
		if n < 0 {
			n = 0
		}
		if n > 50 {
			n = 50
		}
		rd.Limit = n
	}
	if _, ok := b["languages"]; ok {
		rd.Languages = tokenList(b, "languages")
	}
	if _, ok := b["exclude"]; ok {
		rd.Exclude = tokenList(b, "exclude")
	}
	if _, ok := b["providers"]; ok {
		rd.Providers = tokenList(b, "providers")
	}
	if _, ok := b["minseeders"]; ok {
		n := intOf(b, "minseeders")
		if n < 0 {
			n = 0
		}
		if n > 1000 {
			n = 1000
		}
		rd.MinSeeders = n
	}
	if _, ok := b["sizelimit"]; ok {
		s, _ := str(b, "sizelimit")
		rd.SizeLimit = sanitizeSize(s)
	}
}

func rdView(rd *RD) interface{} {
	if rd == nil {
		return nil
	}
	var exp interface{}
	if rd.Expires != "" {
		exp = rd.Expires
	}
	prov := rd.Provider
	if prov == "" {
		prov = "realdebrid"
	}
	return map[string]interface{}{"username": rd.Username, "premium": rd.Premium, "expires": exp, "provider": prov,
		"sort": rd.Sort, "limit": rd.Limit, "languages": rd.Languages, "exclude": rd.Exclude, "providers": rd.Providers,
		"minseeders": rd.MinSeeders, "sizelimit": rd.SizeLimit,
		"url": torrentioURL(rd)}
}

func view(u *User) map[string]interface{} {
	return map[string]interface{}{"username": u.Username, "profiles": u.Profiles, "rd": rdView(u.RD), "settings": settingsOf(u)}
}

func settingsOf(u *User) json.RawMessage {
	if len(u.Settings) == 0 || string(u.Settings) == "null" {
		return json.RawMessage("{}")
	}
	return u.Settings
}

func findProfile(u *User, id string) *Profile {
	for _, p := range u.Profiles {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// ---------- Real-Debrid ----------

func checkRd(key string) (*RD, error) {
	if !rdKeyRe.MatchString(key) {
		return nil, errors.New("That does not look like a Real-Debrid API key")
	}
	req, err := http.NewRequest("GET", "https://api.real-debrid.com/rest/1.0/user", nil)
	if err != nil {
		return nil, errors.New("That does not look like a Real-Debrid API key")
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := rdClient.Do(req)
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return nil, errors.New("Real-Debrid did not answer in time")
		}
		return nil, errors.New("Could not reach Real-Debrid")
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return nil, errors.New("Real-Debrid rejected that API key")
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("Real-Debrid answered HTTP %d", resp.StatusCode)
	}
	var j struct {
		Username   string `json:"username"`
		Type       string `json:"type"`
		Expiration string `json:"expiration"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&j) != nil {
		return nil, errors.New("Real-Debrid sent an unexpected answer")
	}
	return &RD{Username: j.Username, Premium: j.Type == "premium", Expires: j.Expiration}, nil
}

// ---------- addon proxy (blocks private addresses at connect time) ----------

var errPrivate = errors.New("private address blocked")

func isPrivateIP(ip net.IP) bool {
	if ip4 := ip.To4(); ip4 != nil && ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
		return true
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified()
}

func guardedTransport() *http.Transport {
	d := &net.Dialer{Timeout: 10 * time.Second}
	if !allowPrivate {
		d.Control = func(network, address string, c syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if i := strings.IndexByte(host, '%'); i >= 0 {
				host = host[:i]
			}
			ip := net.ParseIP(host)
			if ip == nil || isPrivateIP(ip) {
				return errPrivate
			}
			return nil
		}
	}
	return &http.Transport{DialContext: d.DialContext, TLSHandshakeTimeout: 10 * time.Second, MaxIdleConns: 20, IdleConnTimeout: 30 * time.Second}
}

func proxy(w http.ResponseWriter, raw string) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		fail(w, 400, "Bad URL")
		return
	}
	for hop := 0; hop < 5; hop++ {
		if u.Scheme != "http" && u.Scheme != "https" {
			fail(w, 400, "Only http(s) URLs")
			return
		}
		req, err := http.NewRequest("GET", u.String(), nil)
		if err != nil {
			fail(w, 400, "Bad URL")
			return
		}
		req.Header.Set("User-Agent", "HotBoxTV-OnDemand/1.0")
		req.Header.Set("Accept", "application/json,*/*")
		resp, err := proxyClient.Do(req)
		if err != nil {
			msg := err.Error()
			var ue *url.Error
			if errors.As(err, &ue) {
				msg = ue.Err.Error()
			}
			if strings.Contains(msg, "private address blocked") {
				fail(w, 403, "Private addresses are blocked (set allowPrivate in config.json to allow)")
				return
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				fail(w, 502, "Addon timed out")
				return
			}
			fail(w, 502, "Could not reach addon: "+msg)
			return
		}
		if resp.StatusCode >= 300 && resp.StatusCode < 400 && resp.Header.Get("Location") != "" {
			loc, err := u.Parse(resp.Header.Get("Location"))
			resp.Body.Close()
			if err != nil {
				fail(w, 502, "Bad redirect from addon")
				return
			}
			u = loc
			continue
		}
		buf, err := io.ReadAll(io.LimitReader(resp.Body, 8000001))
		resp.Body.Close()
		if err != nil {
			fail(w, 502, "Addon read failed: "+err.Error())
			return
		}
		if len(buf) > 8000000 {
			fail(w, 502, "Addon response too large")
			return
		}
		if !json.Valid(buf) {
			fail(w, 502, fmt.Sprintf("Addon did not return JSON (HTTP %d)", resp.StatusCode))
			return
		}
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			var e struct {
				Err   string `json:"err"`
				Error string `json:"error"`
			}
			json.Unmarshal(buf, &e)
			msg := e.Err
			if msg == "" {
				msg = e.Error
			}
			if msg == "" {
				msg = fmt.Sprintf("Addon answered HTTP %d", resp.StatusCode)
			}
			fail(w, 502, msg)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Final-Url", u.String())
		w.WriteHeader(200)
		w.Write(buf)
		return
	}
	fail(w, 502, "Too many redirects")
}

// ---------- API ----------

func api(w http.ResponseWriter, r *http.Request) {
	p, m := r.URL.Path, r.Method
	switch {
	case p == "/api/register" && m == "POST":
		register(w, r)
		return
	case p == "/api/login" && m == "POST":
		login(w, r)
		return
	case p == "/api/info":
		writeJSON(w, 200, map[string]interface{}{"name": "HotBoxTV On Demand", "build": buildID, "registration": allowRegister, "trakt": traktID != "" && traktSecret != "", "cache": cacheCfg.Enabled})
		return
	case p == "/api/pair/info" && m == "GET":
		pairInfo(w)
		return
	case p == "/api/pair/export" && m == "GET":
		pairExport(w, r)
		return
	case p == "/api/pair/code" && m == "POST":
		pairCodeGen(w, r)
		return
	case p == "/api/pair/discover" && m == "GET":
		pairDiscover(w, r)
		return
	case p == "/api/pair/import" && m == "POST":
		pairImport(w, r)
		return
	}
	if p == "/api/media" && (m == "GET" || m == "HEAD") {
		mediaHandler(w, r)
		return
	}
	if p == "/api/localmedia" && (m == "GET" || m == "HEAD") {
		localMediaHandler(w, r)
		return
	}
	if p == "/api/audio" && m == "GET" { // sound the built-in player can't decode, converted by FFmpeg (audio.go)
		audioHandler(w, r)
		return
	}
	if p == "/api/audio/in" && (m == "GET" || m == "HEAD") {
		audioRelay(w, r)
		return
	}
	uid := readToken(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	mu.Lock()
	u := users[uid]
	mu.Unlock()
	if u == nil {
		fail(w, 401, "Please sign in")
		return
	}
	switch {
	case p == "/api/me" && m == "GET":
		mu.Lock()
		writeJSON(w, 200, view(u))
		mu.Unlock()
	case p == "/api/proxy" && m == "GET":
		proxy(w, r.URL.Query().Get("url"))
	case p == "/api/realdebrid" && m == "PUT":
		setRD(w, r, u)
	case p == "/api/realdebrid" && m == "DELETE":
		delRD(w, u)
	case p == "/api/library" && m == "GET":
		writeJSON(w, 200, libView(r))
	case p == "/api/library" && m == "PUT":
		putLibrary(w, r)
	case p == "/api/rd" && m == "POST":
		rdRelay(w, r, u)
	case strings.HasPrefix(p, "/api/player/") && !isLoopbackReq(r):
		fail(w, 403, "The HotBoxTV player is only for the HotBoxTV window on this computer")
	case p == "/api/player/status" && m == "GET":
		playerStatus(w)
	case p == "/api/player/install" && m == "POST":
		playerInstall(w)
	case p == "/api/player/play" && m == "POST":
		playerPlay(w, r)
	case p == "/api/player/state" && m == "GET":
		playerGetState(w)
	case p == "/api/player/cmd" && m == "POST":
		playerCmd(w, r)
	case p == "/api/audio/status" && m == "GET":
		audioStatus(w)
	case p == "/api/audio/install" && m == "POST":
		audioInstall(w)
	case p == "/api/cache" && m == "GET":
		writeJSON(w, 200, cacheState())
	case p == "/api/cache" && m == "PUT":
		putCache(w, r)
	case p == "/api/cache" && m == "DELETE":
		wipeDir(cacheDir())
		metaMu.Lock()
		metas = map[string]*mediaMeta{}
		metaMu.Unlock()
		writeJSON(w, 200, cacheState())
	case p == "/api/settings" && m == "PUT":
		putSettings(w, r, u)
	case p == "/api/trakt" && m == "POST":
		traktRelay(w, r)
	case p == "/api/password" && m == "POST":
		changePw(w, r, u)
	case p == "/api/profiles" && m == "POST":
		addProfile(w, r, u)
	default:
		if mm := profRe.FindStringSubmatch(p); mm != nil {
			profileRoute(w, r, u, mm[1])
			return
		}
		fail(w, 404, "Not found")
	}
}

func register(w http.ResponseWriter, r *http.Request) {
	if !allowRegister {
		fail(w, 403, "Registration is closed on this server")
		return
	}
	b, err := readBody(w, r)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	name, _ := str(b, "username")
	name = strings.ToLower(strings.TrimSpace(name))
	pw, _ := str(b, "password")
	if !nameRe.MatchString(name) {
		fail(w, 400, "Username: 3-32 letters, numbers, . _ -")
		return
	}
	if utf8.RuneCountInString(pw) < 6 {
		fail(w, 400, "Password must be at least 6 characters")
		return
	}
	var rd *RD
	rk, _ := str(b, "rdKey")
	if key := nonAlnum.ReplaceAllString(rk, ""); key != "" {
		info, cerr := checkRd(key)
		if cerr != nil {
			fail(w, 400, cerr.Error())
			return
		}
		info.Key = key
		info.Exclude = []string{"scr", "cam"} // default: hide cam/screener
		rd = info
	}
	mu.Lock()
	defer mu.Unlock()
	for _, x := range users {
		if x.Username == name {
			fail(w, 409, "That username is taken")
			return
		}
	}
	id, salt := randHex(6), randHex(16)
	u := &User{ID: id, Username: name, Salt: salt, Hash: hashPw(pw, salt), Profiles: []*Profile{newProfile("Main", "🎯", nil)}, RD: rd}
	users[id] = u
	flush()
	resp := view(u)
	resp["token"] = makeToken(id)
	writeJSON(w, 200, resp)
}

func login(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if tooMany(ip) {
		fail(w, 429, "Too many attempts, try again in a few minutes")
		return
	}
	b, err := readBody(w, r)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	name, _ := str(b, "username")
	name = strings.ToLower(strings.TrimSpace(name))
	pw, _ := str(b, "password")
	mu.Lock()
	defer mu.Unlock()
	var u *User
	for _, x := range users {
		if x.Username == name {
			u = x
			break
		}
	}
	if u == nil || !sameHash(hashPw(pw, u.Salt), u.Hash) {
		noteFail(ip)
		writeJSON(w, 401, map[string]interface{}{"error": "Wrong username or password", "noauth": true})
		return
	}
	resp := view(u)
	resp["token"] = makeToken(u.ID)
	writeJSON(w, 200, resp)
}

func putSettings(w http.ResponseWriter, r *http.Request, u *User) {
	b, err := readBody(w, r)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	out, merr := json.Marshal(b)
	if merr != nil || len(out) > 16000 {
		fail(w, 400, "Bad settings")
		return
	}
	mu.Lock()
	defer mu.Unlock()
	u.Settings = out
	flush()
	writeJSON(w, 200, map[string]interface{}{"ok": true})
}

var (
	traktPathRe = regexp.MustCompile(`^/[A-Za-z0-9_/\-?=&.%]*$`)
	traktIDRe   = regexp.MustCompile(`^[A-Za-z0-9]{20,100}$`)
	tokenClean  = regexp.MustCompile(`[^A-Za-z0-9._-]`)
)

// traktRelay forwards a request to api.trakt.tv (and nowhere else) and returns {status, body}.
func traktRelay(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Method   string          `json:"method"`
		Path     string          `json:"path"`
		ClientID string          `json:"clientId"`
		Token    string          `json:"token"`
		Body     json.RawMessage `json:"body"`
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil || json.Unmarshal(data, &b) != nil {
		fail(w, 400, "Bad Trakt request")
		return
	}
	builtin := traktID != "" && traktSecret != "" && b.ClientID == ""
	cid := b.ClientID
	if builtin {
		cid = traktID
	}
	if !traktPathRe.MatchString(b.Path) || strings.Contains(b.Path, "..") || !traktIDRe.MatchString(cid) {
		fail(w, 400, "Bad Trakt request")
		return
	}
	method := "POST"
	if b.Method == "GET" {
		method = "GET"
	}
	var rdr io.Reader
	if method == "POST" {
		body := b.Body
		if len(body) == 0 || string(body) == "null" {
			body = json.RawMessage("{}")
		}
		if builtin && strings.HasPrefix(b.Path, "/oauth/") {
			obj := map[string]interface{}{}
			if json.Unmarshal(body, &obj) != nil || obj == nil {
				obj = map[string]interface{}{}
			}
			obj["client_id"] = traktID
			if b.Path != "/oauth/device/code" {
				obj["client_secret"] = traktSecret
			}
			if nb, merr := json.Marshal(obj); merr == nil {
				body = nb
			}
		}
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, "https://api.trakt.tv"+b.Path, rdr)
	if err != nil {
		fail(w, 400, "Bad Trakt request")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("trakt-api-version", "2")
	req.Header.Set("trakt-api-key", cid)
	req.Header.Set("User-Agent", "HotBoxTV-OnDemand/1.0")
	if b.Token != "" {
		req.Header.Set("Authorization", "Bearer "+tokenClean.ReplaceAllString(b.Token, ""))
	}
	resp, err := rdClient.Do(req)
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			fail(w, 502, "Trakt did not answer in time")
			return
		}
		fail(w, 502, "Could not reach Trakt")
		return
	}
	defer resp.Body.Close()
	buf, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	parsed := json.RawMessage("null")
	if json.Valid(buf) {
		parsed = buf
	}
	writeJSON(w, 200, map[string]interface{}{"status": resp.StatusCode, "body": parsed})
}

func changePw(w http.ResponseWriter, r *http.Request, u *User) {
	b, err := readBody(w, r)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	old, _ := str(b, "old")
	np, _ := str(b, "password")
	mu.Lock()
	defer mu.Unlock()
	if !sameHash(hashPw(old, u.Salt), u.Hash) {
		fail(w, 403, "Current password is wrong")
		return
	}
	if utf8.RuneCountInString(np) < 6 {
		fail(w, 400, "New password must be at least 6 characters")
		return
	}
	u.Salt = randHex(16)
	u.Hash = hashPw(np, u.Salt)
	flush()
	writeJSON(w, 200, map[string]interface{}{"ok": true})
}

func addProfile(w http.ResponseWriter, r *http.Request, u *User) {
	b, err := readBody(w, r)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	name, _ := str(b, "name")
	emoji, _ := str(b, "emoji")
	var addons json.RawMessage
	if raw, ok := b["addons"]; ok && isArray(raw) {
		addons = raw
	}
	mu.Lock()
	defer mu.Unlock()
	if len(u.Profiles) >= 10 {
		fail(w, 400, "Up to 10 profiles per account")
		return
	}
	pr := newProfile(name, emoji, addons)
	u.Profiles = append(u.Profiles, pr)
	flush()
	writeJSON(w, 200, pr)
}

func profileRoute(w http.ResponseWriter, r *http.Request, u *User, id string) {
	switch r.Method {
	case "PUT":
		b, err := readBody(w, r)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		mu.Lock()
		defer mu.Unlock()
		pr := findProfile(u, id)
		if pr == nil {
			fail(w, 404, "No such profile")
			return
		}
		if s, ok := str(b, "name"); ok {
			if t := trunc(s, 24); t != "" {
				pr.Name = t
			}
		}
		if s, ok := str(b, "emoji"); ok {
			pr.Emoji = trunc(s, 8)
		}
		if raw, ok := b["addons"]; ok {
			if v, ok2 := capArray(raw, 60); ok2 {
				pr.Addons = v
			}
		}
		if raw, ok := b["favs"]; ok {
			if v, ok2 := capArray(raw, 2000); ok2 {
				pr.Favs = v
			}
		}
		if raw, ok := b["progress"]; ok && isObject(raw) {
			pr.Progress = raw
		}
		flush()
		writeJSON(w, 200, map[string]interface{}{"ok": true})
	case "DELETE":
		mu.Lock()
		defer mu.Unlock()
		pr := findProfile(u, id)
		if pr == nil {
			fail(w, 404, "No such profile")
			return
		}
		if len(u.Profiles) <= 1 {
			fail(w, 400, "You need at least one profile")
			return
		}
		var keep []*Profile
		for _, x := range u.Profiles {
			if x != pr {
				keep = append(keep, x)
			}
		}
		u.Profiles = keep
		flush()
		writeJSON(w, 200, map[string]interface{}{"ok": true})
	default:
		fail(w, 404, "Not found")
	}
}

func setRD(w http.ResponseWriter, r *http.Request, u *User) {
	b, err := readBody(w, r)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	mu.Lock()
	cur := u.RD
	mu.Unlock()

	// which debrid provider (realdebrid default; "none" = no debrid)
	provider := "realdebrid"
	if cur != nil && cur.Provider != "" {
		provider = cur.Provider
	}
	if p, ok := str(b, "provider"); ok {
		provider = strings.ToLower(strings.TrimSpace(p))
	}
	if provider != "none" && !debridProviders[provider] {
		fail(w, 400, "Unknown debrid provider")
		return
	}

	// the API key (for Put.io: clientid@token)
	k, _ := str(b, "key")
	key := nonAlnum.ReplaceAllString(k, "")
	if provider == "putio" {
		cid := nonAlnum.ReplaceAllString(func() string { s, _ := str(b, "clientid"); return s }(), "")
		tok := nonAlnum.ReplaceAllString(func() string { s, _ := str(b, "token"); return s }(), "")
		if cid != "" || tok != "" {
			key = cid + "@" + tok
		} else {
			key = ""
		}
	}

	// start from the current config so options are preserved; default a fresh one to hide cam/screener
	var info RD
	if cur != nil {
		info = *cur
	} else {
		info.Exclude = []string{"scr", "cam"}
	}

	switch {
	case provider == "none":
		info.Provider, info.Key, info.Username, info.Premium, info.Expires = "none", "", "", false, ""
	case provider == "realdebrid":
		if key != "" {
			ni, cerr := checkRd(key) // validates against Real-Debrid and fills username/premium/expires
			if cerr != nil {
				fail(w, 400, cerr.Error())
				return
			}
			info.Provider, info.Key, info.Username, info.Premium, info.Expires = "realdebrid", key, ni.Username, ni.Premium, ni.Expires
		} else if cur == nil || cur.Provider != "realdebrid" || cur.Key == "" {
			fail(w, 400, "Enter your Real-Debrid API key")
			return
		}
	default: // other debrid providers: stored as-is (not validated), like the Torrentio website
		if key != "" {
			info.Provider, info.Key, info.Username, info.Premium, info.Expires = provider, key, debridLabel[provider], false, ""
		} else if cur == nil || cur.Provider != provider || cur.Key == "" {
			fail(w, 400, "Enter your "+debridLabel[provider]+" API key")
			return
		}
	}

	applyTorrentioOpts(&info, b)

	mu.Lock()
	u.RD = &info
	flush()
	v := rdView(u.RD)
	mu.Unlock()
	writeJSON(w, 200, map[string]interface{}{"rd": v})
}

var debridLabel = map[string]string{"realdebrid": "Real-Debrid", "premiumize": "Premiumize", "alldebrid": "AllDebrid", "debridlink": "DebridLink", "easydebrid": "EasyDebrid", "offcloud": "Offcloud", "torbox": "TorBox", "putio": "Put.io", "highway": "HighWay"}

func delRD(w http.ResponseWriter, u *User) {
	mu.Lock()
	defer mu.Unlock()
	u.RD = nil
	for _, pr := range u.Profiles {
		var items []json.RawMessage
		if !isArray(pr.Addons) || json.Unmarshal(pr.Addons, &items) != nil {
			continue
		}
		out := []json.RawMessage{}
		for _, it := range items {
			var a struct {
				URL string `json:"url"`
			}
			json.Unmarshal(it, &a)
			if !strings.Contains(strings.ToLower(a.URL), "torrentio") {
				out = append(out, it)
			}
		}
		if nb, err := json.Marshal(out); err == nil {
			pr.Addons = nb
		}
	}
	flush()
	writeJSON(w, 200, view(u))
}

// ---------- streaming cache (optional) ----------
// /api/media?url=...&t=token serves a video through the server, keeping 4 MB pieces on disk (size-limited, oldest removed first).

const chunkSize = 4 << 20

type cacheConfig struct {
	Enabled bool   `json:"enabled"`
	LimitGB int    `json:"limitGB"`
	Drive   string `json:"drive"`
}

type mediaMeta struct {
	size int64
	ctyp string
}

type chunkCall struct {
	done chan struct{}
	data []byte
	err  error
}

type driveInfo struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Free  int64  `json:"free"`
}

var (
	cacheCfg     = cacheConfig{LimitGB: 2, Drive: "default"}
	cacheMu      sync.Mutex
	inflight     = map[string]*chunkCall{}
	metaMu       sync.Mutex
	metas        = map[string]*mediaMeta{}
	cacheWritten int64
	mediaClient  *http.Client
	driveRe      = regexp.MustCompile(`^[A-Z]:\\$`)
	rangeRe      = regexp.MustCompile(`^bytes=(\d*)-(\d*)`)
	totalRe      = regexp.MustCompile(`/(\d+)\s*$`)
)

func listDrives() []driveInfo {
	out := []driveInfo{{ID: "default", Label: `App folder (data\cache)`, Free: freeBytes(filepath.VolumeName(dataDir) + `\`)}}
	for c := 'C'; c <= 'Z'; c++ {
		root := string(c) + `:\`
		if _, err := os.Stat(root); err == nil {
			out = append(out, driveInfo{ID: root, Label: root, Free: freeBytes(root)})
		}
	}
	return out
}

func cacheDirFor(c cacheConfig) string {
	if c.Drive == "default" || !driveRe.MatchString(c.Drive) {
		return filepath.Join(dataDir, "cache")
	}
	return filepath.Join(c.Drive, "HotBoxTV-Cache")
}

func cacheDir() string { return cacheDirFor(cacheCfg) }

func loadCacheCfg() {
	if b, err := os.ReadFile(filepath.Join(dataDir, "cache.json")); err == nil {
		json.Unmarshal(b, &cacheCfg)
	}
	if cacheCfg.LimitGB != 1 && cacheCfg.LimitGB != 2 && cacheCfg.LimitGB != 5 && cacheCfg.LimitGB != 10 {
		cacheCfg.LimitGB = 2
	}
	if cacheCfg.Drive == "" {
		cacheCfg.Drive = "default"
	}
	mediaClient = &http.Client{Transport: guardedTransport()}
}

type cacheFile struct {
	path string
	size int64
	mod  time.Time
}

func scanCache(root string) []cacheFile {
	var files []cacheFile
	dirs, err := os.ReadDir(root)
	if err != nil {
		return files
	}
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		sub := filepath.Join(root, d.Name())
		entries, err := os.ReadDir(sub)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if _, aerr := strconv.Atoi(e.Name()); aerr != nil {
				continue
			}
			if info, ierr := e.Info(); ierr == nil {
				files = append(files, cacheFile{filepath.Join(sub, e.Name()), info.Size(), info.ModTime()})
			}
		}
	}
	return files
}

func evict() {
	limit := int64(cacheCfg.LimitGB) << 30
	files := scanCache(cacheDir())
	var total int64
	for _, f := range files {
		total += f.size
	}
	if total <= limit {
		return
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.Before(files[j].mod) })
	for _, f := range files {
		if total <= limit*9/10 {
			break
		}
		if os.Remove(f.path) == nil {
			total -= f.size
		}
	}
}

func cacheState() map[string]interface{} {
	var used int64
	for _, f := range scanCache(cacheDir()) {
		used += f.size
	}
	return map[string]interface{}{"enabled": cacheCfg.Enabled, "limitGB": cacheCfg.LimitGB, "drive": cacheCfg.Drive, "dir": cacheDir(), "drives": listDrives(), "usedBytes": used}
}

// wipeDir only ever removes folders that this app created for its cache.
func wipeDir(d string) {
	base := filepath.Base(d)
	if base == "cache" || base == "HotBoxTV-Cache" {
		os.RemoveAll(d)
	}
}

func putCache(w http.ResponseWriter, r *http.Request) {
	b, err := readBody(w, r)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	var req struct {
		Enabled bool   `json:"enabled"`
		LimitGB int    `json:"limitGB"`
		Drive   string `json:"drive"`
	}
	raw, _ := json.Marshal(b)
	json.Unmarshal(raw, &req)
	old := cacheDir()
	next := cacheConfig{Enabled: req.Enabled, LimitGB: cacheCfg.LimitGB, Drive: cacheCfg.Drive}
	if req.LimitGB == 1 || req.LimitGB == 2 || req.LimitGB == 5 || req.LimitGB == 10 {
		next.LimitGB = req.LimitGB
	}
	for _, d := range listDrives() {
		if d.ID == req.Drive {
			next.Drive = req.Drive
		}
	}
	cacheCfg = next
	if out, merr := json.Marshal(cacheCfg); merr == nil {
		os.WriteFile(filepath.Join(dataDir, "cache.json"), out, 0600)
	}
	if cacheDir() != old {
		wipeDir(old)
	} else {
		evict()
	}
	writeJSON(w, 200, cacheState())
}

func mediaRequest(raw string, rng string, ms time.Duration) (*http.Response, context.CancelFunc, error) {
	ctx, cancel := context.WithTimeout(context.Background(), ms)
	req, err := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	req.Header.Set("User-Agent", "HotBoxTV-OnDemand/1.0")
	req.Header.Set("Range", rng)
	resp, err := mediaClient.Do(req)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	return resp, cancel, nil
}

func getMeta(key, raw string) (*mediaMeta, error) {
	metaMu.Lock()
	m, ok := metas[key]
	metaMu.Unlock()
	if ok {
		return m, nil
	}
	resp, cancel, err := mediaRequest(raw, "bytes=0-0", 20*time.Second)
	if err != nil {
		if strings.Contains(err.Error(), "private address blocked") {
			return nil, errors.New("Private addresses are blocked (set allowPrivate in config.json to allow)")
		}
		return nil, errors.New("Could not reach the stream")
	}
	defer cancel()
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	tm := totalRe.FindStringSubmatch(resp.Header.Get("Content-Range"))
	if resp.StatusCode != 206 || tm == nil {
		return nil, errors.New("This stream does not support ranged downloads")
	}
	size, _ := strconv.ParseInt(tm[1], 10, 64)
	ct := strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0])
	if ct == "" {
		ct = "video/mp4"
	}
	m = &mediaMeta{size: size, ctyp: ct}
	metaMu.Lock()
	metas[key] = m
	metaMu.Unlock()
	return m, nil
}

func fetchChunk(raw string, cs, ce int64) ([]byte, error) {
	resp, cancel, err := mediaRequest(raw, fmt.Sprintf("bytes=%d-%d", cs, ce), 45*time.Second)
	if err != nil {
		return nil, err
	}
	defer cancel()
	defer resp.Body.Close()
	if resp.StatusCode != 206 {
		return nil, errors.New("Upstream refused the range request")
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, ce-cs+2))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) != ce-cs+1 {
		return nil, errors.New("Short read from upstream")
	}
	return b, nil
}

func getChunk(key, raw string, idx, cs, ce int64) ([]byte, error) {
	dir := filepath.Join(cacheDir(), key)
	fp := filepath.Join(dir, strconv.FormatInt(idx, 10))
	if b, err := os.ReadFile(fp); err == nil && int64(len(b)) == ce-cs+1 {
		now := time.Now()
		os.Chtimes(fp, now, now)
		return b, nil
	}
	cacheMu.Lock()
	if c, ok := inflight[fp]; ok {
		cacheMu.Unlock()
		<-c.done
		return c.data, c.err
	}
	c := &chunkCall{done: make(chan struct{})}
	inflight[fp] = c
	cacheMu.Unlock()
	c.data, c.err = fetchChunk(raw, cs, ce)
	if c.err == nil {
		if os.MkdirAll(dir, 0700) == nil {
			tmp := fp + ".tmp"
			if os.WriteFile(tmp, c.data, 0600) == nil {
				os.Rename(tmp, fp)
				cacheMu.Lock()
				cacheWritten += int64(len(c.data))
				doEvict := cacheWritten > 256<<20
				if doEvict {
					cacheWritten = 0
				}
				cacheMu.Unlock()
				if doEvict {
					evict()
				}
			}
		}
	}
	cacheMu.Lock()
	delete(inflight, fp)
	cacheMu.Unlock()
	close(c.done)
	return c.data, c.err
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func mediaHandler(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	uid := readToken(q.Get("t"))
	mu.Lock()
	u := users[uid]
	mu.Unlock()
	if u == nil {
		fail(w, 401, "Please sign in")
		return
	}
	if !cacheCfg.Enabled {
		fail(w, 403, "The streaming cache is turned off")
		return
	}
	raw := q.Get("url")
	pu, err := url.Parse(raw)
	if err != nil || pu.Host == "" || (pu.Scheme != "http" && pu.Scheme != "https") {
		fail(w, 400, "Bad URL")
		return
	}
	sum := sha256.Sum256([]byte(raw))
	key := hex.EncodeToString(sum[:])[:32]
	meta, err := getMeta(key, raw)
	if err != nil {
		fail(w, 502, err.Error())
		return
	}
	size := meta.size
	start, end, status := int64(0), size-1, 200
	if rm := rangeRe.FindStringSubmatch(r.Header.Get("Range")); rm != nil {
		if rm[1] == "" && rm[2] != "" {
			n, _ := strconv.ParseInt(rm[2], 10, 64)
			start = size - n
			if start < 0 {
				start = 0
			}
		} else {
			start, _ = strconv.ParseInt(rm[1], 10, 64)
			if rm[2] != "" {
				e, _ := strconv.ParseInt(rm[2], 10, 64)
				end = min64(size-1, e)
			}
		}
		if start > end || start >= size {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
			w.WriteHeader(416)
			return
		}
		status = 206
	}
	w.Header().Set("Content-Type", meta.ctyp)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
	w.Header().Set("Cache-Control", "no-store")
	if status == 206 {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
	}
	w.WriteHeader(status)
	if r.Method == "HEAD" {
		return
	}
	for pos := start; pos <= end; {
		select {
		case <-r.Context().Done():
			return
		default:
		}
		idx := pos / chunkSize
		cs := idx * chunkSize
		ce := min64(size-1, cs+chunkSize-1)
		b, err := getChunk(key, raw, idx, cs, ce)
		if err != nil {
			return
		}
		from := pos - cs
		to := min64(end, ce) - cs + 1
		if _, werr := w.Write(b[from:to]); werr != nil {
			return
		}
		pos += to - from
		for i := int64(1); i <= 2; i++ {
			n := idx + i
			ncs := n * chunkSize
			if ncs >= size {
				break
			}
			nfp := filepath.Join(cacheDir(), key, strconv.FormatInt(n, 10))
			if _, serr := os.Stat(nfp); serr != nil {
				go getChunk(key, raw, n, ncs, min64(size-1, ncs+chunkSize-1))
			}
		}
	}
}

// ---------- my media (folders on this PC) ----------

var (
	libFolders    []string
	videoExt      = regexp.MustCompile(`(?i)\.(mp4|m4v|mkv|webm|mov|avi|wmv|mpg|mpeg|ts|m2ts|mp3|m4a|flac|ogg|opus|wav)$`)
	mimeByExt     = map[string]string{"mp4": "video/mp4", "m4v": "video/mp4", "webm": "video/webm", "mkv": "video/x-matroska", "mov": "video/quicktime", "avi": "video/x-msvideo", "wmv": "video/x-ms-wmv", "mpg": "video/mpeg", "mpeg": "video/mpeg", "ts": "video/mp2t", "m2ts": "video/mp2t", "mp3": "audio/mpeg", "m4a": "audio/mp4", "flac": "audio/flac", "ogg": "audio/ogg", "opus": "audio/ogg", "wav": "audio/wav"}
	rdPathPost    = regexp.MustCompile(`^/(torrents/addMagnet|torrents/selectFiles/[A-Za-z0-9]+|unrestrict/link)$`)
	rdPathGet     = regexp.MustCompile(`^/torrents/info/[A-Za-z0-9]+$`)
	rdPathDel     = regexp.MustCompile(`^/torrents/delete/[A-Za-z0-9]+$`)
	rdRelayClient = &http.Client{Timeout: 20 * time.Second}
)

type libItem struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Rel    string `json:"rel"`
	Folder string `json:"folder"`
	Size   int64  `json:"size"`
	Ext    string `json:"ext"`
}

func loadLib() {
	libFolders = []string{}
	if b, err := os.ReadFile(filepath.Join(dataDir, "library.json")); err == nil {
		var l struct {
			Folders []string `json:"folders"`
		}
		if json.Unmarshal(b, &l) == nil && l.Folders != nil {
			libFolders = l.Folders
		}
	}
}

func isLocalReq(r *http.Request) bool {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func folderLabel(root string) string {
	b := filepath.Base(root)
	if b == "." || b == "" || b == string(filepath.Separator) {
		return root
	}
	return b
}

func scanLib() []libItem {
	items := []libItem{}
	for fi, root := range libFolders {
		root := root
		fi := fi
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d == nil {
				return nil
			}
			if len(items) >= 5000 {
				return filepath.SkipAll
			}
			rel, rerr := filepath.Rel(root, p)
			if rerr != nil {
				return nil
			}
			rel = filepath.ToSlash(rel)
			if d.IsDir() {
				if rel != "." && strings.Count(rel, "/") >= 8 {
					return filepath.SkipDir
				}
				return nil
			}
			if !videoExt.MatchString(d.Name()) {
				return nil
			}
			info, ierr := d.Info()
			if ierr != nil {
				return nil
			}
			base := d.Name()
			items = append(items, libItem{
				ID:     strconv.Itoa(fi) + ":" + base64.RawURLEncoding.EncodeToString([]byte(rel)),
				Name:   strings.TrimSuffix(base, filepath.Ext(base)),
				Rel:    rel,
				Folder: folderLabel(root),
				Size:   info.Size(),
				Ext:    strings.ToLower(strings.TrimPrefix(filepath.Ext(base), ".")),
			})
			return nil
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Folder+items[i].Rel < items[j].Folder+items[j].Rel })
	return items
}

func libView(r *http.Request) map[string]interface{} {
	return map[string]interface{}{"folders": libFolders, "items": scanLib(), "canEdit": isLocalReq(r)}
}

func putLibrary(w http.ResponseWriter, r *http.Request) {
	if !isLocalReq(r) {
		fail(w, 403, "Folders can only be changed from the PC that runs HotBoxTV")
		return
	}
	b, err := readBody(w, r)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	var in []string
	if raw, ok := b["folders"]; ok {
		json.Unmarshal(raw, &in)
	}
	out := []string{}
	seen := map[string]bool{}
	for _, f := range in {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		st, serr := os.Stat(f)
		if !filepath.IsAbs(f) || serr != nil || !st.IsDir() {
			fail(w, 400, "Not a folder on this PC: "+f)
			return
		}
		f = filepath.Clean(f)
		if !seen[f] && len(out) < 20 {
			seen[f] = true
			out = append(out, f)
		}
	}
	libFolders = out
	if data, merr := json.Marshal(map[string]interface{}{"folders": out}); merr == nil {
		os.WriteFile(filepath.Join(dataDir, "library.json"), data, 0600)
	}
	writeJSON(w, 200, libView(r))
}

func localMediaHandler(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	uid := readToken(q.Get("t"))
	mu.Lock()
	u := users[uid]
	mu.Unlock()
	if u == nil {
		fail(w, 401, "Please sign in")
		return
	}
	parts := strings.SplitN(q.Get("id"), ":", 2)
	if len(parts) != 2 {
		fail(w, 404, "Not found")
		return
	}
	fi, aerr := strconv.Atoi(parts[0])
	relb, derr := base64.RawURLEncoding.DecodeString(parts[1])
	if aerr != nil || derr != nil || fi < 0 || fi >= len(libFolders) {
		fail(w, 404, "Not found")
		return
	}
	root := libFolders[fi]
	full := filepath.Join(root, filepath.FromSlash(string(relb)))
	chk, cerr := filepath.Rel(root, full)
	if cerr != nil || chk == ".." || strings.HasPrefix(chk, ".."+string(filepath.Separator)) || !videoExt.MatchString(full) {
		fail(w, 404, "Not found")
		return
	}
	f, oerr := os.Open(full)
	if oerr != nil {
		fail(w, 404, "Not found")
		return
	}
	defer f.Close()
	st, serr := f.Stat()
	if serr != nil || st.IsDir() {
		fail(w, 404, "Not found")
		return
	}
	ct := mimeByExt[strings.ToLower(strings.TrimPrefix(filepath.Ext(full), "."))]
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, st.Name(), st.ModTime(), f)
}

// rdRelay forwards a small set of Real-Debrid calls (magnet links) using the account's own key.
func rdRelay(w http.ResponseWriter, r *http.Request, u *User) {
	var b struct {
		Method string                 `json:"method"`
		Path   string                 `json:"path"`
		Form   map[string]interface{} `json:"form"`
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil || json.Unmarshal(data, &b) != nil {
		fail(w, 400, "Bad request")
		return
	}
	mu.Lock()
	key := ""
	prov := ""
	if u.RD != nil {
		key = u.RD.Key
		prov = u.RD.Provider
	}
	mu.Unlock()
	if prov == "" {
		prov = "realdebrid"
	}
	if prov != "realdebrid" || key == "" {
		fail(w, 400, "This needs a connected Real-Debrid account (Addons page)")
		return
	}
	method := b.Method
	if method != "POST" && method != "DELETE" {
		method = "GET"
	}
	ok := (method == "POST" && rdPathPost.MatchString(b.Path)) || (method == "GET" && rdPathGet.MatchString(b.Path)) || (method == "DELETE" && rdPathDel.MatchString(b.Path))
	if !ok {
		fail(w, 400, "Not allowed")
		return
	}
	form := url.Values{}
	for k, val := range b.Form {
		form.Set(k, fmt.Sprint(val))
	}
	var rdr io.Reader
	if method == "POST" {
		rdr = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequest(method, "https://api.real-debrid.com/rest/1.0"+b.Path, rdr)
	if err != nil {
		fail(w, 400, "Bad request")
		return
	}
	req.Header.Set("Authorization", "Bearer "+key)
	if method == "POST" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := rdRelayClient.Do(req)
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			fail(w, 502, "Real-Debrid did not answer in time")
			return
		}
		fail(w, 502, "Could not reach Real-Debrid")
		return
	}
	defer resp.Body.Close()
	buf, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	parsed := json.RawMessage("null")
	if json.Valid(buf) {
		parsed = buf
	}
	writeJSON(w, 200, map[string]interface{}{"status": resp.StatusCode, "body": parsed})
}

func writableDir(d string) bool {
	f, err := os.CreateTemp(d, ".wtest-")
	if err != nil {
		return false
	}
	name := f.Name()
	f.Close()
	os.Remove(name)
	return true
}

// ---------- static web app (embedded) ----------

var mimeTypes = map[string]string{
	".html": "text/html; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8",
	".png": "image/png", ".jpg": "image/jpeg", ".ico": "image/x-icon", ".webmanifest": "application/manifest+json", ".svg": "image/svg+xml",
}

func serveStatic(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	data, err := fs.ReadFile(pubFS, name)
	if err != nil {
		w.WriteHeader(404)
		w.Write([]byte("Not found"))
		return
	}
	ext := strings.ToLower(path.Ext(name))
	ct := mimeTypes[ext]
	if ct == "" {
		ct = "application/octet-stream"
	}
	// Version asset URLs: replace __HBV__ with the build id, so references like logo.png?v=__HBV__
	// change whenever the app is rebuilt — this defeats stale browser caches after an update.
	if ext == ".html" || ext == ".js" || ext == ".css" || ext == ".webmanifest" {
		data = bytes.ReplaceAll(data, []byte("__HBV__"), []byte(buildID))
	}
	// Revalidate everything against a build-id ETag: same build -> 304 (cheap), new build -> fresh bytes.
	etag := `"` + buildID + `"`
	if r.Header.Get("If-None-Match") == etag {
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(304)
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", etag)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(200)
	w.Write(data)
}

// ---------- startup ----------

// openBrowser is the fallback when the built-in WebView2 window can't be used (WebView2 Runtime missing):
// an Edge/Chrome app window, else the default browser.
func openBrowser(u string) {
	if runtime.GOOS != "windows" {
		return
	}
	bases := []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LOCALAPPDATA")}
	rels := []string{`Microsoft\Edge\Application\msedge.exe`, `Google\Chrome\Application\chrome.exe`}
	for _, rel := range rels {
		for _, base := range bases {
			if base == "" {
				continue
			}
			p := filepath.Join(base, rel)
			if _, err := os.Stat(p); err == nil {
				exec.Command(p, "--app="+u).Start()
				return
			}
		}
	}
	exec.Command("rundll32", "url.dll,FileProtocolHandler", u).Start()
}

// headless (HOTBOX_HEADLESS=1): run only the server, no window or tray. The Electron app (electron\) starts
// HotBoxTV.exe this way as its background helper and shows the window itself.
var headless = os.Getenv("HOTBOX_HEADLESS") == "1"

func die(msg string) {
	if headless {
		fmt.Fprintln(os.Stderr, msg) // the Electron app reads this and shows it
		os.Exit(1)
	}
	showFatal(msg) // console-less on Windows (GUI build): shows a dialog; prints elsewhere
	os.Exit(1)
}

func main() {
	exe, _ := os.Executable()
	home := filepath.Dir(exe)
	if h := os.Getenv("HOTBOX_HOME"); h != "" {
		home = h // the Electron app: config.json and data\ live next to its HotBoxTV.exe, as with this exe
	}
	var cfg struct {
		Port              int    `json:"port"`
		AllowRegister     *bool  `json:"allowRegister"`
		AllowPrivate      *bool  `json:"allowPrivate"`
		TraktClientID     string `json:"traktClientId"`
		TraktClientSecret string `json:"traktClientSecret"`
	}
	userDir := filepath.Join(os.Getenv("LOCALAPPDATA"), "HotBoxTV On Demand")
	for _, d := range []string{home, userDir} {
		if b, err := os.ReadFile(filepath.Join(d, "config.json")); err == nil {
			json.Unmarshal(b, &cfg)
		}
	}
	if cfg.Port > 0 {
		port = cfg.Port
	}
	if cfg.AllowRegister != nil {
		allowRegister = *cfg.AllowRegister
	}
	traktID = strings.TrimSpace(cfg.TraktClientID)
	traktSecret = strings.TrimSpace(cfg.TraktClientSecret)
	if v := os.Getenv("TRAKT_CLIENT_ID"); v != "" {
		traktID = strings.TrimSpace(v)
	}
	if v := os.Getenv("TRAKT_CLIENT_SECRET"); v != "" {
		traktSecret = strings.TrimSpace(v)
	}
	if cfg.AllowPrivate != nil {
		allowPrivate = *cfg.AllowPrivate
	}
	if v := os.Getenv("PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			port = n
		}
	}
	if v, ok := os.LookupEnv("ALLOW_REGISTER"); ok {
		allowRegister = v != "0"
	}
	if v, ok := os.LookupEnv("ALLOW_PRIVATE"); ok {
		allowPrivate = v == "1"
	}
	dataDir = filepath.Join(home, "data")
	if os.Getenv("LOCALAPPDATA") != "" && !writableDir(home) {
		dataDir = filepath.Join(userDir, "data") // installed under Program Files: keep accounts in the user's profile instead
	}
	if v := os.Getenv("DATA_DIR"); v != "" {
		dataDir = v
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		die("Cannot create the data folder " + dataDir + ": " + err.Error())
	}
	usersFile = filepath.Join(dataDir, "users.json")
	keyFile := filepath.Join(dataDir, "secret.key")
	if b, err := os.ReadFile(keyFile); err == nil && len(b) > 0 {
		secret = b
	} else {
		secret = make([]byte, 32)
		rand.Read(secret)
		os.WriteFile(keyFile, secret, 0600)
	}
	loadUsers()
	loadCacheCfg()
	loadLib()

	sub, err := fs.Sub(content, "public")
	if err != nil {
		die(err.Error())
	}
	pubFS = sub
	proxyClient = &http.Client{
		Transport:     guardedTransport(),
		Timeout:       15 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse },
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			api(w, r)
			return
		}
		serveStatic(w, r)
	})

	useAndroidDNS()
	local := "http://localhost:" + strconv.Itoa(port)
	// LISTEN_ADDR=127.0.0.1 keeps the server private to this device (the Android app uses this).
	ln, err := net.Listen("tcp", os.Getenv("LISTEN_ADDR")+":"+strconv.Itoa(port))
	if err != nil {
		if strings.Contains(err.Error(), "address already in use") || strings.Contains(err.Error(), "Only one usage") {
			fmt.Println("\n  HotBoxTV is already running - opening it.")
			if headless {
				fmt.Fprintln(os.Stderr, "port "+strconv.Itoa(port)+" is already in use")
				os.Exit(3)
			}
			if !focusRunning() { // ask the running HotBoxTV.exe to show its window
				openBrowser(local)
			}
			time.Sleep(800 * time.Millisecond)
			return
		}
		die(err.Error())
	}
	lan := ""
	fmt.Println("\n  HOTBOXTV ON DEMAND is running")
	fmt.Println("  This PC:       " + local)
	if addrs, aerr := net.InterfaceAddrs(); aerr == nil {
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil && !ipn.IP.IsLoopback() {
				u := "http://" + ipn.IP.String() + ":" + strconv.Itoa(port)
				if lan == "" {
					lan = u
				}
				fmt.Println("  Other devices: " + u)
			}
		}
	}
	fmt.Println("  Data folder:   " + dataDir)
	fmt.Println()
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 15 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil {
			die(err.Error())
		}
	}()
	if headless {
		watchParent() // exit with the app that started us (HOTBOX_PARENT_PID)
		select {}
	}
	runTray(local, lan, dataDir) // Windows: opens the app window (WebView2) + tray icon + message loop (blocks). Others: blocks, server runs in the goroutine.
}

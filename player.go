package main

// The HotBoxTV player on Windows: mpv (the engine Stremio's desktop app uses) drawn inside the HotBoxTV
// window. mpv decodes practically everything (Dolby Digital/DTS/TrueHD sound in surround, HEVC, 10-bit,
// HDR, MKV, embedded subtitles). The web app keeps doing what it does for the browser player (resume,
// progress, Trakt, up-next) by polling /api/player/state; the server talks to mpv over its JSON IPC.
//
// Two IPC connections: "ev" observes properties and reads events; "cmd" sends plain-text commands (which
// mpv never answers) after "disable_event all", so nothing ever has to be read from it.

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type playerState struct {
	Active  bool     `json:"active"`
	Gen     int      `json:"gen"`
	T       float64  `json:"t"`
	D       float64  `json:"d"`
	Paused  bool     `json:"paused"`
	EOF     bool     `json:"eof"`
	Volume  float64  `json:"volume"`
	Buffer  bool     `json:"buffering"`
	Error   string   `json:"error,omitempty"`
	Events  []string `json:"events"`
	Started bool     `json:"started"` // the current file has begun playing
}

var (
	plMu    sync.Mutex
	pl      *mpvProc
	plState = playerState{Volume: 100}
	plGen   int
	plFS    bool // the HotBoxTV window was made fullscreen by the player
	plEscFS = true
	mpvDlMu sync.Mutex
	mpvDl   bool
	mpvPct  int
	mpvErr  string
)

type mpvProc struct {
	cmd  *exec.Cmd
	w    io.WriteCloser
	wmu  sync.Mutex
	done chan struct{}
	win  uintptr
}

func mpvName() string {
	if isWindows {
		return "mpv.exe"
	}
	return "mpv"
}

func mpvPath() string {
	if p := os.Getenv("HOTBOX_MPV"); p != "" && fileOK(p) {
		return p
	}
	exe, _ := os.Executable()
	cands := []string{}
	if h := os.Getenv("HOTBOX_HOME"); h != "" {
		cands = append(cands, filepath.Join(h, "mpv", mpvName()))
	}
	cands = append(cands, filepath.Join(filepath.Dir(exe), "mpv", mpvName()), filepath.Join(toolsDir(), "mpv", mpvName()))
	for _, c := range cands {
		if fileOK(c) {
			return c
		}
	}
	return ""
}

// mpvQuote: mpv's length-prefixed quoting, safe for any text (URLs with quotes, spaces, unicode...).
func mpvQuote(s string) string { return "%" + strconv.Itoa(len(s)) + "%" + s }

func (p *mpvProc) send(line string) error {
	p.wmu.Lock()
	defer p.wmu.Unlock()
	if p.w == nil {
		return errors.New("player not running")
	}
	_, err := io.WriteString(p.w, strings.ReplaceAll(line, "\n", " ")+"\n")
	return err
}

func playerEvent(e string) {
	plState.Events = append(plState.Events, e)
	if len(plState.Events) > 20 {
		plState.Events = plState.Events[len(plState.Events)-20:]
	}
}

// writeMpvFiles puts the HotBoxTV key bindings and overlay script where mpv can load them.
func writeMpvFiles() (dir string, err error) {
	dir = filepath.Join(toolsDir(), "mpv-hotbox")
	if err = os.MkdirAll(dir, 0755); err != nil {
		return
	}
	if err = os.WriteFile(filepath.Join(dir, "input.conf"), []byte(mpvInputConf), 0644); err != nil {
		return
	}
	err = os.WriteFile(filepath.Join(dir, "hotbox.lua"), []byte(mpvLua), 0644)
	return
}

func startMpv(win uintptr, lang string, volume float64) (*mpvProc, error) {
	exe := mpvPath()
	if exe == "" {
		return nil, errors.New("the player isn't installed")
	}
	dir, err := writeMpvFiles()
	if err != nil {
		return nil, err
	}
	ipc := mpvIPCPath()
	langs := "eng,en"
	if l := strings.ToLower(strings.TrimSpace(lang)); len(l) >= 2 && len(l) <= 8 && !strings.ContainsAny(l, ", ") && l != "en" && l != "eng" {
		langs = l + "," + langs
	}
	if volume <= 0 || volume > 130 {
		volume = 100
	}
	args := []string{
		"--no-config", "--idle=yes", "--force-window=yes", "--keep-open=yes",
		"--input-ipc-server=" + ipc,
		"--input-default-bindings=yes", "--input-vo-keyboard=yes",
		"--input-conf=" + filepath.Join(dir, "input.conf"),
		"--script=" + filepath.Join(dir, "hotbox.lua"),
		"--osc=yes", "--script-opts=" + mpvOscOpts,
		"--hwdec=auto-safe", "--ytdl=no",
		"--cache=yes", "--demuxer-max-bytes=400MiB", "--demuxer-max-back-bytes=150MiB", "--demuxer-readahead-secs=120",
		"--network-timeout=30", "--user-agent=Mozilla/5.0 HotBoxTV",
		"--alang=" + langs, "--slang=" + langs,
		"--volume=" + strconv.FormatFloat(volume, 'f', 0, 64), "--volume-max=130",
		"--osd-font=Segoe UI", "--osd-font-size=34", "--osd-color=#FFFFFF", "--osd-border-color=#150A26",
		"--cursor-autohide=1500", "--title=HotBoxTV",
		"--log-file=" + filepath.Join(dir, "mpv.log"), "--msg-level=all=warn",
	}
	if win != 0 {
		args = append([]string{"--wid=" + strconv.FormatUint(uint64(win), 10)}, args...)
	}
	cmd := exec.Command(exe, args...)
	hideConsole(cmd)
	var stderr strings.Builder
	cmd.Stderr = &limitedWriter{w: &stderr, left: 4000}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("couldn't start the player: %v", err)
	}
	p := &mpvProc{cmd: cmd, done: make(chan struct{}), win: win}
	go func() { cmd.Wait(); close(p.done) }()

	// connect: event connection first, then the command connection
	var ev, cw io.ReadWriteCloser
	deadline := time.Now().Add(8 * time.Second)
	for {
		select {
		case <-p.done:
			msg := strings.TrimSpace(stderr.String())
			if b, err := os.ReadFile(filepath.Join(dir, "mpv.log")); err == nil && msg == "" {
				msg = strings.TrimSpace(string(b))
				if len(msg) > 600 {
					msg = msg[len(msg)-600:]
				}
			}
			return nil, fmt.Errorf("the player closed while starting %s", strings.TrimSpace(msg))
		default:
		}
		if ev == nil {
			ev, _ = dialMpvIPC(ipc)
		}
		if ev != nil && cw == nil {
			cw, _ = dialMpvIPC(ipc)
		}
		if ev != nil && cw != nil {
			break
		}
		if time.Now().After(deadline) {
			cmd.Process.Kill()
			return nil, errors.New("couldn't connect to the player")
		}
		time.Sleep(60 * time.Millisecond)
	}
	// command connection: silence it, read the one reply, then only ever write plain-text commands
	io.WriteString(cw, `{"command":["disable_event","all"],"request_id":1}`+"\n")
	// wait for its one reply, so no read is still pending when commands are written (Windows serialises them)
	replied := make(chan struct{})
	go func() { bufio.NewReader(cw).ReadString('\n'); close(replied) }()
	select {
	case <-replied:
	case <-time.After(5 * time.Second):
		cmd.Process.Kill()
		return nil, errors.New("the player didn't answer")
	}
	p.w = &silentConn{c: cw}

	// event connection: observe what the web app needs, then read forever
	for i, prop := range []string{"time-pos", "duration", "pause", "eof-reached", "volume", "paused-for-cache", "idle-active"} {
		fmt.Fprintf(ev, `{"command":["observe_property",%d,"%s"]}`+"\n", i+1, prop)
	}
	go readMpvEvents(p, ev)
	go func() {
		<-p.done
		ev.Close()
		cw.Close()
		plMu.Lock()
		if pl == p {
			pl = nil
			plState.Active = false
			playerEvent("closed")
			if plFS {
				setWindowFullscreen(p.win, false)
				plFS = false
			}
		}
		plMu.Unlock()
	}()
	go raiseMpvWindow(win)
	return p, nil
}

// silentConn only writes (the command connection never sends anything back after disable_event).
type silentConn struct{ c io.ReadWriteCloser }

func (s *silentConn) Write(b []byte) (int, error) { return s.c.Write(b) }
func (s *silentConn) Close() error                { return s.c.Close() }

func readMpvEvents(p *mpvProc, ev io.Reader) {
	sc := bufio.NewScanner(ev)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		var m struct {
			Event  string          `json:"event"`
			Name   string          `json:"name"`
			Data   json.RawMessage `json:"data"`
			Args   []string        `json:"args"`
			Reason string          `json:"reason"`
			FErr   string          `json:"file_error"`
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil || m.Event == "" {
			continue
		}
		plMu.Lock()
		if pl != p {
			plMu.Unlock()
			return
		}
		switch m.Event {
		case "property-change":
			var f float64
			var b bool
			switch m.Name {
			case "time-pos":
				if json.Unmarshal(m.Data, &f) == nil {
					plState.T = f
					if f > 0 {
						plState.Started = true
					}
				}
			case "duration":
				if json.Unmarshal(m.Data, &f) == nil {
					plState.D = f
				}
			case "pause":
				if json.Unmarshal(m.Data, &b) == nil {
					plState.Paused = b
				}
			case "eof-reached":
				if json.Unmarshal(m.Data, &b) == nil {
					if b && !plState.EOF {
						playerEvent("ended")
					}
					plState.EOF = b
				}
			case "volume":
				if json.Unmarshal(m.Data, &f) == nil {
					plState.Volume = f
				}
			case "paused-for-cache":
				if json.Unmarshal(m.Data, &b) == nil {
					plState.Buffer = b
				}
			}
		case "end-file":
			if m.Reason == "error" {
				plState.Error = m.FErr
				if plState.Error == "" {
					plState.Error = "this file couldn't be opened"
				}
				playerEvent("error")
			}
		case "client-message":
			if len(m.Args) >= 2 && m.Args[0] == "hotbox" {
				switch m.Args[1] {
				case "fullscreen":
					plFS = !plFS
					setWindowFullscreen(p.win, plFS)
				case "esc":
					if plFS {
						if plEscFS {
							plFS = false
							setWindowFullscreen(p.win, false)
						}
					} else {
						playerEvent("back")
					}
				case "back", "next", "dismiss":
					if m.Args[1] == "back" && plFS {
						plFS = false
						setWindowFullscreen(p.win, false)
					}
					playerEvent(m.Args[1])
				}
			}
		}
		plMu.Unlock()
	}
}

func playerStatus(w http.ResponseWriter) {
	mpvDlMu.Lock()
	defer mpvDlMu.Unlock()
	writeJSON(w, 200, map[string]interface{}{
		"available": mpvPath() != "" && playerSupported(), "supported": playerSupported(), "canDownload": mpvCanDownload(),
		"downloading": mpvDl, "pct": mpvPct, "error": mpvErr,
	})
}

func playerInstall(w http.ResponseWriter) {
	mpvDlMu.Lock()
	defer mpvDlMu.Unlock()
	if mpvPath() != "" {
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	if !mpvCanDownload() {
		fail(w, 400, "The HotBoxTV player can't be installed on this computer.")
		return
	}
	if !mpvDl {
		mpvDl, mpvPct, mpvErr = true, 0, ""
		go func() {
			err := downloadMpv(func(p int) { mpvDlMu.Lock(); mpvPct = p; mpvDlMu.Unlock() })
			mpvDlMu.Lock()
			mpvDl = false
			if err != nil {
				mpvErr = err.Error()
			}
			mpvDlMu.Unlock()
		}()
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// playerPlay: {src, title, start, lang, volume, escExit, hasNext}. src is the video link, or this server's own
// /api/media or /api/localmedia address (made absolute here so mpv can open it).
func playerPlay(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Src     string  `json:"src"`
		Title   string  `json:"title"`
		Start   float64 `json:"start"`
		Lang    string  `json:"lang"`
		Volume  float64 `json:"volume"`
		EscExit *bool   `json:"escExit"`
		HasNext bool    `json:"hasNext"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&b) != nil || b.Src == "" {
		fail(w, 400, "Bad request")
		return
	}
	src := b.Src
	if strings.HasPrefix(src, "/api/") {
		src = "http://127.0.0.1:" + strconv.Itoa(port) + src
	} else if !strings.HasPrefix(src, "http://") && !strings.HasPrefix(src, "https://") {
		fail(w, 400, "Bad URL")
		return
	}
	plMu.Lock()
	p := pl
	plMu.Unlock()
	if p == nil {
		win := appWindowHandle()
		if win == 0 && isWindows {
			fail(w, 409, "The HotBoxTV window wasn't found")
			return
		}
		np, err := startMpv(win, b.Lang, b.Volume)
		if err != nil {
			fail(w, 500, err.Error())
			return
		}
		plMu.Lock()
		if pl != nil { // another request won the race
			np.send("quit")
		} else {
			pl = np
		}
		p = pl
		plMu.Unlock()
	}
	plMu.Lock()
	plGen++
	plState = playerState{Active: true, Gen: plGen, Volume: plState.Volume, Events: []string{}}
	if b.EscExit != nil {
		plEscFS = *b.EscExit
	}
	plMu.Unlock()
	start := "none"
	if b.Start > 1 {
		start = strconv.FormatFloat(b.Start, 'f', 1, 64)
	}
	title := b.Title
	if title == "" {
		title = "HotBoxTV"
	}
	hasNext := "no"
	if b.HasNext {
		hasNext = "yes"
	}
	err := firstErr(
		p.send("set start "+mpvQuote(start)),
		p.send("set force-media-title "+mpvQuote(title)),
		p.send("set pause no"),
		p.send("script-message hotbox-upnext "+mpvQuote("")),
		p.send("script-message hotbox-has-next "+hasNext),
		p.send("loadfile "+mpvQuote(src)+" replace"),
	)
	if err != nil {
		fail(w, 500, "The player stopped responding")
		return
	}
	plMu.Lock()
	gen := plGen
	plMu.Unlock()
	writeJSON(w, 200, map[string]int{"gen": gen})
}

func firstErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

func playerGetState(w http.ResponseWriter) {
	plMu.Lock()
	s := plState
	s.Active = pl != nil && plState.Active
	plState.Events = []string{}
	plMu.Unlock()
	if s.Events == nil {
		s.Events = []string{}
	}
	writeJSON(w, 200, s)
}

// playerCmd: {cmd: stop | pause | resume | seek | osd | upnext | subs, ...}
func playerCmd(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Cmd  string  `json:"cmd"`
		Text string  `json:"text"`
		T    float64 `json:"t"`
		Subs []struct {
			URL  string `json:"url"`
			Lang string `json:"lang"`
		} `json:"subs"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 1<<18)).Decode(&b) != nil {
		fail(w, 400, "Bad request")
		return
	}
	plMu.Lock()
	p := pl
	plMu.Unlock()
	if p == nil {
		writeJSON(w, 200, map[string]bool{"ok": false})
		return
	}
	var err error
	switch b.Cmd {
	case "stop":
		err = p.send("quit")
		go func() {
			select {
			case <-p.done:
			case <-time.After(3 * time.Second):
				p.cmd.Process.Kill()
			}
		}()
	case "pause":
		err = p.send("set pause yes")
	case "resume":
		err = p.send("set pause no")
	case "seek":
		err = p.send("seek " + strconv.FormatFloat(b.T, 'f', 1, 64) + " absolute")
	case "osd":
		err = p.send("show-text " + mpvQuote(b.Text) + " 2500")
	case "upnext":
		err = p.send("script-message hotbox-upnext " + mpvQuote(b.Text))
	case "subs":
		for i, s := range b.Subs {
			if i >= 40 || !(strings.HasPrefix(s.URL, "http://") || strings.HasPrefix(s.URL, "https://")) {
				continue
			}
			lang := s.Lang
			if len(lang) > 12 {
				lang = lang[:12]
			}
			title := strings.ToUpper(lang) + " (addon)"
			err = p.send("sub-add " + mpvQuote(s.URL) + " auto " + mpvQuote(title) + " " + mpvQuote(lang))
		}
	default:
		fail(w, 400, "Unknown command")
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": err == nil})
}

// --- mpv configuration written next to the player ---

// HotBoxTV purple / green on mpv's bottom bar. Unknown keys are ignored by mpv (it only warns).
const mpvOscOpts = "osc-layout=bottombar,osc-seekbarstyle=bar,osc-deadzonesize=0.6,osc-hidetimeout=2200,osc-fadeduration=180," +
	"osc-scalewindowed=1.25,osc-scalefullscreen=1.25,osc-boxalpha=40,osc-timetotal=yes,osc-title=${media-title}," +
	"osc-background_color=#150A26,osc-seekbarfg_color=#39FF14,osc-seekbarbg_color=#3A1D63,osc-seekbar_cache_color=#7A4FC0," +
	"osc-timecode_color=#FFFFFF,osc-title_color=#FFFFFF,osc-buttons_color=#FFFFFF,osc-top_buttons_color=#FFFFFF," +
	"osc-small_buttonsL_color=#FFFFFF,osc-small_buttonsR_color=#FFFFFF,osc-held_element_color=#39FF14,osc-time_pos_color=#FFFFFF"

const mpvInputConf = `# HotBoxTV key bindings (mpv's defaults apply to everything not listed)
ESC          script-message hotbox esc
BS           script-message hotbox back
q            script-message hotbox back
Q            script-message hotbox back
CLOSE_WIN    script-message hotbox back
MBTN_BACK    script-message hotbox back
f            script-message hotbox fullscreen
F            script-message hotbox fullscreen
F11          script-message hotbox fullscreen
MBTN_LEFT_DBL script-message hotbox fullscreen
MBTN_LEFT    cycle pause
n            script-message hotbox next
N            script-message hotbox next
MBTN_FORWARD script-message hotbox next
SPACE        cycle pause
k            cycle pause
RIGHT        seek 10
LEFT         seek -10
l            seek 10
j            seek -10
UP           add volume 5
DOWN         add volume -5
WHEEL_UP     add volume 5
WHEEL_DOWN   add volume -5
m            cycle mute
s            cycle sub
c            cycle sub
a            cycle audio
`

// The HotBoxTV overlay inside mpv: Back / Next episode buttons (top corners, shown with the mouse) and the
// Up next card. Clicks are caught only while the pointer is over a button.
const mpvLua = `-- HotBoxTV overlay for mpv
local assdraw = require 'mp.assdraw'
local ov = mp.create_osd_overlay('ass-events')
local GREEN, PURPLE, WHITE, DARK = '14FF39', '260A15', 'FFFFFF', '1A0B10'
local st = { visible = false, last = 0, hasNext = false, upnext = '', hover = nil, bound = false, btns = {} }

local function esc(s) return (s or ''):gsub('\\', '\\\\'):gsub('{', '\\{'):gsub('}', '\\}') end

local function box(a, x0, y0, x1, y1, r, fill, alpha, border)
  a:new_event()
  a:append(string.format('{\\an7\\pos(0,0)\\bord%d\\shad0\\1c&H%s&\\3c&H%s&\\1a&H%s&\\3a&H10&}', border, fill, GREEN, alpha))
  a:draw_start(); a:round_rect_cw(x0, y0, x1, y1, r); a:draw_stop()
end

local function text(a, x, y, s, size, color, an, bold)
  a:new_event()
  a:append(string.format('{\\an%d\\pos(%d,%d)\\fnSegoe UI\\fs%d\\b%d\\bord0\\shad1\\4c&H000000&\\4a&H60&\\1c&H%s&}%s', an or 7, math.floor(x + 0.5), math.floor(y + 0.5), math.floor(size + 0.5), bold and 1 or 0, color, esc(s)))
end

local function render()
  local w, h = mp.get_osd_size()
  if not w or w <= 0 then return end
  ov.res_x, ov.res_y = w, h
  local a = assdraw.ass_new()
  st.btns = {}
  local s = math.max(0.8, math.min(1.6, h / 900))
  local function button(id, x0, y0, label, primary)
    local bw, bh = (#label * 11 + 44) * s, 44 * s
    local x1, y1 = x0 + bw, y0 + bh
    local hov = st.hover == id
    box(a, x0, y0, x1, y1, 12 * s, primary and (hov and '35E62E' or '1FC420') or (hov and '4A1D7A' or PURPLE), hov and '00' or '20', hov and 2 or 1)
    text(a, (x0 + x1) / 2, (y0 + y1) / 2, label, 20 * s, primary and '0A0410' or WHITE, 5, true)
    st.btns[#st.btns + 1] = { id = id, x0 = x0, y0 = y0, x1 = x1, y1 = y1 }
    return bw
  end
  if st.visible then
    button('back', 24 * s, 22 * s, '\226\134\144  Back')
    if st.hasNext then
      local label = 'Next episode  \226\143\173'
      local bw = (#label * 11 + 44) * s
      button('next', w - 24 * s - bw, 22 * s, label)
    end
  end
  if st.upnext ~= '' then
    local cw, ch = 420 * s, 128 * s
    local x0, y0 = w - cw - 26 * s, h - ch - 120 * s
    box(a, x0, y0, x0 + cw, y0 + ch, 16 * s, DARK, '18', 2)
    local title, sub = st.upnext:match('^(.-)\t(.*)$')
    title = title or st.upnext
    text(a, x0 + 18 * s, y0 + 14 * s, 'Up next', 17 * s, GREEN, 7, true)
    text(a, x0 + 18 * s, y0 + 38 * s, title, 20 * s, WHITE, 7, true)
    if sub and sub ~= '' then text(a, x0 + 18 * s, y0 + 64 * s, sub, 16 * s, 'C9B8E0', 7, false) end
    local bx = x0 + 18 * s
    bx = bx + button('playnow', bx, y0 + ch - 50 * s, 'Play now', true) + 10 * s
    button('dismiss', bx, y0 + ch - 50 * s, 'Dismiss')
  end
  ov.data = a.text
  ov:update()
end

local function click()
  local id = st.hover
  if id == 'back' then mp.commandv('script-message', 'hotbox', 'back')
  elseif id == 'next' or id == 'playnow' then mp.commandv('script-message', 'hotbox', 'next')
  elseif id == 'dismiss' then st.upnext = ''; mp.commandv('script-message', 'hotbox', 'dismiss') end
  render()
end

local function set_hover(id)
  if id == st.hover then return end
  st.hover = id
  if id and not st.bound then
    mp.add_forced_key_binding('MBTN_LEFT', 'hotbox_click', click)
    mp.add_forced_key_binding('MBTN_LEFT_DBL', 'hotbox_dbl', function() end)
    st.bound = true
  elseif not id and st.bound then
    mp.remove_key_binding('hotbox_click'); mp.remove_key_binding('hotbox_dbl')
    st.bound = false
  end
  render()
end

mp.observe_property('mouse-pos', 'native', function(_, m)
  if not m then return end
  st.last = mp.get_time()
  if m.hover and not st.visible then st.visible = true end
  local over = nil
  for _, b in ipairs(st.btns) do
    if m.x >= b.x0 and m.x <= b.x1 and m.y >= b.y0 and m.y <= b.y1 then over = b.id end
  end
  if not st.visible and over ~= 'playnow' and over ~= 'dismiss' then over = nil end
  set_hover(over)
  render()
end)

mp.observe_property('osd-dimensions', 'native', function() render() end)

mp.add_periodic_timer(0.4, function()
  if st.visible and mp.get_time() - st.last > 2.6 and not mp.get_property_bool('pause') and st.hover == nil then
    st.visible = false
    render()
  end
end)

mp.register_script_message('hotbox-has-next', function(v) st.hasNext = (v == 'yes'); render() end)
mp.register_script_message('hotbox-upnext', function(v) st.upnext = v or ''; if st.upnext == '' and (st.hover == 'playnow' or st.hover == 'dismiss') then set_hover(nil) end render() end)
`

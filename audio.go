package main

// Sound for videos whose audio the built-in player can't decode (Dolby Digital AC3/E-AC3, DTS, TrueHD...).
// The browser engine plays the picture as usual; the player then asks /api/audio for just the sound,
// converted live by FFmpeg to AAC stereo, and keeps it in step with the picture.
//
// FFmpeg: HOTBOX_FFMPEG, ffmpeg(.exe) next to the program, the copy HotBoxTV downloaded, or one on PATH.
// On Windows the player offers a one-time download of FFmpeg's official build (BtbN, checked against its
// published SHA-256 list) into %LOCALAPPDATA%\HotBoxTV On Demand\tools.

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ffMu          sync.Mutex
	ffDownloading bool
	ffPct         int
	ffErr         string
	relayKey      = randHex(16)
	relayOnce     sync.Once
	relayClient   *http.Client
	audioSlots    = make(chan struct{}, 4) // at most 4 conversions at once
)

func ffmpegName() string {
	if runtime.GOOS == "windows" {
		return "ffmpeg.exe"
	}
	return "ffmpeg"
}

// toolsDir is where a downloaded FFmpeg lives.
func toolsDir() string {
	if runtime.GOOS == "windows" && os.Getenv("LOCALAPPDATA") != "" {
		return filepath.Join(os.Getenv("LOCALAPPDATA"), "HotBoxTV On Demand", "tools")
	}
	return filepath.Join(dataDir, "tools")
}

func ffmpegPath() string {
	if p := os.Getenv("HOTBOX_FFMPEG"); p != "" && fileOK(p) {
		return p
	}
	exe, _ := os.Executable()
	cands := []string{filepath.Join(filepath.Dir(exe), ffmpegName()), filepath.Join(toolsDir(), ffmpegName())}
	if h := os.Getenv("HOTBOX_HOME"); h != "" {
		cands = append([]string{filepath.Join(h, ffmpegName())}, cands...)
	}
	for _, c := range cands {
		if fileOK(c) {
			return c
		}
	}
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		return p
	}
	return ""
}

func fileOK(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir() && st.Size() > 0
}

func ffArchive() string {
	switch {
	case runtime.GOOS == "windows" && runtime.GOARCH == "amd64":
		return "ffmpeg-master-latest-win64-lgpl.zip"
	case runtime.GOOS == "windows" && runtime.GOARCH == "arm64":
		return "ffmpeg-master-latest-winarm64-lgpl.zip"
	}
	return ""
}

func audioStatus(w http.ResponseWriter) {
	ffMu.Lock()
	defer ffMu.Unlock()
	writeJSON(w, 200, map[string]interface{}{
		"available":   ffmpegPath() != "",
		"canDownload": ffArchive() != "",
		"downloading": ffDownloading,
		"pct":         ffPct,
		"error":       ffErr,
	})
}

func audioInstall(w http.ResponseWriter) {
	ffMu.Lock()
	defer ffMu.Unlock()
	if ffmpegPath() != "" {
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	if ffArchive() == "" {
		fail(w, 400, "Install FFmpeg on this computer to play this kind of sound.")
		return
	}
	if !ffDownloading {
		ffDownloading, ffPct, ffErr = true, 0, ""
		go func() {
			err := downloadFFmpeg()
			ffMu.Lock()
			ffDownloading = false
			if err != nil {
				ffErr = err.Error()
			}
			ffMu.Unlock()
		}()
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

type pctWriter struct {
	n, total int64
}

func (p *pctWriter) Write(b []byte) (int, error) {
	p.n += int64(len(b))
	if p.total > 0 {
		ffMu.Lock()
		ffPct = int(p.n * 100 / p.total)
		ffMu.Unlock()
	}
	return len(b), nil
}

var ffBase = "https://github.com/BtbN/FFmpeg-Builds/releases/download/latest/"

func downloadFFmpeg() error {
	base, name := ffBase, ffArchive()
	cl := &http.Client{Timeout: 20 * time.Minute}
	get := func(u string) (*http.Response, error) {
		req, _ := http.NewRequest("GET", u, nil)
		req.Header.Set("User-Agent", "HotBoxTV")
		resp, err := cl.Do(req)
		if err != nil {
			return nil, errors.New("Couldn't reach the FFmpeg download. Check the internet connection.")
		}
		if resp.StatusCode != 200 {
			resp.Body.Close()
			return nil, fmt.Errorf("The FFmpeg download failed (HTTP %d).", resp.StatusCode)
		}
		return resp, nil
	}
	// expected checksum
	resp, err := get(base + "checksums.sha256")
	if err != nil {
		return err
	}
	want := ""
	sc := bufio.NewScanner(io.LimitReader(resp.Body, 1<<20))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			want = strings.ToLower(f[0])
		}
	}
	resp.Body.Close()
	if len(want) != 64 {
		return errors.New("Couldn't find the checksum for the FFmpeg download.")
	}
	dir := toolsDir()
	if err := os.MkdirAll(dir, 0755); err != nil {
		return errors.New("Couldn't create " + dir)
	}
	tmpZip := filepath.Join(dir, name+".part")
	defer os.Remove(tmpZip)
	resp, err = get(base + name)
	if err != nil {
		return err
	}
	f, err := os.Create(tmpZip)
	if err != nil {
		resp.Body.Close()
		return errors.New("Couldn't save the FFmpeg download.")
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h, &pctWriter{total: resp.ContentLength}), resp.Body)
	resp.Body.Close()
	f.Close()
	if err != nil {
		return errors.New("The FFmpeg download was interrupted. Try again.")
	}
	if hex.EncodeToString(h.Sum(nil)) != want {
		return errors.New("The FFmpeg download failed its security check, so it wasn't used.")
	}
	zr, err := zip.OpenReader(tmpZip)
	if err != nil {
		return errors.New("The FFmpeg download is damaged. Try again.")
	}
	defer zr.Close()
	for _, zf := range zr.File {
		if strings.HasSuffix(strings.ReplaceAll(zf.Name, "\\", "/"), "/bin/"+ffmpegName()) {
			rc, err := zf.Open()
			if err != nil {
				return err
			}
			dst := filepath.Join(dir, ffmpegName())
			tmp := dst + ".new"
			out, err := os.Create(tmp)
			if err != nil {
				rc.Close()
				return errors.New("Couldn't write " + tmp)
			}
			_, err = io.Copy(out, rc)
			rc.Close()
			out.Close()
			if err != nil {
				os.Remove(tmp)
				return errors.New("Couldn't unpack FFmpeg.")
			}
			os.Remove(dst)
			return os.Rename(tmp, dst)
		}
	}
	return errors.New("ffmpeg.exe wasn't found in the download.")
}

// audioRelay lets FFmpeg read remote links through the same private-address guard as the addon proxy.
// Only FFmpeg started by this server knows relayKey.
func audioRelay(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("k") != relayKey {
		fail(w, 403, "Forbidden")
		return
	}
	pu, err := url.Parse(q.Get("u"))
	if err != nil || pu.Host == "" || (pu.Scheme != "http" && pu.Scheme != "https") {
		fail(w, 400, "Bad URL")
		return
	}
	relayOnce.Do(func() { relayClient = &http.Client{Transport: guardedTransport()} })
	req, _ := http.NewRequestWithContext(r.Context(), r.Method, pu.String(), nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 HotBoxTV")
	if rg := r.Header.Get("Range"); rg != "" {
		req.Header.Set("Range", rg)
	}
	resp, err := relayClient.Do(req)
	if err != nil {
		fail(w, 502, "Couldn't reach the video")
		return
	}
	defer resp.Body.Close()
	for _, k := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag"} {
		if v := resp.Header.Get(k); v != "" {
			w.Header().Set(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	if r.Method != "HEAD" {
		io.Copy(w, resp.Body)
	}
}

// audioHandler: GET /api/audio?t=token&src=...&start=seconds -> the video's first audio track as AAC (ADTS) stereo.
// src is the video's link, or this server's own /api/media or /api/localmedia address.
func audioHandler(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	uid := readToken(q.Get("t"))
	mu.Lock()
	u := users[uid]
	mu.Unlock()
	if u == nil {
		fail(w, 401, "Please sign in")
		return
	}
	ff := ffmpegPath()
	if ff == "" {
		fail(w, 503, "FFmpeg isn't installed")
		return
	}
	src := q.Get("src")
	own := "http://127.0.0.1:" + strconv.Itoa(port)
	var input string
	switch {
	case strings.HasPrefix(src, "/api/media?") || strings.HasPrefix(src, "/api/localmedia?"):
		input = own + src
	default:
		pu, err := url.Parse(src)
		if err != nil || pu.Host == "" || (pu.Scheme != "http" && pu.Scheme != "https") {
			fail(w, 400, "Bad URL")
			return
		}
		input = own + "/api/audio/in?k=" + relayKey + "&u=" + url.QueryEscape(src)
	}
	start, _ := strconv.ParseFloat(q.Get("start"), 64)
	if start < 0 {
		start = 0
	}
	track := 0
	if n, err := strconv.Atoi(q.Get("track")); err == nil && n >= 0 && n < 50 {
		track = n
	}

	select {
	case audioSlots <- struct{}{}:
		defer func() { <-audioSlots }()
	case <-time.After(10 * time.Second):
		fail(w, 503, "Too many videos are converting sound right now")
		return
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin",
		"-rw_timeout", "20000000", "-protocol_whitelist", "http,tcp",
		"-ss", strconv.FormatFloat(start, 'f', 3, 64), "-i", input,
		"-map", "0:a:" + strconv.Itoa(track), "-vn", "-sn", "-dn",
		"-c:a", "aac", "-b:a", "192k", "-ac", "2", "-ar", "48000",
		"-f", "adts", "pipe:1"}
	cmd := exec.CommandContext(ctx, ff, args...)
	hideConsole(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		fail(w, 500, "Couldn't start FFmpeg")
		return
	}
	var stderr strings.Builder
	cmd.Stderr = &limitedWriter{w: &stderr, left: 4000}
	if err := cmd.Start(); err != nil {
		fail(w, 500, "Couldn't start FFmpeg")
		return
	}
	defer cmd.Wait()

	buf := make([]byte, 32*1024)
	n, rerr := io.ReadAtLeast(stdout, buf, 1)
	if n == 0 {
		cancel()
		cmd.Wait()
		msg := strings.TrimSpace(stderr.String())
		if strings.Contains(msg, "matches no streams") {
			fail(w, 422, "This video has no sound track")
			return
		}
		if msg == "" && rerr != nil {
			msg = rerr.Error()
		}
		fail(w, 502, "Couldn't convert the sound: "+msg)
		return
	}
	w.Header().Set("Content-Type", "audio/aac")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(200)
	fl, _ := w.(http.Flusher)
	for n > 0 {
		if _, err := w.Write(buf[:n]); err != nil {
			return // the player went away (seek, close): FFmpeg is stopped by the cancelled context
		}
		if fl != nil {
			fl.Flush()
		}
		n, err = stdout.Read(buf)
		if err != nil && n == 0 {
			return
		}
	}
}

type limitedWriter struct {
	w    io.Writer
	left int
}

func (l *limitedWriter) Write(b []byte) (int, error) {
	if l.left > 0 {
		k := len(b)
		if k > l.left {
			k = l.left
		}
		l.w.Write(b[:k])
		l.left -= k
	}
	return len(b), nil
}

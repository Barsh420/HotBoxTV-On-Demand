/* HotBoxTV On Demand - TV remote support.
   Only switches on inside the LG webOS app or a TV browser, so desktop browsers and the Android phone app
   behave exactly as before. Add ?tv=1 to the address to try it in a normal browser.
   - Arrow keys (D-pad) move between buttons, cards and fields; OK/Enter presses them.
   - Back closes the player or the top window instead of quitting the app.
   - Play / Pause / Stop / Fast-forward / Rewind keys on the remote control the video. */
(function () {
  'use strict';
  var ua = navigator.userAgent || '';
  var forced = /[?&]tv=1\b/.test(location.search);
  if (forced) { try { localStorage.setItem('hb_tv', '1'); } catch (e) { } }
  var stored = false; try { stored = localStorage.getItem('hb_tv') === '1'; } catch (e) { }
  var isTv = forced || stored || /Web0S|webOS|SMART-TV|SmartTV|Tizen|Android TV|AFT[A-Z]|BRAVIA|GoogleTV/i.test(ua);
  if (!isTv) return;
  var isAndroidApp = false, isWebOS = /Web0S|webOS/i.test(ua), hasTouch = false;
  document.documentElement.classList.add('hb-tv');

  var css = document.createElement('style');
  css.textContent =
    '.hb-tv :focus{outline:3px solid #fff!important;outline-offset:3px;box-shadow:0 0 0 6px color-mix(in srgb,var(--g,#ff4fd8) 55%,transparent)!important}' +
    '.hb-tv .card:focus{outline:none!important;box-shadow:none!important}' +
    '.hb-tv .card:focus .poster{transform:scale(1.07);border-color:#fff;box-shadow:0 0 0 3px #fff,0 10px 30px #000}' +
    '.hb-tv body{cursor:default}';
  (document.head || document.documentElement).appendChild(css);

  var KEY = { 37: 'left', 38: 'up', 39: 'right', 40: 'down', 13: 'enter', 461: 'back', 10009: 'back', 415: 'play', 19: 'pause', 413: 'stop', 417: 'ff', 412: 'rw', 179: 'playpause' };
  var NAMES = { ArrowLeft: 'left', ArrowUp: 'up', ArrowRight: 'right', ArrowDown: 'down', Enter: 'enter', GoBack: 'back', BrowserBack: 'back', MediaPlay: 'play', MediaPause: 'pause', MediaStop: 'stop', MediaFastForward: 'ff', MediaRewind: 'rw', MediaPlayPause: 'playpause' };

  function $$(sel, root) { return Array.prototype.slice.call((root || document).querySelectorAll(sel)); }
  function player() { return document.getElementById('player'); }
  function video() { var p = player(); return p && p.querySelector('video'); }
  function modals() { return $$('.modal'); }
  function topLayer() { var p = player(); if (p) return p; var m = modals(); return m.length ? m[m.length - 1] : document.body; }

  var FOCUSABLE = 'button,a[href],input:not([type=hidden]),select,textarea,video,[tabindex]:not([tabindex="-1"])';
  function visible(el) {
    if (el.disabled) return false;
    var r = el.getBoundingClientRect();
    if (r.width < 2 || r.height < 2) return false;
    var s = getComputedStyle(el);
    return s.visibility !== 'hidden' && s.display !== 'none' && parseFloat(s.opacity || '1') > 0.05;
  }
  function candidates() {
    var layer = topLayer();
    return $$(FOCUSABLE, layer).filter(function (el) {
      if (layer === document.body && el.closest('.modal,#player')) return false;
      return visible(el);
    });
  }

  function best(dir, from, list) {
    var a = from.getBoundingClientRect(), ax = a.left + a.width / 2, ay = a.top + a.height / 2;
    var pick = null, score = Infinity;
    list.forEach(function (el) {
      if (el === from) return;
      var b = el.getBoundingClientRect(), bx = b.left + b.width / 2, by = b.top + b.height / 2;
      var main, side;
      if (dir === 'right') { main = b.left - a.right; side = Math.abs(by - ay); if (bx <= ax + 1) return; }
      else if (dir === 'left') { main = a.left - b.right; side = Math.abs(by - ay); if (bx >= ax - 1) return; }
      else if (dir === 'down') { main = b.top - a.bottom; side = Math.abs(bx - ax); if (by <= ay + 1) return; }
      else { main = a.top - b.bottom; side = Math.abs(bx - ax); if (by >= ay - 1) return; }
      // things that overlap on the cross axis (same row / same column) win strongly
      var overlap = (dir === 'left' || dir === 'right') ? Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top) : Math.min(a.right, b.right) - Math.max(a.left, b.left);
      var s = Math.max(main, 0) + side * (overlap > 0 ? 0.3 : 2.5) + (overlap > 0 ? 0 : 400);
      if (s < score) { score = s; pick = el; }
    });
    return pick;
  }

  function focusEl(el) {
    if (!el) return false;
    try { el.focus({ preventScroll: true }); } catch (e) { el.focus(); }
    try { el.scrollIntoView({ block: 'nearest', inline: 'nearest', behavior: 'smooth' }); } catch (e) { el.scrollIntoView(false); }
    return true;
  }

  function move(dir) {
    var list = candidates();
    if (!list.length) return false;
    var cur = document.activeElement;
    if (!cur || cur === document.body || list.indexOf(cur) < 0) {
      // nothing focused in this layer yet: start at the top-left-most item that is on screen
      var onScreen = list.filter(function (el) { var r = el.getBoundingClientRect(); return r.bottom > 0 && r.top < innerHeight; });
      onScreen.sort(function (x, y) { var a = x.getBoundingClientRect(), b = y.getBoundingClientRect(); return (a.top - b.top) || (a.left - b.left); });
      return focusEl(onScreen[0] || list[0]);
    }
    var next = best(dir, cur, list);
    if (next) return focusEl(next);
    // at an edge: scroll the page a little so content further away can come into view
    if (dir === 'down' || dir === 'up') { var dy = dir === 'down' ? 300 : -300; try { window.scrollBy({ top: dy, behavior: 'smooth' }); } catch (e) { window.scrollBy(0, dy); } return true; }
    return false;
  }

  function wakePlayer() {
    var p = player();
    if (p) try { p.dispatchEvent(new MouseEvent('mousemove', { bubbles: true })); } catch (e) { }
  }

  function closeTop() {
    var p = player();
    if (p) { var b = p.querySelector('#pb'); if (b) { b.click(); return true; } }
    var m = modals();
    if (m.length) { var x = m[m.length - 1].querySelector('.x'); if (x) { x.click(); return true; } m[m.length - 1].remove(); return true; }
    return false;
  }

  /* ---- Back button: every open window/player gets a history entry, so the remote's Back (webOS, Android)
     closes it instead of leaving the app. ---- */
  var depth = 0, skip = 0;
  function layers() { return modals().length + (player() ? 1 : 0); }
  function sync() {
    var n = layers();
    if (n > depth) { for (var i = depth; i < n; i++) history.pushState({ hb: i + 1 }, ''); depth = n; }
    else if (n < depth) { skip++; history.go(-(depth - n)); depth = n; }
  }
  new MutationObserver(sync).observe(document.body, { childList: true });
  window.addEventListener('popstate', function () {
    if (skip > 0) { skip--; return; }
    if (depth > 0) { depth--; closeTop(); }
  });

  if (hasTouch) return; // phones/tablets: Back handling only

  function onKey(e) {
    var k = NAMES[e.key] || KEY[e.keyCode];
    if (!k) return;
    var ae = document.activeElement, tag = ae && ae.tagName;
    var typing = tag === 'TEXTAREA' || (tag === 'INPUT' && !/^(button|submit|checkbox|radio|range|color|file)$/i.test(ae.type));
    var v = video();

    if (k === 'back') {
      // webOS and the Android app turn Back into history.back() themselves (handled by popstate above),
      // and quit the app when nothing is open. Other TV browsers get the same behaviour here.
      if (isWebOS || isAndroidApp) return;
      if (layers() > 0) { e.preventDefault(); history.back(); }
      return;
    }
    if (v && /^(play|pause|stop|ff|rw|playpause)$/.test(k)) {
      e.preventDefault(); wakePlayer();
      if (k === 'play') v.play(); else if (k === 'pause') v.pause();
      else if (k === 'playpause') { v.paused ? v.play() : v.pause(); }
      else if (k === 'ff') v.currentTime += 30; else if (k === 'rw') v.currentTime -= 30;
      else if (k === 'stop') closeTop();
      return;
    }
    if (v) {
      wakePlayer();
      // in the player: OK on the video toggles play; Left/Right are left to the app (10 s skip when enabled)
      if (k === 'enter' && (ae === v || ae === document.body || !ae)) { e.preventDefault(); v.paused ? v.play() : v.pause(); return; }
      if ((k === 'left' || k === 'right') && (ae === v || ae === document.body || !ae)) return;
    }
    if (k === 'enter') return; // buttons and links already respond to OK
    if (typing && (k === 'left' || k === 'right')) {
      // move the text cursor; only leave the field once the cursor is already at its start/end
      var pos = null, len = (ae.value || '').length;
      try { pos = k === 'right' ? ae.selectionEnd : ae.selectionStart; } catch (err) { }
      if (pos !== null && len > 0 && (k === 'right' ? pos < len : pos > 0)) return;
    }
    if (tag === 'SELECT' && (k === 'up' || k === 'down') && e.altKey) return;
    if (move(k)) { e.preventDefault(); e.stopPropagation(); }
  }
  // capture phase, so moving focus runs before the page's own handlers
  window.addEventListener('keydown', onKey, true);

  // when a window opens, put focus inside it so the remote works straight away
  new MutationObserver(function () {
    var layer = topLayer(), ae = document.activeElement;
    if (layer !== document.body && (!ae || !layer.contains(ae))) {
      setTimeout(function () {
        var l = topLayer(); if (l === document.body || l.contains(document.activeElement)) return;
        var list = candidates().filter(function (el) { return !el.classList.contains('x') && el.tagName !== 'VIDEO'; });
        if (list.length) focusEl(list[0]);
      }, 60);
    }
  }).observe(document.body, { childList: true });
})();

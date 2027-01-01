/* Small stand-ins for browser features that older TVs (LG webOS 4-6, Chrome 53-79 engines) don't have.
   Each one is only added when the browser lacks it. Plain ES5 on purpose. */
(function () {
  var AP = Array.prototype, SP = String.prototype, EP = Element.prototype;
  function def(obj, name, fn) { if (!obj[name]) Object.defineProperty(obj, name, { value: fn, writable: true, configurable: true }); }

  if (typeof window.globalThis === 'undefined') window.globalThis = window;

  // Object
  def(Object, 'assign', function (t) { for (var i = 1; i < arguments.length; i++) { var s = arguments[i]; if (s != null) for (var k in s) if (Object.prototype.hasOwnProperty.call(s, k)) t[k] = s[k]; } return t; });
  def(Object, 'entries', function (o) { return Object.keys(o).map(function (k) { return [k, o[k]]; }); });
  def(Object, 'values', function (o) { return Object.keys(o).map(function (k) { return o[k]; }); });
  def(Object, 'fromEntries', function (it) { var o = {}; Array.from(it).forEach(function (e) { o[e[0]] = e[1]; }); return o; });

  // Array
  def(Array, 'from', function (a, fn) { var r = []; if (a == null) return r; if (typeof Symbol !== 'undefined' && a[Symbol.iterator] && typeof a !== 'string') { var it = a[Symbol.iterator](), s; while (!(s = it.next()).done) r.push(s.value); } else for (var i = 0; i < a.length; i++) r.push(a[i]); return fn ? r.map(fn) : r; });
  def(AP, 'includes', function (v, from) { for (var i = from || 0; i < this.length; i++) if (this[i] === v || (v !== v && this[i] !== this[i])) return true; return false; });
  def(AP, 'find', function (f, t) { for (var i = 0; i < this.length; i++) if (f.call(t, this[i], i, this)) return this[i]; });
  def(AP, 'findIndex', function (f, t) { for (var i = 0; i < this.length; i++) if (f.call(t, this[i], i, this)) return i; return -1; });
  def(AP, 'fill', function (v, s, e) { var l = this.length; s = s || 0; e = e === undefined ? l : e; for (var i = s < 0 ? l + s : s; i < (e < 0 ? l + e : e); i++) this[i] = v; return this; });
  def(AP, 'flat', function (d) { d = d === undefined ? 1 : d; return d < 1 ? AP.slice.call(this) : this.reduce(function (a, v) { return a.concat(Array.isArray(v) ? v.flat(d - 1) : v); }, []); });
  def(AP, 'flatMap', function (f, t) { return this.map(f, t).flat(1); });

  // String
  def(SP, 'includes', function (s, p) { return this.indexOf(s, p || 0) !== -1; });
  def(SP, 'startsWith', function (s, p) { p = p || 0; return this.substr(p, s.length) === s; });
  def(SP, 'endsWith', function (s, l) { var t = String(this); l = l === undefined ? t.length : l; return t.slice(l - s.length, l) === s; });
  def(SP, 'repeat', function (n) { var r = ''; for (var i = 0; i < n; i++) r += this; return r; });
  def(SP, 'padStart', function (n, f) { var t = String(this); f = f === undefined ? ' ' : String(f); while (t.length < n) t = f + t; return t.slice(t.length - Math.max(n, String(this).length)); });
  def(SP, 'padEnd', function (n, f) { var t = String(this); f = f === undefined ? ' ' : String(f); while (t.length < n) t += f; return t.slice(0, Math.max(n, String(this).length)); });
  def(SP, 'trimStart', function () { return this.replace(/^\s+/, ''); });
  def(SP, 'trimEnd', function () { return this.replace(/\s+$/, ''); });
  def(SP, 'replaceAll', function (a, b) { if (a instanceof RegExp) return this.replace(a, b); return this.split(a).join(typeof b === 'function' ? b(a) : b); });

  // Promise
  if (window.Promise) {
    def(Promise.prototype, 'finally', function (f) { return this.then(function (v) { return Promise.resolve(f()).then(function () { return v; }); }, function (e) { return Promise.resolve(f()).then(function () { throw e; }); }); });
    def(Promise, 'allSettled', function (ps) { return Promise.all(Array.from(ps).map(function (p) { return Promise.resolve(p).then(function (v) { return { status: 'fulfilled', value: v }; }, function (e) { return { status: 'rejected', reason: e }; }); })); });
  }

  // DOM
  def(EP, 'matches', EP.webkitMatchesSelector || EP.msMatchesSelector);
  def(EP, 'closest', function (s) { var e = this; while (e && e.nodeType === 1) { if (e.matches(s)) return e; e = e.parentNode; } return null; });
  function nodes(args) { var f = document.createDocumentFragment(); for (var i = 0; i < args.length; i++) f.appendChild(args[i] instanceof Node ? args[i] : document.createTextNode(String(args[i]))); return f; }
  [EP, DocumentFragment.prototype, Document.prototype].forEach(function (p) {
    def(p, 'append', function () { this.appendChild(nodes(arguments)); });
    def(p, 'prepend', function () { this.insertBefore(nodes(arguments), this.firstChild); });
  });
  [EP, CharacterData.prototype].forEach(function (p) {
    def(p, 'remove', function () { if (this.parentNode) this.parentNode.removeChild(this); });
    def(p, 'before', function () { if (this.parentNode) this.parentNode.insertBefore(nodes(arguments), this); });
    def(p, 'after', function () { if (this.parentNode) this.parentNode.insertBefore(nodes(arguments), this.nextSibling); });
    def(p, 'replaceWith', function () { if (this.parentNode) this.parentNode.replaceChild(nodes(arguments), this); });
  });
  def(EP, 'toggleAttribute', function (n, f) { if (f === undefined) f = !this.hasAttribute(n); if (f) this.setAttribute(n, ''); else this.removeAttribute(n); return f; });
  def(NodeList.prototype, 'forEach', AP.forEach);
  if (typeof Symbol !== 'undefined' && Symbol.iterator) {
    def(NodeList.prototype, Symbol.iterator, AP[Symbol.iterator]);
    if (window.HTMLCollection) def(HTMLCollection.prototype, Symbol.iterator, AP[Symbol.iterator]);
  }

  // fetch (only for the oldest TVs): enough for HotBoxTV's own requests
  if (!window.fetch) {
    window.fetch = function (url, opt) {
      opt = opt || {};
      return new Promise(function (ok, fail) {
        var x = new XMLHttpRequest();
        x.open(opt.method || 'GET', url, true);
        var h = opt.headers || {};
        for (var k in h) if (h[k] !== undefined) x.setRequestHeader(k, h[k]);
        x.onload = function () {
          var body = x.responseText;
          ok({ status: x.status, ok: x.status >= 200 && x.status < 300, headers: { get: function (n) { return x.getResponseHeader(n); } },
            text: function () { return Promise.resolve(body); }, json: function () { return Promise.resolve(JSON.parse(body)); } });
        };
        x.onerror = function () { fail(new TypeError('Network request failed')); };
        x.send(opt.body === undefined ? null : opt.body);
      });
    };
  }
})();

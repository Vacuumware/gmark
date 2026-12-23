// gmark overlay: development-only UI marking tool (https://github.com/vacuumware/gmark).
// Load it on development builds only, with one tag:
//   <script src="http://<gmark server>/gmark.js"></script>
// Plain JavaScript, no build step, no dependencies. Its CSS is below.
(function () {
  "use strict";

  // The server serves this line as false when config.json has
  // "require_token": false. Then the overlay turns on without the enable
  // link and sends no token.
  var REQUIRE_TOKEN = true;

  var script = document.currentScript;
  if (!script || !script.src) return;

  // Requests go back to the server the script was loaded from.
  var BASE = new URL(script.src).origin;

  var TOKEN_KEY = "gmark.token";
  var FRAGMENT = "#gmark=";
  var TOKEN_HEADER = "X-Gmark-Token";
  var DRAG_MIN = 10; // CSS pixels
  var REQUEST_TIMEOUT = 10000;
  var TRACK_INTERVAL = 250;
  var MAX_TEXT = 200; // Unicode code points
  var MAX_HTML = 2000; // Unicode code points
  var MAX_BOX_ELEMENTS = 20;
  var NOT_SAVED = "mark not saved";
  var NOT_CONFIRMED = "save not confirmed; check the marks before saving again";
  var NOT_SUPPORTED = "not supported here";

  var HOST_STYLE = {
    all: "initial",
    display: "block",
    position: "fixed",
    inset: "0",
    margin: "0",
    padding: "0",
    border: "0",
    "pointer-events": "none",
    "z-index": "2147483647"
  };

  var STYLES = [
    "* { box-sizing: border-box; }",
    ".gmark-root { font: 13px/1.3 system-ui, -apple-system, 'Segoe UI', Roboto, sans-serif; color: #fff; }",
    ".gmark-marks { position: fixed; inset: 0; overflow: hidden; pointer-events: none; }",
    ".gmark-mark { position: absolute; border: 2px solid #e5484d; border-radius: 2px; pointer-events: none; }",
    ".gmark-badge { position: absolute; left: -2px; top: -2px; min-width: 18px; height: 18px; padding: 0 4px;",
    "  border-radius: 2px 0 4px 0; background: #e5484d; color: #fff; font-size: 11px; font-weight: 600;",
    "  line-height: 18px; text-align: center; pointer-events: none; }",
    ".gmark-layer { position: fixed; inset: 0; display: none; background: transparent; cursor: crosshair;",
    "  pointer-events: auto; touch-action: none; user-select: none; -webkit-user-select: none;",
    "  -webkit-touch-callout: none; -webkit-tap-highlight-color: transparent; }",
    ".gmark-armed .gmark-layer, .gmark-draft .gmark-layer, .gmark-saving .gmark-layer { display: block; }",
    ".gmark-draft .gmark-layer { cursor: default; }",
    ".gmark-saving .gmark-layer { cursor: progress; }",
    ".gmark-draft-mark { position: fixed; display: none; border: 2px dashed #e5484d; border-radius: 2px;",
    "  pointer-events: none; }",
    ".gmark-draft .gmark-draft-mark, .gmark-saving .gmark-draft-mark { display: block; }",
    ".gmark-drag { position: fixed; display: none; border: 2px dashed #2f6fed; background: rgba(47, 111, 237, 0.12);",
    "  pointer-events: none; }",
    ".gmark-control { position: fixed; bottom: calc(16px + env(safe-area-inset-bottom, 0px));",
    "  width: 44px; height: 44px; margin: 0; padding: 0; border: 2px solid #2f6fed; border-radius: 50%;",
    "  background: #fff; color: #2f6fed; font: 600 24px/1 system-ui, sans-serif; cursor: pointer;",
    "  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.3); pointer-events: auto; touch-action: manipulation;",
    "  -webkit-tap-highlight-color: transparent; }",
    ".gmark-button { right: 16px; }",
    ".gmark-cancel { left: 16px; }",
    ".gmark-record { left: calc(50% - 22px); border-color: #e5484d; }",
    ".gmark-record::before { content: ''; display: block; width: 16px; height: 16px; margin: auto;",
    "  border-radius: 50%; background: #e5484d; }",
    ".gmark-cancel, .gmark-record { display: none; }",
    ".gmark-draft .gmark-cancel, .gmark-draft .gmark-record,",
    ".gmark-saving .gmark-cancel, .gmark-saving .gmark-record { display: block; }",
    ".gmark-armed .gmark-button, .gmark-draft .gmark-button, .gmark-saving .gmark-button {",
    "  background: #2f6fed; color: #fff; }",
    ".gmark-saving .gmark-control { cursor: progress; }",
    ".gmark-saving .gmark-cancel, .gmark-saving .gmark-record { opacity: 0.5; }",
    ".gmark-saving .gmark-button::before { content: ''; display: block; width: 18px; height: 18px; margin: auto;",
    "  border: 3px solid rgba(255, 255, 255, 0.4); border-top-color: #fff; border-radius: 50%;",
    "  animation: gmark-spin 0.8s linear infinite; }",
    "@keyframes gmark-spin { to { transform: rotate(360deg); } }",
    ".gmark-down .gmark-button { display: none; }",
    ".gmark-msg { position: fixed; display: none; max-width: 220px; padding: 6px 10px; border-radius: 6px;",
    "  background: #1c1c1c; color: #fff; box-shadow: 0 2px 8px rgba(0, 0, 0, 0.3); pointer-events: none; }",
    ".gmark-msg.gmark-show { display: block; }"
  ].join("\n");

  // Events on overlay controls never reach page listeners in the bubble phase.
  var STOPPED_EVENTS = [
    "pointerdown", "pointermove", "pointerup", "pointercancel", "pointerover", "pointerout",
    "gotpointercapture", "lostpointercapture",
    "mousedown", "mousemove", "mouseup", "mouseover", "mouseout",
    "click", "dblclick", "auxclick", "contextmenu",
    "touchstart", "touchmove", "touchend", "touchcancel"
  ];

  var IDENT = /^(?:--|-?[A-Za-z_\u0080-\uFFFF])[\w\u0080-\uFFFF-]*$/;

  // The corner button's text and label in each state.
  var BUTTON = {
    idle: ["+", "gmark: mark something"],
    armed: ["\u00d7", "gmark: cancel"],
    draft: ["\u2713", "gmark: save mark"],
    saving: ["", "gmark: saving"]
  };

  var token = null; // the token in use; "" when no token is required; null while off
  var state = "off"; // off, idle, armed, draft, saving
  var ui = null;
  var gesture = null;
  var draft = null; // {mark, box, pos}: the unsaved mark, placed like a saved one
  var drawn = []; // {mark, box, pos}
  var tracker = 0;
  var msgTimer = 0;
  var loadSeq = 0;

  enable();
  window.addEventListener("hashchange", enable);

  // --- enabling and the token ---

  // Without REQUIRE_TOKEN, an enable link is still taken out of the address
  // bar and stored, but the overlay sends no token.
  function enable() {
    var fromLink = takeFragmentToken();
    if (fromLink) storeToken(fromLink);
    var t = REQUIRE_TOKEN ? fromLink || storedToken() : "";
    if (REQUIRE_TOKEN && !t) return;
    if (t === token) {
      // Already on: reopening the enable link refreshes the saved marks.
      if (ui) loadMarks();
      return;
    }
    token = t;
    whenReady(function () {
      if (token !== t) return;
      mount();
      loadMarks();
    });
  }

  // takeFragmentToken returns the token from a #gmark=<token> fragment and
  // removes the fragment from the address bar, keeping path and query. The
  // URL is absolute because a relative one resolves against <base href>.
  function takeFragmentToken() {
    if (location.hash.indexOf(FRAGMENT) !== 0) return "";
    var t = location.hash.slice(FRAGMENT.length);
    history.replaceState(history.state, "", location.href.split("#")[0]);
    return t;
  }

  function storedToken() {
    try {
      return localStorage.getItem(TOKEN_KEY) || "";
    } catch (e) {
      return "";
    }
  }

  function storeToken(t) {
    try {
      localStorage.setItem(TOKEN_KEY, t);
    } catch (e) {
      // Storage blocked: the token still works on this page.
    }
  }

  function clearStoredToken() {
    try {
      localStorage.removeItem(TOKEN_KEY);
    } catch (e) {
      // Nothing stored.
    }
  }

  // reject401 handles a 401 for a request sent with token sent. It returns
  // "stale", "switched" (to a newer stored token), or "off". A 401 for a
  // request sent without a token means the server now requires one.
  function reject401(sent) {
    if (sent !== token) return "stale";
    var stored = storedToken();
    if (stored && stored !== sent) {
      token = stored;
      loadMarks();
      return "switched";
    }
    clearStoredToken();
    turnOff();
    return "off";
  }

  function whenReady(fn) {
    if (document.readyState !== "loading") fn();
    else document.addEventListener("DOMContentLoaded", fn, { once: true });
  }

  // --- the overlay's elements ---

  function mount() {
    if (ui) return;
    var host = document.createElement("gmark-overlay");
    Object.keys(HOST_STYLE).forEach(function (name) {
      host.style.setProperty(name, HOST_STYLE[name], "important");
    });
    var shadow = host.attachShadow({ mode: "open" });
    addStyles(shadow);

    var root = div("gmark-root");
    var marks = div("gmark-marks");
    var layer = div("gmark-layer");
    var drag = div("gmark-drag");
    var draftBox = div("gmark-draft-mark");
    var cancel = control("gmark-cancel", "\u00d7", "gmark: cancel mark");
    var record = control("gmark-record", "", "gmark: record a voice note");
    var button = control("gmark-button", "", "");
    var msg = div("gmark-msg");
    root.append(marks, draftBox, layer, drag, cancel, record, button, msg);
    shadow.appendChild(root);

    STOPPED_EVENTS.forEach(function (type) {
      layer.addEventListener(type, stop, { passive: false });
      [cancel, record, button].forEach(function (el) {
        el.addEventListener(type, stop, { passive: true });
      });
    });
    layer.addEventListener("pointerdown", onDown);
    layer.addEventListener("pointermove", onMove);
    layer.addEventListener("pointerup", onUp);
    layer.addEventListener("pointercancel", onCancel);
    layer.addEventListener("contextmenu", prevent);
    layer.addEventListener("wheel", onWheel, { passive: false });
    button.addEventListener("click", onButton);
    cancel.addEventListener("click", onCancelDraft);

    ui = { host: host, root: root, marks: marks, draftBox: draftBox, layer: layer, drag: drag, button: button, msg: msg };
    document.documentElement.appendChild(host);
    window.addEventListener("scroll", placeMarks, { capture: true, passive: true });
    window.addEventListener("resize", placeMarks);
    tracker = setInterval(placeMarks, TRACK_INTERVAL);
    setState("idle");
  }

  // addStyles prefers a constructed style sheet, which a page's
  // Content-Security-Policy does not block; a <style> element is the fallback.
  function addStyles(shadow) {
    if ("adoptedStyleSheets" in shadow && typeof CSSStyleSheet === "function") {
      try {
        var sheet = new CSSStyleSheet();
        sheet.replaceSync(STYLES);
        shadow.adoptedStyleSheets = [sheet];
        return;
      } catch (e) {
        // Fall through to the <style> element.
      }
    }
    var style = document.createElement("style");
    style.textContent = STYLES;
    shadow.appendChild(style);
  }

  function turnOff() {
    token = null;
    setState("off");
    if (!ui) return;
    clearInterval(tracker);
    clearTimeout(msgTimer);
    window.removeEventListener("scroll", placeMarks, { capture: true });
    window.removeEventListener("resize", placeMarks);
    ui.host.remove();
    ui = null;
    drawn = [];
  }

  function div(className) {
    var el = document.createElement("div");
    el.className = className;
    return el;
  }

  function control(className, text, label) {
    var el = document.createElement("button");
    el.className = "gmark-control " + className;
    el.type = "button";
    el.textContent = text;
    el.setAttribute("aria-label", label);
    el.title = label;
    return el;
  }

  function stop(e) {
    e.stopPropagation();
  }

  function prevent(e) {
    e.preventDefault();
  }

  // --- states ---

  // Escape is caught only while armed or on a draft, where it cancels.
  function escapes(s) {
    return s === "armed" || s === "draft";
  }

  function setState(next) {
    if (escapes(state) && !escapes(next)) window.removeEventListener("keydown", onKey, true);
    if (!escapes(state) && escapes(next)) window.addEventListener("keydown", onKey, true);
    if (state === "armed" && next !== "armed") endGesture();
    if (next === "idle" || next === "off") draft = null;
    state = next;
    if (!ui) return;
    ui.root.className = "gmark-root gmark-" + next;
    var b = BUTTON[next] || BUTTON.idle;
    ui.button.textContent = b[0];
    ui.button.setAttribute("aria-label", b[1]);
    ui.button.title = b[1];
  }

  function onButton() {
    if (state === "idle") setState("armed");
    else if (state === "armed") setState("idle");
    else if (state === "draft") save();
  }

  function onCancelDraft() {
    if (state === "draft") setState("idle");
  }

  function onKey(e) {
    if (e.key !== "Escape" || !escapes(state)) return;
    e.stopPropagation();
    e.preventDefault();
    setState("idle");
  }

  // --- gestures ---

  function onDown(e) {
    if (state !== "armed" || gesture) return;
    if (e.pointerType === "mouse" && e.button !== 0) return;
    e.preventDefault();
    gesture = { id: e.pointerId, x0: e.clientX, y0: e.clientY, x1: e.clientX, y1: e.clientY, dragging: false };
    try {
      ui.layer.setPointerCapture(e.pointerId);
    } catch (err) {
      // The pointer is already gone; pointerup or pointercancel ends the gesture.
    }
    ui.root.classList.add("gmark-down");
  }

  function onMove(e) {
    if (!gesture || e.pointerId !== gesture.id) return;
    track(e);
    if (gesture.dragging) drawDrag(gestureRect(gesture));
  }

  function onUp(e) {
    if (!gesture || e.pointerId !== gesture.id) return;
    track(e);
    var g = gesture;
    endGesture();
    var r = gestureRect(g);
    if (g.dragging && (r.width >= DRAG_MIN || r.height >= DRAG_MIN)) markBox(r);
    else markElementAt(g.x0, g.y0);
  }

  function onCancel(e) {
    if (gesture && e.pointerId === gesture.id) endGesture();
  }

  // A mouse wheel would scroll the page under a drag in progress, or under an
  // open draft, which touch cannot scroll either.
  function onWheel(e) {
    if (gesture || state === "draft" || state === "saving") e.preventDefault();
  }

  function track(e) {
    gesture.x1 = e.clientX;
    gesture.y1 = e.clientY;
    var dx = gesture.x1 - gesture.x0;
    var dy = gesture.y1 - gesture.y0;
    if (Math.sqrt(dx * dx + dy * dy) >= DRAG_MIN) gesture.dragging = true;
  }

  function endGesture() {
    gesture = null;
    if (!ui) return;
    ui.drag.style.display = "";
    ui.root.classList.remove("gmark-down");
  }

  // gestureRect returns the box between start and end, in viewport coordinates.
  function gestureRect(g) {
    return {
      left: Math.min(g.x0, g.x1),
      top: Math.min(g.y0, g.y1),
      width: Math.abs(g.x1 - g.x0),
      height: Math.abs(g.y1 - g.y0)
    };
  }

  function drawDrag(r) {
    var s = ui.drag.style;
    s.display = "block";
    s.left = r.left + "px";
    s.top = r.top + "px";
    s.width = r.width + "px";
    s.height = r.height + "px";
  }

  // --- describing what was marked ---

  function markElementAt(x, y) {
    var target = elementAt(x, y);
    if (!target) return;
    if (target.localName === "iframe" || target.localName === "frame") {
      showMessage(NOT_SUPPORTED, 2000, x, y);
      return;
    }
    var html = clip(target.outerHTML || "", MAX_HTML);
    var element = describe(target);
    element.html = html.text;
    element.html_truncated = html.cut;
    makeDraft({ kind: "element", element: element });
  }

  function markBox(r) {
    var found = elementsInBox(r);
    makeDraft({
      kind: "box",
      box: {
        rect: docRect(r),
        elements: found.slice(0, MAX_BOX_ELEMENTS).map(describe),
        elements_truncated: found.length > MAX_BOX_ELEMENTS
      }
    });
  }

  // elementAt returns the topmost page element at a viewport point. Overlay
  // elements are reported as the overlay host, which is skipped.
  function elementAt(x, y) {
    var list = document.elementsFromPoint(x, y);
    for (var i = 0; i < list.length; i++) {
      if (list[i] !== ui.host) return list[i];
    }
    return null;
  }

  // elementsInBox returns the innermost visible elements whose border box
  // intersects r (viewport coordinates), in document order.
  function elementsInBox(r) {
    var right = r.left + r.width;
    var bottom = r.top + r.height;
    var all = document.getElementsByTagName("*");
    var hits = [];
    var containers = new Set();
    for (var i = 0; i < all.length; i++) {
      var el = all[i];
      if (el === ui.host || el === document.documentElement || el === document.body) continue;
      var b = el.getBoundingClientRect();
      if (!b.width || !b.height) continue;
      if (b.left >= right || b.right <= r.left || b.top >= bottom || b.bottom <= r.top) continue;
      if (getComputedStyle(el).visibility === "hidden") continue;
      hits.push(el);
      for (var p = el.parentElement; p && !containers.has(p); p = p.parentElement) containers.add(p);
    }
    return hits.filter(function (el) {
      return !containers.has(el);
    });
  }

  function describe(el) {
    return {
      selector: selectorFor(el),
      tag: el.localName,
      text: clip(visibleText(el), MAX_TEXT).text,
      rect: docRect(el.getBoundingClientRect())
    };
  }

  function visibleText(el) {
    var text = typeof el.innerText === "string" ? el.innerText : el.textContent || "";
    return text.replace(/\s+/g, " ").trim();
  }

  // clip cuts s to at most max Unicode code points. Only the start of s is
  // split into code points: 2*max+1 UTF-16 units always hold more than max
  // code points, so a longer s is always reported as cut.
  function clip(s, max) {
    var points = Array.from(s.slice(0, 2 * max + 1));
    if (points.length <= max) return { text: s, cut: false };
    return { text: points.slice(0, max).join(""), cut: true };
  }

  // docRect converts a viewport rectangle to document coordinates.
  function docRect(r) {
    return {
      x: round(r.left + window.scrollX),
      y: round(r.top + window.scrollY),
      width: round(r.width),
      height: round(r.height)
    };
  }

  function round(n) {
    return Math.round(n * 100) / 100;
  }

  // selectorFor builds a CSS selector hint for el: a unique #id, or a path of
  // tag names with :nth-of-type up to body or the nearest unique #id.
  function selectorFor(el) {
    var html = document.documentElement;
    var body = document.body;
    if (el === html || el === body) return el.localName;
    var steps = [];
    var node = el;
    while (node && node !== body && node !== html) {
      var id = uniqueIdSelector(node);
      if (id) {
        steps.unshift(id);
        return steps.join(" > ");
      }
      steps.unshift(typeStep(node));
      node = node.parentElement;
    }
    if (node) steps.unshift(node.localName);
    return steps.join(" > ");
  }

  function uniqueIdSelector(el) {
    var id = el.id;
    if (typeof id !== "string" || !IDENT.test(id)) return "";
    try {
      return document.querySelectorAll("#" + id).length === 1 ? "#" + id : "";
    } catch (e) {
      return "";
    }
  }

  function typeStep(el) {
    var name = CSS.escape(el.localName);
    var parent = el.parentElement;
    if (!parent) return name;
    var count = 0;
    var index = 0;
    for (var c = parent.firstElementChild; c; c = c.nextElementSibling) {
      if (c.localName !== el.localName) continue;
      count++;
      if (c === el) index = count;
    }
    return count > 1 ? name + ":nth-of-type(" + index + ")" : name;
  }

  // --- talking to the server ---

  // pageURL is the page address without its fragment; fragments never
  // identify a page for marks.
  function pageURL() {
    return location.origin + location.pathname + location.search;
  }

  // request sends the token sent in a header, never in the URL, and no
  // token header when sent is "". It resolves to {status, data} once the
  // whole body is read, or rejects on a network error or after the timeout.
  function request(method, path, sent, body) {
    var ctrl = new AbortController();
    var timer = setTimeout(function () {
      ctrl.abort();
    }, REQUEST_TIMEOUT);
    var headers = {};
    if (sent) headers[TOKEN_HEADER] = sent;
    if (body) headers["Content-Type"] = "application/json";
    return fetch(BASE + path, {
      method: method,
      headers: headers,
      body: body,
      signal: ctrl.signal,
      credentials: "omit",
      cache: "no-store"
    })
      .then(function (res) {
        return res.text().then(function (text) {
          var data = null;
          try {
            data = JSON.parse(text);
          } catch (e) {
            // Not JSON; the status still counts.
          }
          return { status: res.status, data: data };
        });
      })
      .finally(function () {
        clearTimeout(timer);
      });
  }

  // makeDraft shows the mark, described as the page is now, as a draft.
  // Nothing is sent until the check is tapped.
  function makeDraft(fields) {
    draft = { mark: markBody(fields), box: ui.draftBox, pos: "" };
    setState("draft");
    placeMark(draft);
  }

  function markBody(fields) {
    var body = {
      kind: fields.kind,
      url: pageURL(),
      title: document.title,
      viewport: {
        width: window.innerWidth,
        height: window.innerHeight,
        device_pixel_ratio: window.devicePixelRatio || 1,
        scroll_x: round(window.scrollX),
        scroll_y: round(window.scrollY)
      },
      screen: { width: screen.width, height: screen.height },
      user_agent: navigator.userAgent
    };
    if (fields.element) body.element = fields.element;
    if (fields.box) body.box = fields.box;
    var uad = navigator.userAgentData;
    if (uad && typeof uad.platform === "string") {
      body.client_hints = { platform: uad.platform, mobile: !!uad.mobile };
    }
    return body;
  }

  // save sends the draft. A 401 follows reject401 and drops the draft. Any
  // other failure goes back to the draft. A 5xx,
  // timeout, or network error may have saved the mark after all, so it is
  // not reported as a failure, and the marks are reloaded to show what the
  // server has.
  function save() {
    setState("saving");
    var sent = token;
    request("POST", "/marks", sent, JSON.stringify(draft.mark)).then(
      function (res) {
        if (res.status === 401) {
          var result = reject401(sent);
          if (state !== "saving") return;
          setState("idle");
          if (result === "stale") {
            showMessage(NOT_SAVED, 4000);
            loadMarks();
          }
          return;
        }
        if (state !== "saving") return;
        if (res.status === 201) {
          if (res.data) drawMarks(drawn.map(markOf).concat([res.data]));
          setState("idle");
          loadMarks();
          return;
        }
        backToDraft(res.status >= 400 && res.status < 500 ? NOT_SAVED : NOT_CONFIRMED);
      },
      function () {
        if (state === "saving") backToDraft(NOT_CONFIRMED);
      }
    );
  }

  function backToDraft(message) {
    setState("draft");
    showMessage(message, 6000);
    if (message === NOT_CONFIRMED) loadMarks();
  }

  function loadMarks() {
    var sent = token;
    var seq = ++loadSeq;
    request("GET", "/marks?url=" + encodeURIComponent(pageURL()), sent, null).then(
      function (res) {
        if (res.status === 401) {
          reject401(sent);
          return;
        }
        if (res.status !== 200 || !Array.isArray(res.data)) return;
        if (seq === loadSeq && sent === token && ui) drawMarks(res.data);
      },
      function () {
        // The marks stay as drawn; the next load or save tries again.
      }
    );
  }

  // --- numbered marks ---

  function markOf(d) {
    return d.mark;
  }

  function drawMarks(list) {
    ui.marks.textContent = "";
    drawn = list.map(function (mark) {
      var box = div("gmark-mark");
      var badge = document.createElement("span");
      badge.className = "gmark-badge";
      badge.textContent = String(mark.number);
      box.appendChild(badge);
      ui.marks.appendChild(box);
      return { mark: mark, box: box, pos: "" };
    });
    placeMarks();
  }

  // placeMarks moves each outline to where its mark is now. It only reads
  // page positions and writes the overlay's own styles.
  function placeMarks() {
    drawn.forEach(placeMark);
    if (draft) placeMark(draft);
  }

  function placeMark(d) {
    var r = markRect(d);
    var left = round(r.x - window.scrollX);
    var top = round(r.y - window.scrollY);
    var pos = left + "," + top + "," + r.width + "," + r.height;
    if (pos === d.pos) return;
    d.pos = pos;
    var s = d.box.style;
    s.left = left + "px";
    s.top = top + "px";
    s.width = r.width + "px";
    s.height = r.height + "px";
  }

  // markRect returns a mark's rectangle in document coordinates: the marked
  // element's current position when its selector still finds it, else the
  // stored rectangle. The selector is run every time, so the outline follows
  // whatever element it matches now.
  function markRect(d) {
    var m = d.mark;
    if (m.kind === "box") return m.box.rect;
    var el = find(m.element.selector);
    return el ? docRect(el.getBoundingClientRect()) : m.element.rect;
  }

  function find(selector) {
    try {
      return document.querySelector(selector);
    } catch (e) {
      return null;
    }
  }

  // --- messages ---

  // showMessage shows text for ms milliseconds near the viewport point x, y,
  // or above the corner button when no point is given.
  function showMessage(text, ms, x, y) {
    var m = ui.msg;
    var s = m.style;
    m.textContent = text;
    if (x === undefined) {
      s.left = "auto";
      s.top = "auto";
      s.right = "16px";
      s.bottom = "72px";
    } else {
      s.right = "auto";
      s.bottom = "auto";
      s.left = Math.max(8, Math.min(x + 12, window.innerWidth - 228)) + "px";
      s.top = Math.max(8, Math.min(y + 12, window.innerHeight - 48)) + "px";
    }
    m.classList.add("gmark-show");
    clearTimeout(msgTimer);
    msgTimer = setTimeout(function () {
      m.classList.remove("gmark-show");
    }, ms);
  }
})();

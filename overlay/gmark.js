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
  // Previews switched off in this tab: sessionStorage, so the choice lasts
  // across reloads of the tab but never reaches the server or other tabs.
  var PREVIEWS_OFF_KEY = "gmark.previewsOff";
  var FRAGMENT = "#gmark=";
  var TOKEN_HEADER = "X-Gmark-Token";
  var DRAG_MIN = 10; // CSS pixels
  var REQUEST_TIMEOUT = 10000;
  var UPLOAD_TIMEOUT = 600000; // requests that carry voice notes
  var TRACK_INTERVAL = 250;
  var POLL_INTERVAL = 2000;
  var MAX_TEXT = 200; // Unicode code points
  var MAX_HTML = 2000; // Unicode code points
  var MAX_BOX_ELEMENTS = 20;
  var MAX_VOICE_NOTES = 10; // per draft
  var MAX_VOICE_BYTES = 50 * 1024 * 1024;
  // The media types the server accepts. Some Chromium versions report
  // video/webm for an audio-only recording.
  var VOICE_TYPES = { "audio/webm": "audio/webm", "video/webm": "audio/webm", "audio/ogg": "audio/ogg", "audio/mp4": "audio/mp4" };
  var NOT_SAVED = "mark not saved";
  var NOT_CONFIRMED = "save not confirmed; check the marks before saving again";
  var NOT_SUPPORTED = "not supported here";
  var NEEDS_HTTPS = "recording needs HTTPS or localhost";
  var NO_MICROPHONE = "microphone not available";
  var TOO_LONG = "voice note too long";
  var BAD_FORMAT = "recording format not supported";
  var VOICE_NOT_SAVED = "voice note not saved";
  var VOICE_NOT_CONFIRMED = "voice note not confirmed; check the list before recording again";
  var NOT_DELETED = "mark not deleted";
  var DELETE_NOT_CONFIRMED = "delete not confirmed";
  var CANNOT_PLAY = "voice note cannot be played";
  var NO_SESSION_STORAGE = "script previews can be switched only when this tab can store data";
  var RFC3339 = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?(Z|[+-]\d\d:\d\d)$/;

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

  // System fonts only: no font is ever downloaded, so a page's font-src
  // does not matter.
  var MONO = "ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace";
  var SANS = "system-ui, -apple-system, 'Segoe UI', Roboto, sans-serif";

  var STYLES = [
    "* { box-sizing: border-box; }",
    ".gmark-root { font: 13px/1.3 " + SANS + "; color: #fff; }",
    ".gmark-marks { position: fixed; inset: 0; overflow: hidden; pointer-events: none; }",
    ".gmark-mark { position: absolute; border: 2px solid #e5484d; border-radius: 2px; pointer-events: none; }",
    // The transparent padding makes a tap area of at least 32 x 32 pixels
    // around the visible badge.
    ".gmark-badge { position: absolute; left: -9px; top: -9px; margin: 0; padding: 7px; border: 0;",
    "  background: transparent; color: inherit; font: inherit; pointer-events: none; touch-action: manipulation;",
    "  -webkit-tap-highlight-color: transparent; }",
    ".gmark-idle .gmark-badge { pointer-events: auto; cursor: pointer; }",
    ".gmark-badge-label { display: block; min-width: 18px; height: 18px; padding: 0 4px;",
    "  border-radius: 2px 0 4px 0; background: #e5484d; color: #fff; font-size: 11px; font-weight: 600;",
    "  line-height: 18px; text-align: center; }",
    ".gmark-layer { position: fixed; inset: 0; display: none; background: transparent; cursor: crosshair;",
    "  pointer-events: auto; touch-action: none; user-select: none; -webkit-user-select: none;",
    "  -webkit-touch-callout: none; -webkit-tap-highlight-color: transparent; }",
    ".gmark-armed .gmark-layer, .gmark-draft .gmark-layer, .gmark-recording .gmark-layer,",
    ".gmark-finishing .gmark-layer, .gmark-saving .gmark-layer { display: block; }",
    ".gmark-draft .gmark-layer, .gmark-recording .gmark-layer, .gmark-finishing .gmark-layer { cursor: default; }",
    ".gmark-saving .gmark-layer { cursor: progress; }",
    ".gmark-draft-mark { position: fixed; display: none; border: 2px dashed #e5484d; border-radius: 2px;",
    "  pointer-events: none; }",
    ".gmark-draft .gmark-draft-mark, .gmark-recording .gmark-draft-mark, .gmark-finishing .gmark-draft-mark,",
    ".gmark-saving .gmark-draft-mark { display: block; }",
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
    ".gmark-recording .gmark-record::before { border-radius: 2px; }",
    ".gmark-finishing .gmark-record::before, .gmark-menu-uploading .gmark-mrecord::before {",
    "  width: 18px; height: 18px; border: 3px solid rgba(229, 72, 77, 0.3);",
    "  border-top-color: #e5484d; background: transparent; animation: gmark-spin 0.8s linear infinite; }",
    ".gmark-cancel, .gmark-record { display: none; }",
    ".gmark-draft .gmark-cancel, .gmark-draft .gmark-record, .gmark-recording .gmark-cancel, .gmark-recording .gmark-record,",
    ".gmark-finishing .gmark-cancel, .gmark-finishing .gmark-record,",
    ".gmark-saving .gmark-cancel, .gmark-saving .gmark-record { display: block; }",
    ".gmark-armed .gmark-button, .gmark-draft .gmark-button, .gmark-recording .gmark-button,",
    ".gmark-finishing .gmark-button, .gmark-saving .gmark-button { background: #2f6fed; color: #fff; }",
    ".gmark-saving .gmark-control { cursor: progress; }",
    ".gmark-saving .gmark-cancel, .gmark-saving .gmark-record, .gmark-recording .gmark-cancel,",
    ".gmark-recording .gmark-button, .gmark-finishing .gmark-cancel, .gmark-finishing .gmark-button,",
    ".gmark-draft .gmark-record.gmark-full { opacity: 0.5; }",
    ".gmark-recording .gmark-cancel, .gmark-recording .gmark-button, .gmark-finishing .gmark-control,",
    ".gmark-draft .gmark-record.gmark-full { cursor: default; }",
    ".gmark-saving .gmark-button::before { content: ''; display: block; width: 18px; height: 18px; margin: auto;",
    "  border: 3px solid rgba(255, 255, 255, 0.4); border-top-color: #fff; border-radius: 50%;",
    "  animation: gmark-spin 0.8s linear infinite; }",
    "@keyframes gmark-spin { to { transform: rotate(360deg); } }",
    ".gmark-down .gmark-button { display: none; }",
    ".gmark-msg { position: fixed; display: none; max-width: 220px; padding: 8px 12px; border: 1px solid #3a3a3a;",
    "  border-radius: 8px; background: #161616; color: #f5f5f5; line-height: 1.4;",
    "  box-shadow: 0 4px 16px rgba(0, 0, 0, 0.4); pointer-events: none; }",
    ".gmark-msg.gmark-show { display: block; }",
    // A light card with a fine border and a soft shadow, so it reads as
    // gmark's own panel on top of any page. The card itself never scrolls:
    // its header and notice stay put and only the body scrolls.
    ".gmark-panel { position: fixed; left: 8px; right: 8px; display: none; flex-direction: column;",
    "  max-height: calc(50% - 16px); overflow: hidden; padding: 20px 22px;",
    "  border: 1px solid rgba(0, 0, 0, 0.08); border-radius: 16px;",
    "  background: #fff; color: #57606a; font: 14px/1.5 " + SANS + ";",
    "  box-shadow: 0 12px 32px rgba(0, 0, 0, 0.18); pointer-events: auto;",
    "  touch-action: manipulation; -webkit-tap-highlight-color: transparent; }",
    ".gmark-at-bottom { bottom: calc(8px + env(safe-area-inset-bottom, 0px)); }",
    ".gmark-at-top { top: calc(8px + env(safe-area-inset-top, 0px)); }",
    ".gmark-menu .gmark-panel, .gmark-menu-recording .gmark-panel, .gmark-menu-uploading .gmark-panel,",
    ".gmark-deleting .gmark-panel { display: flex; }",
    ".gmark-menu .gmark-button, .gmark-menu-recording .gmark-button, .gmark-menu-uploading .gmark-button,",
    ".gmark-deleting .gmark-button { display: none; }",
    ".gmark-head { display: flex; flex: none; align-items: center; justify-content: space-between; gap: 12px;",
    "  padding-bottom: 14px; border-bottom: 1px solid #eef0f2; }",
    ".gmark-title { margin: 0; color: #1f2328; font: 500 16px/1.2 " + MONO + "; letter-spacing: 0.04em; }",
    ".gmark-tools { display: flex; flex: none; gap: 8px; align-items: center; }",
    // Record, bin, and close are matching rings. The ::after widens each
    // tap area to 40 pixels without overlapping its neighbour's.
    ".gmark-tool { position: relative; display: inline-flex; flex: none; align-items: center;",
    "  justify-content: center; width: 32px; height: 32px; margin: 0; padding: 0; border: 1px solid #d0d7de;",
    "  border-radius: 50%; background: #fff; color: #1f2328; cursor: pointer; }",
    ".gmark-tool::after { content: ''; position: absolute; inset: -4px; border-radius: 50%; }",
    ".gmark-tool .gmark-icon { flex: none; width: 18px; height: 18px; margin: 0; }",
    ".gmark-close { color: #57606a; }",
    ".gmark-menu .gmark-close:hover { color: #1f2328; }",
    ".gmark-notice { flex: none; margin-top: 12px; color: #57606a; font: 13px/1.5 " + MONO + "; }",
    ".gmark-notice:empty { display: none; }",
    ".gmark-confirm { display: block; width: 100%; min-height: 36px; margin: 0; padding: 6px 12px;",
    "  border: 0; border-radius: 18px; background: #e5484d; color: #fff;",
    "  font: 600 14px/1.5 " + SANS + "; cursor: pointer; }",
    ".gmark-body { flex: 1 1 auto; min-height: 0; overflow-y: auto; overscroll-behavior: contain;",
    "  padding-top: 6px; }",
    ".gmark-list { margin: 0; padding: 0; list-style: none; }",
    ".gmark-list li { display: flex; align-items: center; gap: 12px; min-height: 48px; padding: 8px 0;",
    "  overflow-wrap: anywhere; }",
    ".gmark-list li + li { border-top: 1px solid #eef0f2; }",
    ".gmark-label, .gmark-num { color: #1f2328; font: 13px/1.5 " + MONO + "; }",
    ".gmark-num { flex: none; min-width: 32px; text-align: center; }",
    ".gmark-size, .gmark-loading { flex: none; color: #57606a; font: 12px/1.5 " + MONO + "; }",
    ".gmark-loading:empty { display: none; }",
    ".gmark-empty { margin: 8px 0 0; }",
    ".gmark-play, .gmark-eye { display: inline-flex; flex: none; align-items: center; justify-content: center;",
    "  width: 32px; height: 32px; margin: 0; padding: 0; border: 1px solid #d0d7de; border-radius: 50%;",
    "  background: #fff; color: #1f2328; cursor: pointer; }",
    ".gmark-play[data-state='loading'] { border-style: dashed; color: #8c959f; }",
    ".gmark-eye .gmark-icon { flex: none; width: 18px; height: 18px; margin: 0; }",
    ".gmark-eye[aria-pressed='true'] { border-style: dashed; background: #f6f8fa; color: #8c959f; }",
    ".gmark-off .gmark-num, .gmark-off .gmark-summary { color: #8c959f; }",
    ".gmark-glyph { display: block; flex: none; width: 16px; height: 16px; fill: currentColor; stroke: none; }",
    ".gmark-icon { display: block; width: 22px; height: 22px; margin: auto; fill: none; stroke: currentColor;",
    "  stroke-width: 2; stroke-linecap: round; stroke-linejoin: round; }",
    ".gmark-mrecord { color: #e5484d; }",
    ".gmark-menu-uploading .gmark-mrecord .gmark-glyph { display: none; }",
    ".gmark-menu-uploading .gmark-mrecord::before { content: ''; display: block; box-sizing: border-box;",
    "  border-radius: 50%; }",
    ".gmark-marks.gmark-hidden { display: none; }",
    ".gmark-bin.gmark-sure { border-color: #e5484d; background: #e5484d; color: #fff; }",
    ".gmark-menu-recording .gmark-bin, .gmark-menu-recording .gmark-close, .gmark-menu-recording .gmark-play,",
    ".gmark-menu-recording .gmark-eye, .gmark-menu-uploading .gmark-eye, .gmark-deleting .gmark-eye,",
    ".gmark-menu-uploading .gmark-bin, .gmark-menu-uploading .gmark-close, .gmark-menu-uploading .gmark-play,",
    ".gmark-deleting .gmark-tool, .gmark-deleting .gmark-close, .gmark-deleting .gmark-play { opacity: 0.5; cursor: default; }"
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

  // What the menu's notice says while the menu is busy.
  var NOTICES = {
    "menu-recording": "recording\u2026",
    "menu-uploading": "uploading\u2026",
    deleting: "deleting\u2026"
  };

  // The corner button's text and label in each state.
  var BUTTON = {
    idle: ["+", "gmark: mark something"],
    armed: ["\u00d7", "gmark: cancel"],
    draft: ["\u2713", "gmark: save mark"],
    recording: ["\u2713", "gmark: save mark"],
    finishing: ["\u2713", "gmark: save mark"],
    saving: ["", "gmark: saving"]
  };

  var token = null; // the token in use; "" when no token is required; null while off
  // off, idle, armed, draft, recording, finishing, saving,
  // menu, menu-recording, menu-uploading, deleting
  var state = "off";
  var ui = null;
  var gesture = null;
  var draft = null; // {mark, box, pos, voices}: the unsaved mark, placed like a saved one, and its recordings
  var drawn = []; // {mark, box, pos}
  // The open menu: its mark's ID, where the panel sits ("top" or "bottom"),
  // whether the bin waits for its second tap, and whether an upload is in
  // flight.
  var menu = null;
  var menuSeq = 0; // a menu upload or delete whose number is no longer menuSeq is ignored
  // The voice note loading or playing in the menu, {k, source}; source is
  // its AudioBufferSourceNode once it has started, and null while the note
  // is still being fetched and decoded.
  var playing = null;
  var audioCtx = null; // one AudioContext for the page, made on the first play tap
  // The recording in progress, {stream, recorder, chunks}, kept in one place
  // so dropRecording can always stop it. Replacing it marks a microphone
  // request that is still waiting as abandoned.
  var rec = null;
  var tracker = 0;
  var poller = 0;
  var loading = false; // a GET /marks is in flight, or its previews are being applied
  var reloadQueued = false; // send another GET /marks when it finishes
  // The previews applied in this page load, by "M-7/2": {id, url, order,
  // style, script, hidden, removed}. url is the page the mark belongs to. hidden
  // means client-side navigation took the style off, so it goes back on
  // return. They are kept until the page is unloaded, so no preview is ever
  // applied twice, even after the overlay turns off and on again, or
  // client-side navigation leaves the page and comes back.
  var applied = {};
  // The previews switched off with their eye button, by "M-7:2", each with
  // the page URL of its mark. Kept in sessionStorage when it can be, else
  // only for this page load.
  var previewsOff = readPreviewsOff();
  var msgTimer = 0;
  var loadSeq = 0;
  var saveSeq = 0; // a save whose number is no longer saveSeq is ignored
  // navSeq goes up each time the page URL is seen to change, so a load sent
  // before a navigation is ignored even if the page has come back to its URL.
  var navSeq = 0;
  var lastURL = pageURL();

  enable();
  window.addEventListener("hashchange", enable);
  window.addEventListener("pagehide", onPageHide);
  window.addEventListener("popstate", onNavigate);
  // The Navigation API also reports pushState and replaceState, which fire
  // no event of their own; without it, the tracker notices URL changes.
  if (window.navigation && typeof window.navigation.addEventListener === "function") {
    window.navigation.addEventListener("currententrychange", onNavigate);
  }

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
    var panel = div("gmark-panel");
    var msg = div("gmark-msg");
    root.append(marks, draftBox, layer, drag, cancel, record, button, panel, msg);
    shadow.appendChild(root);

    STOPPED_EVENTS.forEach(function (type) {
      layer.addEventListener(type, stop, { passive: false });
      [cancel, record, button, panel].forEach(function (el) {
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
    record.addEventListener("click", onRecord);

    ui = {
      host: host, root: root, marks: marks, draftBox: draftBox, layer: layer, drag: drag,
      button: button, record: record, panel: panel, msg: msg
    };
    document.documentElement.appendChild(host);
    window.addEventListener("scroll", placeMarks, { capture: true, passive: true });
    window.addEventListener("resize", placeMarks);
    tracker = setInterval(trackPage, TRACK_INTERVAL);
    poller = setInterval(poll, POLL_INTERVAL);
    document.addEventListener("visibilitychange", onVisibilityChange);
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
    clearInterval(poller);
    document.removeEventListener("visibilitychange", onVisibilityChange);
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

  // Escape is caught only while armed, on a draft, or in a menu that is not
  // recording, uploading, or deleting. It cancels or closes.
  function escapes(s) {
    return s === "armed" || s === "draft" || s === "menu";
  }

  // hasDraft reports whether a draft is open in state s.
  function hasDraft(s) {
    return s === "draft" || s === "recording" || s === "finishing" || s === "saving";
  }

  function inMenu(s) {
    return s === "menu" || s === "menu-recording" || s === "menu-uploading" || s === "deleting";
  }

  // keepsRecording reports whether a recording may still be running or
  // finishing in state s.
  function keepsRecording(s) {
    return s === "recording" || s === "finishing" || s === "menu-recording" || s === "menu-uploading";
  }

  // Leaving the draft states throws the draft and its recordings away, and
  // leaving the menu states closes the menu.
  function setState(next) {
    if (escapes(state) && !escapes(next)) window.removeEventListener("keydown", onKey, true);
    if (!escapes(state) && escapes(next)) window.addEventListener("keydown", onKey, true);
    if (state === "menu" && next !== "menu") window.removeEventListener("pointerdown", onOutsideDown, true);
    if (state !== "menu" && next === "menu") window.addEventListener("pointerdown", onOutsideDown, true);
    if (state === "armed" && next !== "armed") endGesture();
    if (!keepsRecording(next)) dropRecording();
    if (!hasDraft(next)) draft = null;
    if (!inMenu(next)) closeMenu();
    state = next;
    if (!ui) return;
    ui.root.className = "gmark-root gmark-" + next;
    var b = BUTTON[next] || BUTTON.idle;
    ui.button.textContent = b[0];
    ui.button.setAttribute("aria-label", b[1]);
    ui.button.title = b[1];
    updateRecordButton();
    if (menu) updateMenuButtons();
  }

  function updateRecordButton() {
    var full = !!draft && draft.voices.length >= MAX_VOICE_NOTES;
    var label = state === "recording" ? "gmark: stop recording" : "gmark: record a voice note";
    ui.record.classList.toggle("gmark-full", full);
    ui.record.setAttribute("aria-label", label);
    ui.record.title = label;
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

  // onOutsideDown closes the menu when a tap lands outside its panel, as
  // Escape does, so not while recording, uploading, or deleting. The tap
  // still reaches the page, which stays usable while the menu is open.
  function onOutsideDown(e) {
    if (state !== "menu" || e.composedPath().indexOf(ui.panel) !== -1) return;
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
    if (gesture || hasDraft(state)) e.preventDefault();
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
  // token header when sent is "". A string body is sent as JSON; a FormData
  // body as multipart; a Blob with its own type. It resolves to {status,
  // data} once the whole body is read, or rejects on a network error or
  // after timeout milliseconds. With binary, data is an ArrayBuffer for a 2xx
  // reply.
  function request(method, path, sent, body, timeout, binary) {
    var ctrl = new AbortController();
    var timer = setTimeout(function () {
      ctrl.abort();
    }, timeout || REQUEST_TIMEOUT);
    var headers = {};
    if (sent) headers[TOKEN_HEADER] = sent;
    if (typeof body === "string") headers["Content-Type"] = "application/json";
    return fetch(BASE + path, {
      method: method,
      headers: headers,
      body: body,
      signal: ctrl.signal,
      credentials: "omit",
      cache: "no-store"
    })
      .then(function (res) {
        if (binary && res.ok) {
          return res.arrayBuffer().then(function (buf) {
            return { status: res.status, data: buf };
          });
        }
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
    draft = { mark: markBody(fields), box: ui.draftBox, pos: "", voices: [] };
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

  // save sends the draft, as JSON, or as multipart with the mark first and
  // then its recordings in order. A 401 follows reject401 and drops the
  // draft. Any other failure goes back to the draft with its recordings. A
  // 5xx, timeout, or network error may have saved the mark after all, so it
  // is not reported as a failure, and the marks are reloaded to show what
  // the server has.
  function save() {
    setState("saving");
    var seq = ++saveSeq;
    var sent = token;
    var body = JSON.stringify(draft.mark);
    var timeout = REQUEST_TIMEOUT;
    if (draft.voices.length) {
      var form = new FormData();
      form.append("mark", new Blob([body], { type: "application/json" }));
      draft.voices.forEach(function (voice) {
        form.append("voice", voice);
      });
      body = form;
      timeout = UPLOAD_TIMEOUT;
    }
    request("POST", "/marks", sent, body, timeout).then(
      function (res) {
        if (seq !== saveSeq) return;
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
          // A load sent before the save would draw the page without the new
          // mark; the reload below replaces it. A poll may already have
          // drawn the new mark.
          ignorePendingLoads();
          if (res.data) {
            drawMarks(
              drawn
                .map(markOf)
                .filter(function (m) {
                  return m.id !== res.data.id;
                })
                .concat([res.data])
            );
          }
          setState("idle");
          loadMarks();
          return;
        }
        backToDraft(res.status >= 400 && res.status < 500 ? NOT_SAVED : NOT_CONFIRMED);
      },
      function () {
        if (seq === saveSeq && state === "saving") backToDraft(NOT_CONFIRMED);
      }
    );
  }

  function backToDraft(message) {
    setState("draft");
    showMessage(message, 6000);
    if (message === NOT_CONFIRMED) loadMarks();
  }

  // --- voice notes on a draft ---

  // Recordings stay in the browser until the check is tapped, so cancel
  // leaves nothing on the server.
  function onRecord() {
    if (state === "recording") {
      stopRecording();
      return;
    }
    if (state !== "draft" || draft.voices.length >= MAX_VOICE_NOTES) return;
    startRecording("recording");
  }

  // startRecording asks for the microphone and records in state next,
  // "recording" on a draft or "menu-recording" in a menu.
  function startRecording(next) {
    var md = navigator.mediaDevices;
    if (!window.isSecureContext || typeof MediaRecorder !== "function" || !md || !md.getUserMedia) {
      showMessage(NEEDS_HTTPS, 4000);
      return;
    }
    var r = { stream: null, recorder: null, chunks: [] };
    rec = r;
    setState(next);
    md.getUserMedia({ audio: true }).then(
      function (stream) {
        if (rec !== r) {
          stopTracks(stream); // abandoned while the owner was asked
          return;
        }
        r.stream = stream;
        try {
          r.recorder = new MediaRecorder(stream);
          r.recorder.ondataavailable = function (e) {
            if (e.data && e.data.size) r.chunks.push(e.data);
          };
          r.recorder.onstop = function () {
            finishRecording(r);
          };
          r.recorder.onerror = stopRecording;
          r.recorder.start();
        } catch (e) {
          recordingFailed(r);
        }
      },
      function () {
        recordingFailed(r);
      }
    );
  }

  // recordingHome is the state a recording returns to.
  function recordingHome() {
    return menu ? "menu" : "draft";
  }

  function recordingFailed(r) {
    if (rec !== r) return;
    dropRecording();
    setState(recordingHome());
    showMessage(NO_MICROPHONE, 4000);
  }

  // stopRecording ends the recording and keeps it. Before the microphone
  // was granted there is nothing to keep.
  function stopRecording() {
    if ((state !== "recording" && state !== "menu-recording") || !rec) return;
    if (!rec.recorder) {
      dropRecording();
      setState(recordingHome());
      return;
    }
    setState(menu ? "menu-uploading" : "finishing");
    // After a recorder error the recorder may already be inactive, with its
    // last data and its stop event still to come; onstop finishes then.
    if (rec.recorder.state !== "inactive") rec.recorder.stop();
  }

  // finishRecording joins the recorded data into one Blob, unless it is too
  // long or in a format the server refuses. On a draft the Blob is added to
  // the draft; in a menu it is uploaded straight away.
  function finishRecording(r) {
    if (rec !== r) return;
    rec = null;
    stopTracks(r.stream);
    var first = r.chunks[0];
    var type = VOICE_TYPES[baseType(r.recorder.mimeType || (first && first.type) || "")];
    var voice = new Blob(r.chunks, { type: type || "" });
    var problem = !type ? BAD_FORMAT : voice.size > MAX_VOICE_BYTES ? TOO_LONG : "";
    if (menu) {
      if (problem || !voice.size) {
        setState("menu");
        if (problem) showMessage(problem, 4000);
      } else {
        uploadVoice(voice);
      }
      return;
    }
    setState("draft");
    if (problem) showMessage(problem, 4000);
    else if (voice.size > 0) draft.voices.push(voice);
    updateRecordButton();
  }

  function baseType(mediaType) {
    return mediaType.split(";")[0].trim().toLowerCase();
  }

  // dropRecording stops any recording without keeping it: the recorder and
  // its data, the microphone tracks, and a microphone request still waiting
  // for the owner's answer.
  function dropRecording() {
    var r = rec;
    rec = null;
    if (!r) return;
    if (r.recorder) {
      r.recorder.ondataavailable = null;
      r.recorder.onstop = null;
      r.recorder.onerror = null;
      if (r.recorder.state !== "inactive") {
        try {
          r.recorder.stop();
        } catch (e) {
          // Already stopped.
        }
      }
    }
    stopTracks(r.stream);
  }

  // A page kept in the back-forward cache can be shown again, so the draft
  // or menu is left usable without its unfinished recording. A save, upload,
  // or delete still in flight is ignored; it may have taken effect, so it is
  // shown as unconfirmed.
  function onPageHide() {
    dropRecording();
    stopPlaying();
    if (state === "recording" || state === "finishing") setState("draft");
    if (state === "menu-recording" || (state === "menu-uploading" && !menu.sending)) setState("menu");
    if (state === "saving") {
      saveSeq++;
      backToDraft(NOT_CONFIRMED);
    }
    if (state === "menu-uploading" || state === "deleting") {
      menuSeq++;
      menuUnconfirmed(state === "deleting" ? DELETE_NOT_CONFIRMED : VOICE_NOT_CONFIRMED);
    }
  }

  function stopTracks(stream) {
    if (!stream) return;
    stream.getTracks().forEach(function (track) {
      track.stop();
    });
  }

  // noteURL counts a change of the page URL since it was last looked at and
  // reports whether there was one. On a change it takes the previous page's
  // marks and preview styles off at once, so they never show on the new
  // page, even if its marks fail to load. They are not deleted: the next
  // load for their page draws them again.
  function noteURL() {
    var url = pageURL();
    if (url === lastURL) return false;
    lastURL = url;
    navSeq++;
    hideOtherPreviews(url);
    if (ui) drawMarks([]);
    return true;
  }

  // onNavigate loads the marks of the page client-side navigation went to.
  function onNavigate() {
    if (noteURL() && ui) loadMarks();
  }

  function trackPage() {
    onNavigate();
    placeMarks();
  }

  // loadMarks fetches the page's marks, redraws them, and updates the
  // previews. Only one request is in flight at a time: a load asked for
  // while one is running is sent once that one finishes, so a newer request
  // never overtakes an older one. A reply to a load sent before the page
  // URL last changed is dropped, whatever its status, and the load sent
  // again, so one page's previews never run on another, a 401 for a page
  // left behind never turns the overlay off, and a reply held across a trip
  // away and back never brings back a mark deleted in the meantime. A load
  // counts as running until its previews are applied, script previews
  // included, so a second batch never starts while one waits for a script.
  function loadMarks() {
    if (loading) {
      reloadQueued = true;
      return;
    }
    loading = true;
    noteURL();
    var sent = token;
    var seq = loadSeq;
    var nav = navSeq;
    var url = lastURL;
    var finish = function () {
      loading = false;
      if (!reloadQueued) return;
      reloadQueued = false;
      if (ui) loadMarks();
    };
    request("GET", "/marks?url=" + encodeURIComponent(url), sent, null)
      .then(
        function (res) {
          noteURL();
          if (nav !== navSeq) {
            reloadQueued = true;
            return;
          }
          if (res.status === 401) {
            reject401(sent);
            return;
          }
          if (res.status !== 200 || !Array.isArray(res.data)) return;
          if (seq !== loadSeq || sent !== token || !ui) return;
          drawMarks(res.data);
          return updatePreviews(res.data, url);
        },
        function () {
          // The marks stay as drawn; the next poll, load, or save tries again.
        }
      )
      .then(finish, finish);
  }

  // poll reloads the marks while the page is visible, so marks and previews
  // added elsewhere appear without a reload. A poll is skipped while a load
  // is still in flight.
  function poll() {
    if (loading || !ui || document.visibilityState !== "visible") return;
    loadMarks();
  }

  // Switching tabs or minimizing the browser hides the page without a
  // pagehide, so a voice note playing or loading is stopped here too.
  function onVisibilityChange() {
    if (document.visibilityState === "hidden") stopPlaying();
    else poll();
  }

  // ignorePendingLoads drops the replies of loads already sent. Call it after
  // changing a mark from a confirmed reply, since an older load would
  // otherwise redraw the mark as it was before the change.
  function ignorePendingLoads() {
    loadSeq++;
  }

  // --- numbered marks ---

  function markOf(d) {
    return d.mark;
  }

  // drawMarks shows the saved marks in list. A mark already drawn keeps its
  // outline and badge, so a poll never takes away a tap in progress. An
  // open menu is redrawn when its mark changed, or closed if its mark is
  // gone.
  function drawMarks(list) {
    var old = {};
    drawn.forEach(function (d) {
      old[d.mark.id] = d;
    });
    var menuChanged = false;
    drawn = list.map(function (mark) {
      var d = old[mark.id];
      if (!d) return newMark(mark);
      delete old[mark.id];
      if (menu && menu.id === mark.id && JSON.stringify(d.mark) !== JSON.stringify(mark)) menuChanged = true;
      d.mark = mark;
      return d;
    });
    Object.keys(old).forEach(function (id) {
      old[id].box.remove();
    });
    placeMarks();
    if (menu) {
      if (!drawnMark(menu.id)) setState("idle");
      else if (menuChanged) renderMenu();
    }
  }

  // newMark draws the outline and badge of a saved mark.
  function newMark(mark) {
    var box = div("gmark-mark");
    var badge = document.createElement("button");
    badge.type = "button";
    badge.className = "gmark-badge";
    badge.setAttribute("aria-label", "gmark: open " + mark.id);
    var label = document.createElement("span");
    label.className = "gmark-badge-label";
    label.textContent = String(mark.number);
    badge.appendChild(label);
    box.appendChild(badge);
    ui.marks.appendChild(box);
    var d = { mark: mark, box: box, badge: badge, pos: "" };
    STOPPED_EVENTS.forEach(function (type) {
      badge.addEventListener(type, stop, { passive: true });
    });
    badge.addEventListener("click", function () {
      openMenu(d);
    });
    return d;
  }

  function drawnMark(id) {
    for (var i = 0; i < drawn.length; i++) {
      if (drawn[i].mark.id === id) return drawn[i];
    }
    return null;
  }

  // removeMark takes a deleted mark and its previews off the page, forgets
  // which of its previews were switched off, and closes its menu.
  function removeMark(id) {
    ignorePendingLoads();
    var d = drawnMark(id);
    if (d) {
      d.box.remove();
      drawn.splice(drawn.indexOf(d), 1);
    }
    if (menu && menu.id === id) setState("idle");
    removePreviews(id);
    forgetPreviewsOff(function (key) {
      return key.split(":")[0] === id;
    });
  }

  // --- previews ---

  // updatePreviews takes the full list of marks for url from one reply.
  // Previews of other pages, left through client-side navigation, have
  // their styles taken off but are not removed. Previews of this page whose
  // mark is no longer listed are removed. Then this page's previews are
  // shown in the order the agent proposed them across all marks: styles
  // that navigation took off are put back, and previews not yet applied in
  // this page load are applied; a script never runs twice. A style taken
  // off by anything else, such as a later preview's script, stays off. The
  // server gives out orders and reads under one lock, so a reply never holds
  // a proposal without every earlier one, and an open page ends up as a
  // reloaded page does. A script preview is loaded from the gmark server and
  // the batch waits for it to run or fail before going on, so order is kept;
  // the returned promise settles when the batch is done. A preview script
  // that navigates stops the batch: the rest wait until the page is back on
  // url, and the marks are loaded again. So does a change to the marks while
  // a script loads, such as a delete, or the overlay turning off. Previews
  // switched off in this tab are skipped, so no poll or new proposal turns
  // them back on.
  function updatePreviews(list, url) {
    var listed = {};
    var todo = [];
    list.forEach(function (m) {
      listed[m.id] = true;
      (m.previews || []).forEach(function (p) {
        todo.push({ id: m.id, preview: p });
      });
    });
    hideOtherPreviews(url);
    var gone = {};
    Object.keys(applied).forEach(function (key) {
      var a = applied[key];
      if (a.url === url && !listed[a.id]) gone[a.id] = true;
    });
    Object.keys(gone).forEach(removePreviews);
    forgetPreviewsOff(function (key) {
      return previewsOff[key] === url && !listed[key.split(":")[0]];
    });
    todo.sort(function (a, b) {
      return a.preview.order - b.preview.order;
    });
    var nav = navSeq;
    var seq = loadSeq;
    var stillHere = function () {
      noteURL();
      if (nav === navSeq && seq === loadSeq && ui) return true;
      reloadQueued = true;
      return false;
    };
    var i = 0;
    var next = function () {
      while (i < todo.length) {
        var t = todo[i++];
        // Read now, not when the batch began: the eye button may have
        // applied it while the batch waited for a script.
        var a = applied[t.id + "/" + t.preview.number];
        var wait = null;
        if (!a) {
          if (!isPreviewOff(t.id, t.preview.number)) wait = applyPreview(t.id, url, t.preview);
        } else if (a.hidden && !a.removed) {
          a.hidden = false;
          placeStyle(a, true);
        }
        if (wait) {
          return wait.then(function (done) {
            if (!done) reloadQueued = true;
            else if (stillHere()) return next();
          });
        }
        if (!stillHere()) return;
      }
    };
    return Promise.resolve(next());
  }

  // applyPreview changes the page as the agent proposed: css as one style
  // sheet in its place in the proposal order, so later proposals win, and
  // script run once. For a script it returns a promise that resolves to
  // true once the script has run or failed, or to false if the page had
  // left url before the script could run. Then the preview is taken back
  // off, style included, so the next load for url applies it in its turn.
  function applyPreview(id, url, p) {
    var key = id + "/" + p.number;
    var a = { id: id, url: url, order: p.order, style: null, script: !!p.script, hidden: false, removed: false };
    applied[key] = a;
    if (p.css) {
      a.style = previewStyle(key, p.css);
      placeStyle(a, true);
    }
    if (!p.script) return null;
    return runScript(key, p.guid, url).then(function (done) {
      if (!done) {
        if (a.style) removeStyle(a.style);
        delete applied[key];
      }
      return done;
    });
  }

  // runScript runs a preview script from <gmark server>/preview/<guid>.js
  // with a <script src>, which a page Content-Security-Policy that allows
  // the gmark origin lets through even when it blocks eval. The element
  // carries url as data-gmark-url, and the served file runs the preview's
  // code only while the page is still on that URL; otherwise it marks the
  // element data-gmark-skipped. The browser runs a loaded script before its
  // load event, so without this a script still downloading when the page
  // navigated would run on the new page. The served file marks the element
  // data-gmark-ran once the preview's code has finished without an error;
  // a script error from another origin reaches the page only as "Script
  // error.", so a load without either mark is a failure. The element is
  // removed once it has loaded or failed. The promise resolves to false if
  // the script was skipped, and to true otherwise.
  function runScript(key, guid, url) {
    return new Promise(function (resolve) {
      var failed = function (why) {
        console.warn("gmark: preview " + key + " failed", why);
        showMessage("preview " + key + " failed", 6000);
        resolve(true);
      };
      if (!guid) {
        failed("the server gave no address for its script");
        return;
      }
      var el = document.createElement("script");
      el.addEventListener("load", function () {
        var ran = el.hasAttribute("data-gmark-ran");
        var skipped = el.hasAttribute("data-gmark-skipped");
        el.remove();
        if (ran) resolve(true);
        else if (skipped) resolve(false);
        else failed("the script threw an error");
      });
      el.addEventListener("error", function () {
        el.remove();
        failed("the script could not be loaded");
      });
      el.setAttribute("data-gmark-url", url);
      el.src = BASE + "/preview/" + encodeURIComponent(guid) + ".js";
      (document.head || document.documentElement).appendChild(el);
    });
  }

  // hideOtherPreviews takes off the styles of previews that belong to a page
  // other than url. They stay in applied, so returning to their page puts
  // them back without running their scripts again. A style already off the
  // page, such as one a later preview's script removed, is not marked
  // hidden, so it stays off.
  function hideOtherPreviews(url) {
    Object.keys(applied).forEach(function (key) {
      var a = applied[key];
      if (a.url === url || !a.style || !styleOn(a.style)) return;
      removeStyle(a.style);
      a.hidden = true;
    });
  }

  // Preview CSS goes into a constructed style sheet on
  // document.adoptedStyleSheets, because a page Content-Security-Policy
  // without 'unsafe-inline' in style-src drops <style> elements but not
  // constructed sheets. Browsers without constructed sheets get a <style>
  // element at the end of the head instead. Either way the style carries its
  // preview name, as the sheet's gmarkPreview property or the element's
  // data-gmark-preview attribute, so a later preview script can find it.
  var adoptSheets =
    "adoptedStyleSheets" in document &&
    typeof CSSStyleSheet === "function" &&
    "replaceSync" in CSSStyleSheet.prototype;

  function previewStyle(key, css) {
    if (adoptSheets) {
      try {
        var sheet = new CSSStyleSheet();
        sheet.replaceSync(css);
        sheet.gmarkPreview = key;
        return sheet;
      } catch (e) {
        adoptSheets = false;
      }
    }
    var style = document.createElement("style");
    style.setAttribute("data-gmark-preview", key);
    style.textContent = css;
    return style;
  }

  function isSheet(style) {
    return typeof CSSStyleSheet === "function" && style instanceof CSSStyleSheet;
  }

  function styleOn(style) {
    if (isSheet(style)) return document.adoptedStyleSheets.indexOf(style) >= 0;
    return style.isConnected;
  }

  // appendStyle puts a preview style after every other style of its kind,
  // or moves it there. The list is assigned, not changed in place, because
  // some browsers give out a frozen array.
  function appendStyle(style) {
    if (isSheet(style)) {
      document.adoptedStyleSheets = withoutSheet(style).concat(style);
    } else {
      (document.head || document.documentElement).appendChild(style);
    }
  }

  function removeStyle(style) {
    if (isSheet(style)) document.adoptedStyleSheets = withoutSheet(style);
    else style.remove();
  }

  function withoutSheet(sheet) {
    return Array.prototype.filter.call(document.adoptedStyleSheets, function (s) {
      return s !== sheet;
    });
  }

  // removePreviews removes the preview styles of a deleted mark. What a
  // preview script did cannot be undone without a reload, and gmark never
  // reloads the page by itself, so the owner is told.
  function removePreviews(id) {
    var scripted = false;
    Object.keys(applied).forEach(function (key) {
      var a = applied[key];
      if (a.id !== id || a.removed) return;
      a.removed = true;
      if (a.style) removeStyle(a.style);
      if (a.script) scripted = true;
    });
    if (scripted && ui) showMessage("reload to remove the preview of " + id, 6000);
  }

  // placeStyle puts a preview style in its place in the proposal order,
  // among the preview styles of its kind on the page. A style switched back
  // on by the eye button goes just after the one with the closest earlier
  // order, else just before the one with the closest later order, else at
  // the end. A style a batch applies or puts back goes just before the one
  // with the closest later order, else at the end, so it still follows the
  // page's own styles; a later one can already be on when the eye button
  // switched it on while the batch waited for a script. Only this style
  // moves; every other style, the page's own included, stays where it is.
  function placeStyle(a, fromBatch) {
    var prev = null;
    var next = null;
    Object.keys(applied).forEach(function (key) {
      var b = applied[key];
      if (b === a || !b.style || !styleOn(b.style) || isSheet(b.style) !== isSheet(a.style)) return;
      if (b.order < a.order && (!prev || b.order > prev.order)) prev = b;
      if (b.order > a.order && (!next || b.order < next.order)) next = b;
    });
    if (fromBatch) prev = null;
    if (!prev && !next) {
      appendStyle(a.style);
    } else if (isSheet(a.style)) {
      var list = withoutSheet(a.style);
      var at = prev ? list.indexOf(prev.style) + 1 : list.indexOf(next.style);
      list.splice(at, 0, a.style);
      document.adoptedStyleSheets = list;
    } else if (prev) {
      prev.style.parentNode.insertBefore(a.style, prev.style.nextSibling);
    } else {
      next.style.parentNode.insertBefore(a.style, next.style);
    }
  }

  // --- previews switched off in this tab ---

  function readPreviewsOff() {
    try {
      var v = JSON.parse(sessionStorage.getItem(PREVIEWS_OFF_KEY) || "{}");
      return v && typeof v === "object" && !Array.isArray(v) ? v : {};
    } catch (e) {
      return {};
    }
  }

  // savePreviewsOff reports whether the list reached sessionStorage.
  function savePreviewsOff() {
    try {
      if (Object.keys(previewsOff).length) sessionStorage.setItem(PREVIEWS_OFF_KEY, JSON.stringify(previewsOff));
      else sessionStorage.removeItem(PREVIEWS_OFF_KEY);
      return true;
    } catch (e) {
      return false;
    }
  }

  function isPreviewOff(id, number) {
    return Object.prototype.hasOwnProperty.call(previewsOff, id + ":" + number);
  }

  // forgetPreviewsOff drops the entries whose key matches, such as those of
  // a deleted mark.
  function forgetPreviewsOff(match) {
    var changed = false;
    Object.keys(previewsOff).forEach(function (key) {
      if (!match(key)) return;
      delete previewsOff[key];
      changed = true;
    });
    if (changed) savePreviewsOff();
  }

  // onEye switches preview p of mark id off or on. A CSS preview changes at
  // once, in its place in the proposal order. A script cannot be taken back
  // or run out of order, so a preview with a script reloads the page, which
  // then applies only the previews that are on. If sessionStorage cannot
  // keep the choice, a reload would forget it, so nothing changes.
  function onEye(id, p) {
    if (state !== "menu") return;
    var key = id + ":" + p.number;
    var off = !isPreviewOff(id, p.number);
    if (off) previewsOff[key] = lastURL;
    else delete previewsOff[key];
    var saved = savePreviewsOff();
    if (p.script) {
      if (saved) {
        location.reload();
        return;
      }
      if (off) delete previewsOff[key];
      else previewsOff[key] = lastURL;
      showMessage(NO_SESSION_STORAGE, 4000);
      return;
    }
    var a = applied[id + "/" + p.number];
    if (off) {
      if (a && a.style) removeStyle(a.style);
    } else if (!a) {
      applyPreview(id, lastURL, p);
      a = applied[id + "/" + p.number];
      if (a.style) placeStyle(a, false);
    } else if (a.style && !a.removed) {
      placeStyle(a, false);
    }
    updateMenuButtons();
  }

  // --- the mark's menu ---

  // openMenu places the panel away from the badge: at the bottom when the
  // badge's centre is in the top half of the viewport, else at the top.
  function openMenu(d) {
    if (state !== "idle") return;
    var r = d.badge.getBoundingClientRect();
    var place = r.top + r.height / 2 < window.innerHeight / 2 ? "bottom" : "top";
    menu = { id: d.mark.id, place: place, sure: false, sending: false };
    setState("menu");
    // The marks' outlines and badges are hidden while the menu is open, so
    // the page under them, previews included, can be seen.
    ui.marks.classList.add("gmark-hidden");
    renderMenu();
  }

  // closeMenu runs when the state leaves the menu states, however the menu
  // closes. Uploads and deletes still in flight are ignored from then on,
  // and the marks' outlines and badges are shown again.
  function closeMenu() {
    if (!menu) return;
    stopPlaying();
    window.removeEventListener("pointerdown", onAnyDown, true);
    menu = null;
    menuSeq++;
    if (!ui) return;
    ui.panel.textContent = "";
    ui.marks.classList.remove("gmark-hidden");
  }

  // renderMenu rebuilds the panel from the mark as last received: a header
  // with the heading and the record, bin, and close buttons, a notice below
  // it, and the list in a body that scrolls on its own, so the header and
  // notice stay in view. All texts are set with textContent.
  function renderMenu() {
    var m = drawnMark(menu.id).mark;
    var p = ui.panel;
    p.className = "gmark-panel gmark-at-" + menu.place;
    p.textContent = "";

    var head = div("gmark-head");
    var title = document.createElement("h2");
    title.className = "gmark-title";
    title.textContent = m.id;
    var tools = div("gmark-tools");
    ui.menuRecord = tool("gmark-mrecord", onMenuRecord);
    ui.bin = tool("gmark-bin", onBin);
    var close = tool("gmark-close", onCloseMenu);
    close.appendChild(icon("M6 6l12 12M18 6L6 18"));
    setLabel(close, "gmark: close menu");
    tools.append(ui.menuRecord, ui.bin, close);
    head.append(title, tools);

    ui.notice = div("gmark-notice");
    ui.confirm = document.createElement("button");
    ui.confirm.type = "button";
    ui.confirm.className = "gmark-confirm";
    ui.confirm.textContent = "Delete " + m.id + "?";
    ui.confirm.addEventListener("click", onBin);

    ui.menuBody = div("gmark-body");
    ui.plays = [];
    ui.eyes = [];
    var items = timeline(m);
    if (!items.length) {
      var none = document.createElement("p");
      none.className = "gmark-empty";
      none.textContent = "No voice notes or previews";
      ui.menuBody.appendChild(none);
    } else {
      var ul = document.createElement("ul");
      ul.className = "gmark-list";
      items.forEach(function (entry) {
        var li = document.createElement("li");
        if (entry.voice) voiceRow(li, entry.item);
        else previewRow(li, m.id, entry.item);
        ul.appendChild(li);
      });
      ui.menuBody.appendChild(ul);
    }

    p.append(head, ui.notice, ui.menuBody);
    updateMenuButtons();
  }

  function voiceRow(li, v) {
    var play = document.createElement("button");
    play.type = "button";
    play.className = "gmark-play";
    play.addEventListener("click", function () {
      onPlay(v.number);
    });
    var loading = span("gmark-loading", "");
    ui.plays.push({ k: v.number, el: play, loading: loading });
    li.append(play, span("gmark-label", "Voice note " + v.number));
    var size = formatBytes(v.bytes);
    if (size) li.append(" ", span("gmark-size", "(" + size + ")"));
    li.append(loading);
  }

  // formatBytes gives a voice note's size as "512 B", "48 KB", or "1.2 MB",
  // or "" when the size is unknown.
  function formatBytes(n) {
    if (typeof n !== "number" || !(n > 0)) return "";
    if (n < 1024) return n + " B";
    if (n < 1024 * 1024) return Math.round(n / 1024) + " KB";
    return (n / (1024 * 1024)).toFixed(1) + " MB";
  }

  // previewRow reads "<k>. <summary>", after the eye button that switches
  // the preview off and on. The space between the two spans is not drawn
  // in the flex row, where the gap spaces them, but keeps the row's text
  // whole.
  function previewRow(li, id, v) {
    var eye = document.createElement("button");
    eye.type = "button";
    eye.className = "gmark-eye";
    eye.addEventListener("click", function () {
      onEye(id, v);
    });
    ui.eyes.push({ id: id, k: v.number, el: eye, li: li });
    li.append(eye, span("gmark-num", v.number + "."), " ", span("gmark-summary", v.summary));
  }

  function span(className, text) {
    var el = document.createElement("span");
    el.className = className;
    el.textContent = text;
    return el;
  }

  // timeline lists a mark's voice notes and previews together, oldest first.
  // Within the same second a voice note comes before a preview, and a lower
  // number first. If any item has no usable created_at, as from an older
  // server, all voice notes come first and then all previews, each by number.
  function timeline(m) {
    var items = [];
    (m.voice_notes || []).forEach(function (v) {
      items.push({ voice: true, item: v, at: seconds(v.created_at) });
    });
    (m.previews || []).forEach(function (v) {
      items.push({ voice: false, item: v, at: seconds(v.created_at) });
    });
    var timed = items.every(function (e) {
      return e.at !== null;
    });
    return items.sort(function (a, b) {
      return (timed ? a.at - b.at : 0) || (a.voice === b.voice ? 0 : a.voice ? -1 : 1) || a.item.number - b.item.number;
    });
  }

  // seconds returns an RFC 3339 time as whole seconds since 1970, or null.
  function seconds(text) {
    if (typeof text !== "string" || !RFC3339.test(text)) return null;
    var ms = Date.parse(text);
    return isNaN(ms) ? null : Math.floor(ms / 1000);
  }

  function tool(className, onClick) {
    var el = document.createElement("button");
    el.type = "button";
    el.className = "gmark-tool " + className;
    el.addEventListener("click", onClick);
    return el;
  }

  // binIcon draws an outline bin: a lid line with a handle, a body with
  // rounded bottom corners, and two lines inside.
  function binIcon() {
    return icon(
      "M3 6h18M9 6V4.5A1.5 1.5 0 0 1 10.5 3h3A1.5 1.5 0 0 1 15 4.5V6" +
        "M5 6l1 13a2 2 0 0 0 2 2h8a2 2 0 0 0 2-2l1-13M10 11v6M14 11v6"
    );
  }

  // eyeIcon draws an open eye, with a slash across it when shut. Both are
  // symmetric about the grid's centre, so they sit centred in the button.
  function eyeIcon(shut) {
    var eye = "M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12zM15 12a3 3 0 1 1-6 0 3 3 0 1 1 6 0z";
    return icon(shut ? eye + "M3 3l18 18" : eye);
  }

  // icon draws an outline icon from one SVG path on a 24 x 24 grid.
  function icon(d) {
    return svgIcon("gmark-icon", "path", { d: d });
  }

  // playGlyph is a filled triangle whose centroid, not its box, sits at the
  // grid's centre, which is where the eye puts a triangle's middle.
  function playGlyph() {
    return glyph("polygon", { points: "7,3 22,12 7,21" });
  }

  function recordGlyph() {
    return glyph("circle", { cx: 12, cy: 12, r: 8 });
  }

  function stopGlyph() {
    return glyph("rect", { x: 5, y: 5, width: 14, height: 14, rx: 2 });
  }

  // glyph draws a filled icon from one SVG shape on a 24 x 24 grid.
  function glyph(shape, attrs) {
    var svg = svgIcon("gmark-glyph", shape, attrs);
    svg.setAttribute("fill", "currentColor");
    return svg;
  }

  // svgIcon makes an SVG on a 24 x 24 grid holding one shape, hidden from
  // assistive technology because its button carries the name.
  function svgIcon(className, shape, attrs) {
    var ns = "http://www.w3.org/2000/svg";
    var svg = document.createElementNS(ns, "svg");
    svg.setAttribute("class", className);
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("aria-hidden", "true");
    svg.setAttribute("focusable", "false");
    var el = document.createElementNS(ns, shape);
    Object.keys(attrs).forEach(function (name) {
      el.setAttribute(name, attrs[name]);
    });
    svg.appendChild(el);
    return svg;
  }

  function setLabel(el, text) {
    el.setAttribute("aria-label", text);
    el.title = text;
  }

  function updateMenuButtons() {
    if (!ui.bin || !ui.panel.contains(ui.bin)) return;
    var recording = state === "menu-recording";
    setLabel(ui.menuRecord, recording ? "gmark: stop recording" : "gmark: record a voice note");
    if (ui.menuRecord.getAttribute("data-state") !== String(recording)) {
      ui.menuRecord.setAttribute("data-state", String(recording));
      ui.menuRecord.replaceChildren(recording ? stopGlyph() : recordGlyph());
    }
    ui.bin.classList.toggle("gmark-sure", menu.sure);
    if (!ui.bin.firstChild) ui.bin.appendChild(binIcon());
    setLabel(ui.bin, "gmark: delete " + menu.id);
    // The notice below the header shows the delete question, or what the
    // menu is busy with. It is only changed when it differs, so a tap on
    // the question is never cut short by a redraw.
    var notice = menu.sure ? "sure" : NOTICES[state] || "";
    if (ui.notice.getAttribute("data-shows") !== notice) {
      ui.notice.setAttribute("data-shows", notice);
      if (notice === "sure") ui.notice.replaceChildren(ui.confirm);
      else ui.notice.textContent = notice;
    }
    // aria-pressed is "true" while the preview is switched off, as the
    // button's job is to hide it.
    ui.eyes.forEach(function (e) {
      var off = isPreviewOff(e.id, e.k);
      e.li.classList.toggle("gmark-off", off);
      if (e.el.getAttribute("aria-pressed") === String(off)) return;
      e.el.setAttribute("aria-pressed", String(off));
      e.el.replaceChildren(eyeIcon(off));
      setLabel(e.el, (off ? "gmark: show preview " : "gmark: hide preview ") + e.k + " of " + e.id);
    });
    ui.plays.forEach(function (p) {
      var on = !!playing && playing.k === p.k;
      var mode = !on ? "idle" : playing.source ? "playing" : "loading";
      // The leading space keeps the row's text readable; it is not drawn at
      // the start of the flex item, where the row's gap spaces it.
      p.loading.textContent = mode === "loading" ? " loading\u2026" : "";
      if (p.el.getAttribute("data-state") === mode) return;
      p.el.setAttribute("data-state", mode);
      p.el.replaceChildren(on ? stopGlyph() : playGlyph());
      setLabel(p.el, (on ? "gmark: stop voice note " : "gmark: play voice note ") + p.k);
    });
  }

  function onCloseMenu() {
    if (state === "menu") setState("idle");
  }

  function onMenuRecord() {
    if (state === "menu-recording") {
      stopRecording();
      return;
    }
    if (state !== "menu") return;
    stopPlaying();
    startRecording("menu-recording");
  }

  // uploadVoice sends a voice note recorded in the menu. A 5xx, timeout, or
  // network error may have saved it after all, so it is not reported as a
  // failure, and the marks are reloaded to show what the server has.
  function uploadVoice(voice) {
    var seq = ++menuSeq;
    var sent = token;
    var id = menu.id;
    menu.sending = true;
    request("POST", "/marks/" + id + "/voice", sent, voice, UPLOAD_TIMEOUT).then(
      function (res) {
        if (seq !== menuSeq) return;
        menu.sending = false;
        if (res.status === 401) menu401(sent, VOICE_NOT_SAVED);
        else if (res.status === 201 && res.data && res.data.id === id) {
          ignorePendingLoads();
          var d = drawnMark(id);
          if (d) d.mark = res.data;
          setState("menu");
          renderMenu();
        } else if (res.status === 404) removeMark(id);
        else if (res.status >= 400 && res.status < 500) {
          setState("menu");
          showMessage(VOICE_NOT_SAVED, 4000);
        } else menuUnconfirmed(VOICE_NOT_CONFIRMED);
      },
      function () {
        if (seq !== menuSeq) return;
        menu.sending = false;
        menuUnconfirmed(VOICE_NOT_CONFIRMED);
      }
    );
  }

  // The bin needs a second tap, on the bin or on the "Delete M-7?" question
  // below the header. Any other tap, in the menu or on the page, takes the
  // first one back.
  function onBin() {
    if (state !== "menu") return;
    if (!menu.sure) {
      menu.sure = true;
      window.addEventListener("pointerdown", onAnyDown, true);
      updateMenuButtons();
      return;
    }
    menu.sure = false;
    window.removeEventListener("pointerdown", onAnyDown, true);
    deleteMark();
  }

  function onAnyDown(e) {
    var path = e.composedPath();
    if (!menu || path.indexOf(ui.bin) !== -1 || path.indexOf(ui.confirm) !== -1) return;
    menu.sure = false;
    window.removeEventListener("pointerdown", onAnyDown, true);
    updateMenuButtons();
  }

  // deleteMark deletes the menu's mark, with its voice notes and previews.
  // A 5xx, timeout, or network error may have deleted it after all, so the
  // marks are reloaded to show what the server has.
  function deleteMark() {
    var seq = ++menuSeq;
    var sent = token;
    var id = menu.id;
    setState("deleting");
    request("DELETE", "/marks/" + id, sent, null).then(
      function (res) {
        if (seq !== menuSeq) return;
        if (res.status === 204 || res.status === 404) removeMark(id);
        else if (res.status === 401) menu401(sent, NOT_DELETED);
        else if (res.status >= 400 && res.status < 500) {
          setState("menu");
          showMessage(NOT_DELETED, 4000);
        } else menuUnconfirmed(DELETE_NOT_CONFIRMED);
      },
      function () {
        if (seq === menuSeq) menuUnconfirmed(DELETE_NOT_CONFIRMED);
      }
    );
  }

  // menu401 handles a 401 for an upload or delete as reject401 does. When
  // the overlay stays on, the menu stays open and says the change was not
  // made.
  function menu401(sent, message) {
    reject401(sent);
    if (!menu) return;
    setState("menu");
    showMessage(message, 4000);
  }

  function menuUnconfirmed(message) {
    setState("menu");
    showMessage(message, 6000);
    loadMarks();
  }

  // onPlay plays voice note k, or stops it if it is playing. The audio is
  // fetched with the token header, decoded, and played with Web Audio, so no
  // media element or blob: URL is needed and a page's media-src does not
  // apply. The AudioContext is made or resumed inside the tap, before the
  // download, so the tap still counts when a slow download finishes.
  function onPlay(k) {
    if (state !== "menu") return;
    var again = !!playing && playing.k === k;
    stopPlaying();
    if (again) return;
    var p = { k: k, source: null };
    var sent = token;
    playing = p;
    updateMenuButtons();
    var ctx;
    try {
      ctx = audioContext();
    } catch (e) {
      playFailed(p);
      return;
    }
    if (ctx.state === "suspended") {
      ctx.resume().catch(function () {
        playFailed(p);
      });
    }
    request("GET", "/marks/" + menu.id + "/voice/" + k, sent, null, UPLOAD_TIMEOUT, true)
      .then(function (res) {
        if (playing !== p) return;
        if (res.status === 401) {
          stopPlaying();
          reject401(sent);
          return;
        }
        if (res.status !== 200) {
          playFailed(p);
          return;
        }
        return ctx.decodeAudioData(res.data).then(function (audio) {
          if (playing !== p) return;
          var source = ctx.createBufferSource();
          source.buffer = audio;
          source.connect(ctx.destination);
          source.onended = function () {
            if (playing === p) stopPlaying();
          };
          source.start();
          p.source = source;
          if (menu && ui) updateMenuButtons();
        });
      })
      .catch(function () {
        playFailed(p);
      });
  }

  function audioContext() {
    if (!audioCtx) {
      var AC = window.AudioContext || window.webkitAudioContext;
      audioCtx = new AC();
    }
    return audioCtx;
  }

  function playFailed(p) {
    if (playing !== p) return;
    stopPlaying();
    showMessage(CANNOT_PLAY, 4000);
  }

  function stopPlaying() {
    var p = playing;
    playing = null;
    if (!p) return;
    if (p.source) {
      p.source.onended = null;
      p.source.stop();
      p.source.disconnect();
    }
    if (menu && ui) updateMenuButtons();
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
  // or above the corner button when no point is given. With the menu open,
  // it sits just below the menu's header and notice, over the top of the
  // list, so it is seen however far the list is scrolled.
  function showMessage(text, ms, x, y) {
    var m = ui.msg;
    var s = m.style;
    m.textContent = text;
    if (x === undefined && menu && ui.panel.contains(ui.menuBody)) {
      s.left = "auto";
      s.right = "30px";
      s.top = Math.round(ui.menuBody.getBoundingClientRect().top + 8) + "px";
      s.bottom = "auto";
    } else if (x === undefined) {
      s.left = "auto";
      s.right = "16px";
      s.top = "auto";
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

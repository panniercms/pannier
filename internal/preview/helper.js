// Pannier's live preview helper, protocol v1 (ADR 0032, docs/preview.md).
// A site includes it on its preview routes. It does nothing unless the page
// runs in a frame whose parent is the configured admin.
var VERSION = "1.2.0";

function connect(options) {
  options = options || {};
  var admin = origin(options.admin);
  var mode = options.mode === "client" ? "client" : "server";
  var updates = [], refreshes = [], inits = [], marks = null;
  var self = {
    active: false,
    collection: "",
    id: "",
    onUpdate: function (fn) { updates.push(fn); return self; },
    onRefresh: function (fn) { refreshes.push(fn); return self; },
    onInit: function (fn) { inits.push(fn); return self; },
    attr: function () { return ""; },
    close: function () { window.removeEventListener("message", receive); if (marks) marks.stop(); self.active = false; },
  };
  if (!admin || window.parent === window) {
    return self;
  }
  self.active = true;

  function post(type, data) {
    var m = { pannier: "preview", v: 1, type: type };
    for (var k in data) m[k] = data[k];
    window.parent.postMessage(m, admin);
  }

  function receive(e) {
    var m = e.data;
    if (e.source !== window.parent || e.origin !== admin || !m || m.pannier !== "preview" || m.v !== 1) {
      return;
    }
    if (m.type === "init") {
      self.collection = m.collection || "";
      self.id = m.id || "";
      call(inits, m);
    } else if (m.type === "update" && mode === "client") {
      call(updates, m.record);
    } else if (m.type === "changed") {
      if (refreshes.length) {
        call(refreshes);
      } else {
        try { sessionStorage.setItem(scrollKey, String(window.scrollY)); } catch (x) {}
        window.location.reload();
      }
    } else if (m.type === "expired") {
      notice(m.message || "This preview has expired. Open it again from the admin.");
    } else if (m.type === "edit-mode") {
      marks.set(m);
    } else if (m.type === "highlight") {
      marks.highlight(typeof m.path === "string" ? m.path : "", !!m.scroll);
    }
  }

  marks = overlays(self, post);
  self.attr = function (record) {
    return attr.apply(null, [self.collection].concat([].slice.call(arguments)));
  };
  window.addEventListener("message", receive);
  restoreScroll();
  // marks says the helper does click-to-edit (1.1.0 on), and how many
  // marked elements the page has so far, so the admin can say why nothing
  // is outlined rather than seem not to work.
  post("ready", {
    version: VERSION, mode: mode,
    expand: options.expand || [], fields: options.fields || [],
    locale: options.locale || "", path: location.pathname + location.search,
    marks: document.querySelectorAll("[" + ATTR + "]").length,
  });
  // A page loaded inside the preview tells the admin where it is.
  post("navigated", { path: location.pathname + location.search });
  return self;
}

var scrollKey = "pannier-preview-scroll";

function restoreScroll() {
  try {
    var y = sessionStorage.getItem(scrollKey);
    if (y !== null) {
      sessionStorage.removeItem(scrollKey);
      var go = function () { window.scrollTo(0, Number(y) || 0); };
      if (document.readyState === "complete") go(); else window.addEventListener("load", go, { once: true });
    }
  } catch (x) {}
}

function call(list, arg) {
  for (var i = 0; i < list.length; i++) {
    try { list[i](arg); } catch (x) { setTimeout(function () { throw x; }); }
  }
}

function origin(url) {
  try { return new URL(url, location.href).origin; } catch (x) { return ""; }
}

// NONCE is the nonce of the script tag that loaded the helper, or of the
// page's first script with one: a site with a strict Content-Security-Policy
// allows only style elements with it.
var NONCE = (function () {
  var s = document.currentScript || document.querySelector("script[nonce]");
  return (s && s.nonce) || "";
})();

// shadowStyle styles a shadow root with a constructed style sheet, which a
// site's Content-Security-Policy does not govern, so the helper's outlines
// and notices look the same on a site with a strict policy; a browser
// without them gets a style element with the nonce.
function shadowStyle(root, css) {
  try {
    var sheet = new CSSStyleSheet();
    sheet.replaceSync(css);
    root.adoptedStyleSheets = [sheet];
    return;
  } catch (x) { /* an older browser */ }
  var style = document.createElement("style");
  if (NONCE) style.nonce = NONCE;
  style.textContent = css;
  root.insertBefore(style, root.firstChild);
}

// notice shows a quiet line at the bottom of the page, in a shadow root so
// the site's styles leave it alone.
function notice(text) {
  var host = document.createElement("pannier-preview-notice");
  var root = host.attachShadow({ mode: "open" });
  var p = document.createElement("p");
  p.setAttribute("role", "status");
  p.textContent = text;
  shadowStyle(root, ":host{all:initial;position:fixed;left:16px;right:16px;bottom:16px;z-index:2147483647;display:flex;justify-content:center}" +
    "p{margin:0;padding:10px 14px;border-radius:12px;background:oklch(0.23 0 0);color:oklch(0.96 0 0);font:500 13px/1.4 ui-sans-serif,system-ui,sans-serif;box-shadow:0 8px 24px oklch(0 0 0 / 0.35)}");
  root.appendChild(p);
  (document.body || document.documentElement).appendChild(host);
}

// --- Click-to-edit (ADR 0032, phase 2) -----------------------------------

var ATTR = "data-pannier";

// attr returns the value of a data-pannier attribute: the field at path in
// a record of collection, "collection:id#path". record is the record, or
// its ID; an item of a group or blocks field is named by its _key.
//
//   <h2 data-pannier={attr("pages", page, "sections", item._key, "heading")}>
function attr(collection, record) {
  var id = record && typeof record === "object" ? record.id : record;
  var path = [].slice.call(arguments, 2).join(".");
  return collection && id && path ? collection + ":" + id + "#" + path : "";
}

// parse splits a mark into its document ("collection:id") and path.
function parse(value) {
  var i = (value || "").indexOf("#");
  return i > 0 ? { doc: value.slice(0, i), path: value.slice(i + 1) } : null;
}

// overlays draws, in a layer of its own, an outline over the marked
// element under the pointer or the keyboard while edit mode is on (from
// the admin, or while Alt is held), and the highlight the admin asks for
// when a field is focused in the form. A click or Enter on a marked
// element sends "focus" instead of what the site would do. Outside edit
// mode the site's own clicks and keys are left alone.
function overlays(self, post) {
  var on = false, alt = false, labels = {}, other = "", hint = "";
  var hover = null, focused = null, lit = null, litPath = "";
  var host, root, box, tag, glow, live, frame = 0, tabbed = [];

  function layer() {
    if (host) return;
    host = document.createElement("pannier-preview-overlay");
    root = host.attachShadow({ mode: "open" });
    shadowStyle(root, ":host{all:initial;position:fixed;inset:0;pointer-events:none;z-index:2147483646}" +
      "div{position:fixed;display:none;box-sizing:border-box;border-radius:4px}" +
      ".box{border:2px solid oklch(0.2 0 0);box-shadow:0 0 0 2px oklch(0.98 0 0),inset 0 0 0 1px oklch(0.98 0 0)}" +
      ".glow{border:2px solid oklch(0.82 0.13 80);background:oklch(0.82 0.13 80 / 0.12);box-shadow:0 0 0 2px oklch(0.2 0 0)}" +
      "span{position:fixed;display:none;max-width:60vw;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;padding:3px 8px;border-radius:6px;background:oklch(0.23 0 0);color:oklch(0.96 0 0);font:500 12px/1.3 ui-sans-serif,system-ui,sans-serif;box-shadow:0 2px 8px oklch(0 0 0 / 0.3)}" +
      "p{position:absolute;width:1px;height:1px;margin:-1px;overflow:hidden;clip:rect(0 0 0 0)}" +
      "@media (forced-colors:active){.box,.glow{border-color:Highlight;forced-color-adjust:none}span{border:1px solid CanvasText}}" +
      "@media print{:host{display:none}}");
    box = document.createElement("div"); box.className = "box";
    glow = document.createElement("div"); glow.className = "glow";
    tag = document.createElement("span");
    live = document.createElement("p"); live.setAttribute("aria-live", "polite");
    root.appendChild(glow); root.appendChild(box); root.appendChild(tag); root.appendChild(live);
    (document.body || document.documentElement).appendChild(host);
  }

  function editing() { return on || alt; }
  function markOf(el) {
    while (el && el.nodeType !== 1) el = el.parentNode;
    return el && el.closest ? el.closest("[" + ATTR + "]") : null;
  }
  function own(m) { return m && m.doc === self.collection + ":" + self.id; }
  function label(el) {
    var m = parse(el.getAttribute(ATTR));
    if (!m) return "";
    return own(m) ? labels[m.path] || m.path : other || m.path;
  }

  // place puts an outline over el, or hides it.
  function place(div, el) {
    if (!el || !el.isConnected) { div.style.display = "none"; return null; }
    var r = el.getBoundingClientRect();
    if (!r.width && !r.height) { div.style.display = "none"; return null; }
    div.style.display = "block";
    div.style.left = r.left - 2 + "px"; div.style.top = r.top - 2 + "px";
    div.style.width = r.width + 4 + "px"; div.style.height = r.height + 4 + "px";
    return r;
  }
  function draw() {
    frame = 0;
    if (!host) {
      if (!editing() && !litPath) return;
      layer();
    }
    if (lit && !lit.isConnected) lit = find(litPath);
    place(glow, lit);
    var el = editing() ? focused || hover : null;
    var r = place(box, el);
    if (!r) { tag.style.display = "none"; return; }
    tag.textContent = label(el);
    tag.style.display = "block";
    var top = r.top - 24 < 0 ? Math.min(r.bottom + 4, innerHeight - 22) : r.top - 24;
    tag.style.left = Math.max(0, r.left - 2) + "px"; tag.style.top = top + "px";
  }
  function redraw() { if (!frame) frame = requestAnimationFrame(draw); }

  // Marked elements take focus in edit mode, so the keyboard reaches them;
  // the ones the site made focusable already keep their own tabindex.
  function tabbable() {
    var all = document.querySelectorAll("[" + ATTR + "]");
    for (var i = 0; i < all.length; i++) {
      var el = all[i];
      if (el.tabIndex < 0 && !el.hasAttribute("tabindex")) {
        el.setAttribute("tabindex", "0");
        tabbed.push(el);
      }
    }
  }
  function untab() {
    for (var i = 0; i < tabbed.length; i++) tabbed[i].removeAttribute("tabindex");
    tabbed = [];
  }

  function send(el) {
    var m = parse(el.getAttribute(ATTR));
    if (!m) return;
    var c = m.doc.indexOf(":");
    post("focus", { collection: m.doc.slice(0, c), id: m.doc.slice(c + 1), path: m.path });
  }

  // While editing, a press on a marked element is the editor's, not the
  // site's: no link followed, no form sent, no menu opened.
  function press(e) {
    if (!editing()) return;
    var el = markOf(e.target);
    if (!el) return;
    e.preventDefault();
    e.stopImmediatePropagation();
    if (e.type === "click") send(el);
  }
  function key(e) {
    if (e.key === "Alt") { if (!alt) { alt = true; redraw(); } return; }
    // From 1.2.0: Escape pressed in the page, for the admin's Focus, which
    // cannot hear keys while the frame has them.
    if (e.key === "Escape") post("escape", {});
    if (!editing()) return;
    if (e.key === "Escape" && on) {
      set({ on: false });
      post("edit-mode", { on: false });
      return;
    }
    if (e.key !== "Enter" && e.key !== " ") return;
    var el = markOf(document.activeElement);
    if (!el) return;
    e.preventDefault();
    e.stopImmediatePropagation();
    send(el);
  }
  function keyup(e) { if (e.key === "Alt" && alt) { alt = false; redraw(); } }
  function blur(e) { if (e.target === window && alt) { alt = false; redraw(); } }
  function over(e) { var el = markOf(e.target); if (el !== hover) { hover = el; if (editing()) redraw(); } }
  function out(e) { if (!e.relatedTarget) { hover = null; redraw(); } }
  function focusout(e) { if (!e.relatedTarget || !markOf(e.relatedTarget)) { focused = null; redraw(); } }
  function focusin(e) {
    focused = editing() ? markOf(e.target) : null;
    if (focused && on) live.textContent = label(focused) + (hint ? ". " + hint : "");
    redraw();
  }

  var watch = new MutationObserver(function () {
    if (on) tabbable();
    redraw();
  });
  var sizes = typeof ResizeObserver === "function" ? new ResizeObserver(redraw) : null;

  var listeners = [
    ["click", press], ["auxclick", press], ["dblclick", press], ["mousedown", press], ["pointerdown", press], ["submit", press],
    ["keydown", key], ["keyup", keyup], ["pointerover", over], ["pointerout", out], ["focusin", focusin], ["focusout", focusout],
    ["scroll", redraw], ["resize", redraw], ["blur", blur],
  ];
  for (var i = 0; i < listeners.length; i++) window.addEventListener(listeners[i][0], listeners[i][1], { capture: true, passive: listeners[i][0] === "scroll" });
  // Lazy content, images that load late, a layout that moves: follow it.
  function observe() {
    if (!document.body) return;
    watch.observe(document.body, { childList: true, subtree: true, attributes: true, attributeFilter: [ATTR, "class", "style", "open", "hidden"] });
    if (sizes) sizes.observe(document.body);
  }
  if (document.body) observe(); else document.addEventListener("DOMContentLoaded", observe, { once: true });
  window.addEventListener("load", redraw);

  function set(m) {
    if (m.labels && typeof m.labels === "object") labels = m.labels;
    if (typeof m.other === "string") other = m.other;
    if (typeof m.hint === "string") hint = m.hint;
    var was = on;
    on = !!m.on;
    if (on === was) { redraw(); return; }
    layer();
    if (on) {
      tabbable();
    } else {
      untab();
      focused = null;
    }
    redraw();
  }

  // find returns the element that shows path in the previewed record, or
  // failing that the nearest marked element around it (the block a
  // sub-field is in, the field a group is in).
  function find(path) {
    if (!path) return null;
    var parts = path.split("."), doc = self.collection + ":" + self.id;
    while (parts.length) {
      var all = document.querySelectorAll("[" + ATTR + "]"), want = doc + "#" + parts.join(".");
      for (var i = 0; i < all.length; i++) if (all[i].getAttribute(ATTR) === want) return all[i];
      parts.pop();
    }
    return null;
  }

  function highlight(path, scroll) {
    litPath = path;
    lit = find(path);
    layer();
    if (lit && scroll) {
      var r = lit.getBoundingClientRect();
      if (r.bottom < 0 || r.top > innerHeight) {
        var still = window.matchMedia && matchMedia("(prefers-reduced-motion: reduce)").matches;
        lit.scrollIntoView({ block: "center", behavior: still ? "auto" : "smooth" });
      }
    }
    redraw();
  }

  return {
    set: set,
    highlight: highlight,
    stop: function () {
      for (var i = 0; i < listeners.length; i++) window.removeEventListener(listeners[i][0], listeners[i][1], { capture: true });
      watch.disconnect();
      if (sizes) sizes.disconnect();
      untab();
      if (host) host.remove();
    },
  };
}

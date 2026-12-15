// site-viewer.js owns the address of a multi-page site in the Trove viewer.
//
// A site page's location is its file path inside the site plus the query
// string it was opened with, such as "index.html?path=/story/button--primary".
// Single-page apps (Storybook, docs sites, dashboards) choose what to show
// from the query string and change it without reloading, so the location,
// not just the file, is what a reader is looking at. The viewer mirrors the
// framed page's location and #fragment into its own URL as ?page=<location>
// so any view can be linked, reloaded and shared, and reports location
// changes to comments.js as trove:resource-change events.
(() => {
  "use strict";

  const body = document.body;
  const frame = document.getElementById("site-frame");
  const openLink = document.getElementById("open-link");
  if (!body || !frame) return;

  const slug = body.dataset.troveSlug || "";
  const base = body.dataset.troveBaseUrl || window.location.origin;
  const prefix = "/" + encodeURIComponent(slug) + "/";
  const entryPage = "index.html";
  let reported = null;
  // Keyed by document: a frame's contentWindow is the same object across
  // navigations, but each loaded document needs its own listeners.
  const watched = new WeakSet();

  function splitLocation(location) {
    const index = location.indexOf("?");
    return index < 0 ? {path: location, query: ""} : {path: location.slice(0, index), query: location.slice(index + 1)};
  }

  // cleanLocation normalizes a requested location, or returns "" when it is
  // not a page inside this site.
  function cleanLocation(value) {
    const raw = String(value || "").trim().replace(/^\/+/, "");
    if (/[\u0000-\u001f\u007f#\\]/.test(raw)) return "";
    const parts = splitLocation(raw);
    let path = parts.path || entryPage;
    if (path.endsWith("/")) path += entryPage;
    const segments = path.split("/");
    if (segments.some(segment => segment === "" || segment === "." || segment === "..")) return "";
    return parts.query ? path + "?" + parts.query : path;
  }

  // frameURL is the site-relative URL that loads location, with an optional
  // #fragment. Path segments are encoded; the query string already is.
  function frameURL(location, hash) {
    const parts = splitLocation(location);
    return prefix + parts.path.split("/").map(encodeURIComponent).join("/") +
      (parts.query ? "?" + parts.query : "") + (hash || "");
  }

  // locationOf reads the location a window shows, or null when it has left
  // the site (another artifact, another origin) and must not be mirrored.
  function locationOf(win) {
    const current = win.location;
    if (current.origin !== window.location.origin || !current.pathname.startsWith(prefix)) return null;
    let path;
    try {
      path = current.pathname.slice(prefix.length).split("/").map(decodeURIComponent).join("/");
    } catch (_error) {
      return null;
    }
    if (!path || path.endsWith("/")) path += entryPage;
    const query = current.search.replace(/^\?/, "");
    return query ? path + "?" + query : path;
  }

  // pageParam writes a location as a ?page= value, keeping the characters
  // that are safe in a query value readable. notify.pageParam writes
  // equivalent values for comment notifications.
  function pageParam(location) {
    return encodeURIComponent(location).replace(/%(2F|3F|3D|3A|40|2C|3B|24)/gi, match => decodeURIComponent(match));
  }

  function viewerURL(location, hash) {
    const others = new URLSearchParams(window.location.search);
    others.delete("page");
    const rest = others.toString();
    const query = [];
    if (location !== entryPage) query.push("page=" + pageParam(location));
    if (rest) query.push(rest);
    return window.location.pathname + (query.length ? "?" + query.join("&") : "") + (hash || "");
  }

  // sync mirrors the framed page into the viewer URL and the Open link, and
  // tells comments.js when the location (not just the #fragment) changed or,
  // with loaded, when a new document loaded.
  function sync(loaded) {
    let location;
    let hash;
    try {
      location = locationOf(frame.contentWindow);
      hash = frame.contentWindow.location.hash;
    } catch (_error) {
      return; // The page navigated cross-origin.
    }
    if (location === null) return;
    const next = viewerURL(location, hash);
    if (next !== window.location.pathname + window.location.search + window.location.hash) {
      history.replaceState(history.state, "", next);
    }
    if (openLink) openLink.href = base + frameURL(location, hash);
    if (location === reported && loaded !== true) return;
    reported = location;
    body.dataset.troveResource = location;
    window.dispatchEvent(new CustomEvent("trove:resource-change", {detail: {resource: location}}));
  }

  // watch follows navigation inside a framed document that does not reload
  // it: single-page app routing (pushState/replaceState), back/forward
  // between those entries, and #fragment changes. Each loaded document is
  // watched once.
  function watch(win) {
    try {
      const doc = win.document;
      if (!doc || watched.has(doc)) return;
      watched.add(doc);
      const navigation = win.navigation;
      if (navigation && typeof navigation.addEventListener === "function") {
        navigation.addEventListener("currententrychange", sync);
      } else {
        ["pushState", "replaceState"].forEach(name => {
          const original = win.history[name];
          if (typeof original !== "function") return;
          win.history[name] = function() {
            const result = original.apply(this, arguments);
            sync();
            return result;
          };
        });
        win.addEventListener("popstate", sync);
      }
      win.addEventListener("hashchange", sync);
    } catch (_error) {
      // Cross-origin documents cannot be watched; the next load re-checks.
    }
  }

  // navigate opens location in the frame. comments.js uses it to show a
  // thread that is on another page.
  function navigate(location, hash) {
    const cleaned = cleanLocation(location) || entryPage;
    frame.src = frameURL(cleaned, hash ? "#" + String(hash).replace(/^#/, "") : "");
  }

  window.TroveSiteViewer = {navigate: navigate, location: () => reported};

  frame.addEventListener("load", () => {
    try {
      watch(frame.contentWindow);
    } catch (_error) {}
    sync(true);
  });

  const requested = cleanLocation(new URLSearchParams(window.location.search).get("page")) || entryPage;
  frame.src = frameURL(requested, window.location.hash);
})();

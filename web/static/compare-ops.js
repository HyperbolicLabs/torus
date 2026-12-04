// Picking a collective on /compare swaps only the part of the page that
// depends on it (#cmp-op), so the reader keeps their place. The URL still
// changes, so the view can be shared and Back works. Without this script
// the links reload the page, landing at #cmp-op.
(function () {
  var box = document.querySelector("[data-cmp-op]");
  if (!box || !window.fetch || !window.DOMParser) return;
  // Back and Forward swap the section in place too, so the browser must not
  // also jump to where it remembers being.
  if ("scrollRestoration" in history) history.scrollRestoration = "manual";

  function load(href, push) {
    box.setAttribute("aria-busy", "true");
    return fetch(href, { credentials: "same-origin" })
      .then(function (r) {
        if (!r.ok) throw new Error(r.status);
        return r.text();
      })
      .then(function (html) {
        var next = new DOMParser().parseFromString(html, "text/html").querySelector("[data-cmp-op]");
        if (!next) throw new Error("no section");
        box.replaceChildren.apply(box, Array.prototype.slice.call(next.childNodes).map(function (n) {
          return document.importNode(n, true);
        }));
        if (push) history.pushState({ cmpOp: true }, "", href);
        box.removeAttribute("aria-busy");
        var current = box.querySelector('.cmp-ops [aria-current="page"]');
        if (current) current.focus({ preventScroll: true });
        // charts.js binds the new charts' hover; local-time.js its dates.
        document.dispatchEvent(new Event("torus:rendered"));
      })
      .catch(function () { location.href = href; }); // fall back to a reload
  }

  box.addEventListener("click", function (e) {
    var a = e.target.closest(".cmp-ops a");
    if (!a || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return;
    e.preventDefault();
    if (a.getAttribute("aria-current") === "page") return;
    load(a.href, true);
  });
  // Back and Forward between collectives swap the section the same way.
  window.addEventListener("popstate", function () { load(location.href, false); });
})();

// Progressive enhancement: reveal Copy buttons and copy their target's text.
document.querySelectorAll("button[data-copy]").forEach(function (b) {
  var src = document.querySelector(b.dataset.copy);
  if (!src || !navigator.clipboard) return;
  b.hidden = false;
  b.addEventListener("click", function () {
    navigator.clipboard.writeText(src.textContent.trim()).then(function () {
      b.textContent = "Copied";
      setTimeout(function () { b.textContent = "Copy"; }, 1500);
    });
  });
});

// Back links return through history when the visitor came from this site's
// list, so the filter and scroll position survive. Otherwise the href works.
document.querySelectorAll("a[data-back]").forEach(function (a) {
  a.addEventListener("click", function (e) {
    var ref;
    try { ref = new URL(document.referrer); } catch (_) { return; }
    if (ref.origin === location.origin && ref.pathname === "/" && history.length > 1) {
      e.preventDefault();
      history.back();
    }
  });
});

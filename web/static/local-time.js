// Progressive enhancement: show <time datetime="...Z"> in the reader's own
// time zone and locale. Times are stored as absolute instants and pages
// are rendered in UTC (they are cached and shared, so the server can't
// know the reader's zone); without JavaScript they stay UTC. The tooltip
// keeps the exact time in UTC.
//   data-format="short": Dec 3, 5:00 PM        (lists; the year only
//                        outside this one: Dec 3, 2025, 5:00 PM)
//   data-format="time":  Dec 3, 2026, 5:00 PM PST
(function () {
  if (!window.Intl) return;
  var thisYear = new Date().getFullYear();
  function fmt(d, opts) { return new Intl.DateTimeFormat(undefined, opts).format(d); }
  function utc(d) { return d.toISOString().slice(0, 16).replace("T", " ") + " UTC"; }
  function localize() {
    document.querySelectorAll("time[datetime][data-format]").forEach(function (t) {
      if (t.dataset.localized) return;
      var d = new Date(t.getAttribute("datetime"));
      if (isNaN(d)) return;
      if (t.dataset.format === "short") {
        var o = { month: "short", day: "numeric", hour: "numeric", minute: "2-digit" };
        if (d.getFullYear() !== thisYear) o.year = "numeric";
        t.textContent = fmt(d, o);
        t.title = fmt(d, { timeZoneName: "short", year: "numeric", month: "short", day: "numeric", hour: "numeric", minute: "2-digit" }) + " · " + utc(d);
      } else {
        t.textContent = fmt(d, { year: "numeric", month: "short", day: "numeric", hour: "numeric", minute: "2-digit", timeZoneName: "short" });
        t.title = utc(d);
      }
      t.dataset.localized = "1";
    });
  }
  localize();
  // The shared-result view (view.js) draws after load.
  document.addEventListener("torus:rendered", localize);
})();

// Progressive enhancement: show <time datetime="...Z"> in the reader's own
// time zone and locale. Times are stored as absolute instants and pages
// are rendered in UTC (they are cached and shared, so the server can't
// know the reader's zone); without JavaScript they stay UTC. The tooltip
// keeps the exact time in UTC.
//   data-format="date": Dec 3          (Dec 3, 2025 outside this year)
//   data-format="time": Dec 3, 2026, 5:00 PM PST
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
      if (t.dataset.format === "date") {
        var o = { month: "short", day: "numeric" };
        if (d.getFullYear() !== thisYear) o.year = "numeric";
        t.textContent = fmt(d, o);
        t.title = fmt(d, { dateStyle: "medium", timeStyle: "short" }) + " · " + utc(d);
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

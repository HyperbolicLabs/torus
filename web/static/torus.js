// Live torus hero: a wireframe torus with GPUs on a 4 x 8 grid of its
// surface running a 2D-torus all_reduce. Reduce-scatter around the rings
// (parallels), all_reduce along the columns (meridians), then all-gather
// around the rings again. Canvas 2D with a hand-rolled projection, no deps.
// Without JS (or canvas) the static SVG in the template stays visible.
(function () {
  "use strict";

  var host = document.querySelector("[data-torus]");
  var canvas = host && host.querySelector("canvas");
  var ctx = canvas && canvas.getContext && canvas.getContext("2d");
  if (!ctx) return;

  var TAU = Math.PI * 2;
  var R = 1, r = 0.36, D = 5.2;          // ring radius, tube radius, camera distance
  var NU = 96, NV = 36;                  // surface samples
  var PAR = 3, MER = 4;                  // a parallel every 3 v-rows, a meridian every 4 u-cols
  var GU = 8, GV = 4;                    // GPU grid: 8 per ring, 4 rings
  var SU = NU / GU, SV = NV / GV;        // sample stride between GPUs
  var BINS = 12;
  var HOP = 0.8, MOVE = 0.62, REST = 2.2;

  // Hop schedule, one axis per hop: 0 = around the rings (u), 1 = along the columns (v).
  // Rings reduce-scatter (GU-1 hops), columns all_reduce (2(GV-1) hops: reduce-scatter
  // then all-gather), rings all-gather (GU-1 hops).
  var hops = [];
  var i, j;
  for (i = 0; i < GU - 1; i++) hops.push(0);
  for (i = 0; i < 2 * (GV - 1); i++) hops.push(1);
  for (i = 0; i < GU - 1; i++) hops.push(0);
  var CYCLE = hops.length * HOP + REST;

  // Unit-torus geometry, sampled once.
  var N = NU * NV;
  var cu = new Float64Array(NU), su = new Float64Array(NU);
  var cv = new Float64Array(NV), sv = new Float64Array(NV);
  for (i = 0; i < NU; i++) { cu[i] = Math.cos(TAU * i / NU); su[i] = Math.sin(TAU * i / NU); }
  for (j = 0; j < NV; j++) { cv[j] = Math.cos(TAU * j / NV); sv[j] = Math.sin(TAU * j / NV); }
  var sx = new Float32Array(N), sy = new Float32Array(N), sa = new Float32Array(N);

  // Segments: pairs of sample indices, plus whether each lies on a GPU ring / column.
  var segA = [], segB = [], segRing = [], segCol = [];
  for (j = 0; j < NV; j += PAR) for (i = 0; i < NU; i++) {
    segA.push(j * NU + i); segB.push(j * NU + (i + 1) % NU);
    segRing.push(j % SV === 0 ? 1 : 0); segCol.push(0);
  }
  for (i = 0; i < NU; i += MER) for (j = 0; j < NV; j++) {
    segA.push(j * NU + i); segB.push(((j + 1) % NV) * NU + i);
    segRing.push(0); segCol.push(i % SU === 0 ? 1 : 0);
  }
  var NS = segA.length;
  var binSeg = new Int32Array(NS), binCount = new Int32Array(BINS), binStart = new Int32Array(BINS + 1);
  var order = new Int32Array(NS), binFill = new Int32Array(BINS);

  var dpr = 1, W = 0, H = 0, scale = 1, cx = 0, cy = 0;
  var col = {};
  var view = { cs: 1, ss: 0, ca: 1, sa: 0, cr: 1, sr: 0 };

  function cssColor(s, fallback) {
    s = (s || "").trim();
    var m = /^#([0-9a-f]{6})$/i.exec(s);
    return m ? s : fallback;
  }
  function readColors() {
    var cs = getComputedStyle(document.documentElement);
    col.line = cssColor(cs.getPropertyValue("--accent"), "#5b25d4");
    col.pulse = cssColor(cs.getPropertyValue("--accent-fg"), "#a98bff");
    col.cyan = cssColor(cs.getPropertyValue("--cyan"), "#40ffdd");
    col.fg = cssColor(cs.getPropertyValue("--fg"), "#ffffff");
    col.light = matchMedia("(prefers-color-scheme: light)").matches;
  }

  function resize() {
    var rect = canvas.getBoundingClientRect();
    dpr = Math.min(window.devicePixelRatio || 1, 2.5);
    W = Math.max(1, Math.round(rect.width * dpr));
    H = Math.max(1, Math.round(rect.height * dpr));
    if (canvas.width !== W) canvas.width = W;
    if (canvas.height !== H) canvas.height = H;
    cx = W / 2; cy = H / 2;
    scale = Math.min(W * 0.45, H * 0.78) / ((R + r) * D / (D - 0.2));
  }

  // Rotation: spin about the torus axis, tilt toward the viewer, small roll.
  function setView(t) {
    var a = 1.2 + 0.07 * Math.sin(t * TAU / 47);
    var roll = -0.16 + 0.04 * Math.sin(t * TAU / 61);
    view.cs = Math.cos(t * TAU / 90); view.ss = Math.sin(t * TAU / 90);
    view.ca = Math.cos(a); view.sa = Math.sin(a);
    view.cr = Math.cos(roll); view.sr = Math.sin(roll);
  }

  // Project torus coordinates (cos/sin of u and v) to screen; returns alpha in out[2].
  var out = new Float64Array(3);
  function project(cU, sU, cV, sV) {
    var c = view.cs, s = view.ss;
    var ux = cU * c - sU * s, uy = sU * c + cU * s;     // spun direction in the ring plane
    var rr = R + r * cV;
    var px = rr * ux, py = rr * uy, pz = r * sV;
    var nx = cV * ux, ny = cV * uy, nz = sV;
    // tilt about x
    var y1 = py * view.ca - pz * view.sa, z1 = py * view.sa + pz * view.ca;
    var ny1 = ny * view.ca - nz * view.sa, nz1 = ny * view.sa + nz * view.ca;
    // roll about the view axis
    var x2 = px * view.cr - y1 * view.sr, y2 = px * view.sr + y1 * view.cr;
    var k = D / (D - z1);
    out[0] = cx + x2 * k * scale;
    out[1] = cy - y2 * k * scale;
    // depth cue and back-face dimming (normal toward the camera at (0,0,D))
    var facing = nx * -px + ny1 * -y1 + nz1 * (D - z1);
    var depth = (z1 + R + r) / (2 * (R + r));
    out[2] = (0.22 + 0.78 * depth) * (facing > 0 ? 1 : 0.34);
  }

  function projectAll() {
    for (var jj = 0; jj < NV; jj++) for (var ii = 0; ii < NU; ii++) {
      var n = jj * NU + ii;
      project(cu[ii], su[ii], cv[jj], sv[jj]);
      sx[n] = out[0]; sy[n] = out[1]; sa[n] = out[2];
    }
  }

  // Draw a set of segments bucketed by alpha: one stroke per bucket.
  function strokeBinned(color, gain, widthFront, pick) {
    binCount.fill(0);
    var s, b;
    for (s = 0; s < NS; s++) {
      if (pick && !pick(s)) { binSeg[s] = -1; continue; }
      b = Math.min(BINS - 1, ((sa[segA[s]] + sa[segB[s]]) * 0.5 * BINS) | 0);
      binSeg[s] = b; binCount[b]++;
    }
    binStart[0] = 0;
    for (b = 0; b < BINS; b++) binStart[b + 1] = binStart[b] + binCount[b];
    for (b = 0; b < BINS; b++) binFill[b] = binStart[b];
    for (s = 0; s < NS; s++) if (binSeg[s] >= 0) order[binFill[binSeg[s]]++] = s;
    ctx.strokeStyle = color;
    for (b = 0; b < BINS; b++) {
      if (!binCount[b]) continue;
      var a = (b + 0.5) / BINS;
      ctx.globalAlpha = Math.min(1, a * gain);
      ctx.lineWidth = dpr * widthFront * (0.65 + 0.35 * a);
      ctx.beginPath();
      for (var k = binStart[b]; k < binStart[b + 1]; k++) {
        s = order[k];
        if (k === binStart[b] || segB[order[k - 1]] !== segA[s]) ctx.moveTo(sx[segA[s]], sy[segA[s]]);
        ctx.lineTo(sx[segB[s]], sy[segB[s]]);
      }
      ctx.stroke();
    }
  }

  function smooth(x) { return x <= 0 ? 0 : x >= 1 ? 1 : x * x * (3 - 2 * x); }

  // Where the all_reduce is at time t within a cycle.
  function timeline(t) {
    var c = t % CYCLE;
    var h = Math.floor(c / HOP);
    var st = { hop: -1, p: 0, fade: 1, ring: 0, colm: 0, done: 0, frac: 0 };
    if (h < hops.length) {
      st.hop = h;
      st.p = smooth((c - h * HOP) / MOVE);
      st.fade = 1 - smooth((c - h * HOP - MOVE) / (HOP - MOVE));
      st.frac = (h + st.p) / hops.length;
    } else {
      st.done = (c - hops.length * HOP) / REST;
      st.frac = 1;
    }
    // Highlight the axis in use, cross-fading at phase changes.
    var rs = (GU - 1) * HOP, cs = rs + 2 * (GV - 1) * HOP, ag = cs + (GU - 1) * HOP;
    var f = 0.35;
    function win(a, b) { return smooth((c - a + f) / f) * smooth((b - c + f) / f); }
    st.ring = Math.max(win(0, rs), win(cs, ag));
    st.colm = win(rs, cs);
    if (c > CYCLE - f) st.ring = Math.max(st.ring, smooth((c - (CYCLE - f)) / f));
    return st;
  }

  // Packets and GPUs are batched into a few depth buckets so a frame is a few
  // dozen canvas calls rather than hundreds.
  var DB = 4, STEPS = 8, TAIL = 0.55, NP = GU * GV;
  var trail = new Float32Array(NP * (STEPS + 1) * 2), pdb = new Int8Array(NP);
  var hx = new Float32Array(NP), hy = new Float32Array(NP);
  var gx = new Float32Array(NP), gy = new Float32Array(NP), gdb = new Int8Array(NP);

  function depthBin(a) { return Math.min(DB - 1, (a * DB) | 0); }
  function binAlpha(b) { return (b + 0.5) / DB; }
  function dots(xs, ys, bins, b, rad, fill) {
    ctx.beginPath();
    for (var n = 0; n < NP; n++) if (bins[n] === b) {
      ctx.moveTo(xs[n] + rad, ys[n]);
      ctx.arc(xs[n], ys[n], rad, 0, TAU);
    }
    if (fill) ctx.fill(); else ctx.stroke();
  }

  function drawPackets(st) {
    if (st.hop < 0 || st.p <= 0 || st.fade <= 0) return;
    var hp = hops[st.hop], n = 0, k, b;
    for (var gu = 0; gu < GU; gu++) for (var gv = 0; gv < GV; gv++, n++) {
      for (k = 0; k <= STEPS; k++) {
        var q = Math.max(0, st.p - TAIL * (1 - k / STEPS));
        var u = TAU * (gu + (hp === 0 ? q : 0)) / GU;
        var v = TAU * (gv + (hp === 1 ? q : 0)) / GV;
        project(Math.cos(u), Math.sin(u), Math.cos(v), Math.sin(v));
        trail[(n * (STEPS + 1) + k) * 2] = out[0];
        trail[(n * (STEPS + 1) + k) * 2 + 1] = out[1];
      }
      pdb[n] = depthBin(out[2]);
      hx[n] = out[0]; hy[n] = out[1];
    }
    var color = hp === 1 ? col.cyan : col.pulse;
    ctx.strokeStyle = ctx.fillStyle = color;
    for (b = 0; b < DB; b++) {
      var a = Math.min(1, binAlpha(b) * 1.15) * st.fade;
      for (k = 1; k <= STEPS; k++) {
        var w = k / STEPS;
        ctx.globalAlpha = a * Math.pow(w, 1.5);
        ctx.lineWidth = dpr * (0.5 + 1.3 * w);
        ctx.beginPath();
        for (n = 0; n < NP; n++) if (pdb[n] === b) {
          var o = (n * (STEPS + 1) + k) * 2;
          ctx.moveTo(trail[o - 2], trail[o - 1]);
          ctx.lineTo(trail[o], trail[o + 1]);
        }
        ctx.stroke();
      }
      ctx.globalAlpha = a * 0.22;
      dots(hx, hy, pdb, b, dpr * 4.5, true);
      ctx.globalAlpha = a;
      dots(hx, hy, pdb, b, dpr * 1.6, true);
    }
  }

  function drawNodes(st) {
    var n = 0, b;
    for (var gu = 0; gu < GU; gu++) for (var gv = 0; gv < GV; gv++, n++) {
      var s = gv * SV * NU + gu * SU;
      gx[n] = sx[s]; gy[n] = sy[s]; gdb[n] = depthBin(sa[s]);
    }
    var arrive = st.hop >= 0 ? Math.max(0, (st.p - 0.85) / 0.15) * st.fade : 0;
    var glow = st.hop >= 0 && hops[st.hop] === 1 ? col.cyan : col.pulse;
    var ring = Math.min(1, st.done / 0.6), done = st.done > 0 ? Math.sin(ring * Math.PI) : 0;
    ctx.lineWidth = dpr;
    for (b = 0; b < DB; b++) {
      var a = binAlpha(b);
      if (arrive > 0) {
        ctx.fillStyle = glow; ctx.globalAlpha = a * 0.22 * arrive;
        dots(gx, gy, gdb, b, dpr * 5.5, true);
      }
      if (done > 0) {
        ctx.strokeStyle = col.cyan; ctx.globalAlpha = a * done * 0.9;
        dots(gx, gy, gdb, b, dpr * (2.5 + 5 * ring), false);
      }
      ctx.fillStyle = col.fg; ctx.globalAlpha = a * (0.55 + 0.4 * st.frac);
      dots(gx, gy, gdb, b, dpr * 1.7, true);
    }
  }
  function draw(t) {
    setView(t);
    var st = timeline(t);
    ctx.setTransform(1, 0, 0, 1, 0, 0);
    ctx.globalAlpha = 1;
    ctx.clearRect(0, 0, W, H);
    projectAll();
    ctx.lineCap = "butt";
    strokeBinned(col.line, col.light ? 0.75 : 0.95, 1, null);
    if (st.ring > 0.01) strokeBinned(col.pulse, 0.55 * st.ring, 1, function (s) { return segRing[s] === 1; });
    if (st.colm > 0.01) strokeBinned(col.pulse, 0.55 * st.colm, 1, function (s) { return segCol[s] === 1; });
    drawPackets(st);
    drawNodes(st);
    ctx.globalAlpha = 1;
  }

  // ---- lifecycle ----
  var reduced = matchMedia("(prefers-reduced-motion: reduce)");
  var STILL = 3 * HOP + 0.4;             // mid reduce-scatter, packets in flight
  var clock = STILL, last = 0, raf = 0, onScreen = true, frameMin = 1000 / 61;

  function frame(now) {
    raf = requestAnimationFrame(frame);
    if (last && now - last < frameMin) return;
    var dt = last ? Math.min(0.1, (now - last) / 1000) : 0;
    last = now;
    if (Math.min(window.devicePixelRatio || 1, 2.5) !== dpr) resize();   // moved to another screen
    clock += dt;
    draw(clock);
  }
  function start() {
    if (raf || reduced.matches || !onScreen || document.hidden) return;
    last = 0;
    raf = requestAnimationFrame(frame);
  }
  function stop() {
    if (raf) cancelAnimationFrame(raf);
    raf = 0;
  }
  function still() { stop(); draw(reduced.matches ? STILL : clock); }
  function update() {
    if (reduced.matches || !onScreen || document.hidden) still(); else start();
  }

  readColors();
  resize();
  host.classList.add("live");
  draw(clock);

  if (window.ResizeObserver) new ResizeObserver(function () { resize(); draw(reduced.matches ? STILL : clock); }).observe(canvas);
  else window.addEventListener("resize", function () { resize(); draw(clock); });
  if (window.IntersectionObserver) new IntersectionObserver(function (e) {
    onScreen = e[e.length - 1].isIntersecting; update();
  }).observe(host);
  document.addEventListener("visibilitychange", update);
  function onChange(mq, fn) { mq.addEventListener ? mq.addEventListener("change", fn) : mq.addListener(fn); }
  onChange(reduced, update);
  onChange(matchMedia("(prefers-color-scheme: light)"), function () { readColors(); draw(reduced.matches ? STILL : clock); });
  update();
})();

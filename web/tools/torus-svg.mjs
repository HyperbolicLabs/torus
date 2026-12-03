// Usage: node web/tools/torus-svg.mjs > fallback.svg, then paste into
// web/templates/torus.html. Keep its constants in step with web/static/torus.js.
// Generates the static SVG fallback with the same projection as torus.js at its still frame.
const TAU = Math.PI * 2, R = 1, r = 0.36, D = 5.2;
const W = 800, H = 500, t = 3 * 0.8 + 0.4;
const a = 1.2 + 0.07 * Math.sin(t * TAU / 47), roll = -0.16 + 0.04 * Math.sin(t * TAU / 61), spin = t * TAU / 90;
const ca = Math.cos(a), sa = Math.sin(a), cr = Math.cos(roll), sr = Math.sin(roll);
const scale = Math.min(W * 0.45, H * 0.78) / ((R + r) * D / (D - 0.2));
function P(u, v) {
  u += spin;
  const ux = Math.cos(u), uy = Math.sin(u), cV = Math.cos(v), sV = Math.sin(v);
  const rr = R + r * cV, px = rr * ux, py = rr * uy, pz = r * sV;
  const nx = cV * ux, ny = cV * uy, nz = sV;
  const y1 = py * ca - pz * sa, z1 = py * sa + pz * ca;
  const ny1 = ny * ca - nz * sa, nz1 = ny * sa + nz * ca;
  const x2 = px * cr - y1 * sr, y2 = px * sr + y1 * cr, k = D / (D - z1);
  return { x: W / 2 + x2 * k * scale, y: H / 2 - y2 * k * scale, front: nx * -px + ny1 * -y1 + nz1 * (D - z1) > 0 };
}
const f = (n) => Math.round(n);
const paths = { front: "", back: "" };
function lines(pts) {
  let prev = null;
  for (let i = 1; i < pts.length; i++) {
    const A = pts[i - 1], B = pts[i], cls = A.front && B.front ? "front" : "back";
    if (prev !== cls) paths[cls] += `M${f(A.x)} ${f(A.y)}`;
    paths[cls] += `L${f(B.x)} ${f(B.y)}`;
    prev = cls;
  }
}
for (let j = 0; j < 12; j++) { const pts = []; for (let i = 0; i <= 72; i++) pts.push(P(TAU * i / 72, TAU * j / 12)); lines(pts); }
for (let i = 0; i < 24; i++) { const pts = []; for (let j = 0; j <= 30; j++) pts.push(P(TAU * i / 24, TAU * j / 30)); lines(pts); }
let nodes = "";
for (let gu = 0; gu < 8; gu++) for (let gv = 0; gv < 4; gv++) {
  const p = P(TAU * gu / 8, TAU * gv / 4);
  nodes += `<circle${p.front ? "" : ' class="back"'} cx="${f(p.x)}" cy="${f(p.y)}" r="2.2"/>\n`;
}
console.log(`<svg viewBox="0 0 ${W} ${H}" aria-hidden="true" focusable="false">
<path class="back" d="${paths.back}"/>
<path class="front" d="${paths.front}"/>
<g class="gpus">
${nodes}</g>
</svg>`);

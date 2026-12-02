// Animates the hero: the moons travel along their orbits around the planet,
// passing behind it on the far side. The static SVG stays when JS is off or
// the user prefers reduced motion.
(async () => {
  const host = document.getElementById('orb');
  if (!host || matchMedia('(prefers-reduced-motion: reduce)').matches) return;
  const img = host.querySelector('img');
  let text;
  try { text = await (await fetch(img.src)).text(); } catch { return; }
  const svg = new DOMParser().parseFromString(text, 'image/svg+xml').documentElement;
  if (svg.nodeName !== 'svg') return;

  const NS = 'http://www.w3.org/2000/svg';
  const C = { x: 512, y: 512 };
  const tilt = -18 * Math.PI / 180;
  // a, b: orbit radii; size: moon radius; speed: radians per second.
  const moons = [
    { a: 380, b: 140, size: 58, speed: 0.30, phase: 2.3 },
    { a: 380, b: 140, size: 44, speed: 0.30, phase: 0.1 },
    { a: 380, b: 140, size: 34, speed: 0.30, phase: 4.3 },
    { a: 300, b: 100, size: 30, speed: 0.45, phase: 1.2 },
  ];

  // Drop the static moons; keep the planet and orbit lines. The planet's
  // first circle splits the drawing into "behind" and "in front".
  for (const c of [...svg.querySelectorAll('circle[fill="url(#moon)"]')]) c.remove();
  const planet = svg.querySelector('circle[fill="url(#planet)"]');
  const behind = document.createElementNS(NS, 'g');
  svg.insertBefore(behind, planet);
  const front = document.createElementNS(NS, 'g');
  svg.appendChild(front);
  for (const m of moons) {
    m.el = document.createElementNS(NS, 'circle');
    m.el.setAttribute('fill', 'url(#moon)');
  }

  host.replaceChild(svg, img);
  svg.setAttribute('width', '100%');
  svg.removeAttribute('height');

  let start;
  const frame = (now) => {
    start ??= now;
    const s = (now - start) / 1000;
    for (const m of moons) {
      const t = s * m.speed + m.phase;
      const ex = m.a * Math.cos(t), ey = m.b * Math.sin(t); // on the flat ellipse
      const x = C.x + ex * Math.cos(tilt) - ey * Math.sin(tilt);
      const y = C.y + ex * Math.sin(tilt) + ey * Math.cos(tilt);
      const depth = Math.sin(t); // -1 far side, 1 near side
      m.el.setAttribute('cx', x.toFixed(1));
      m.el.setAttribute('cy', y.toFixed(1));
      m.el.setAttribute('r', (m.size * (0.8 + 0.2 * depth)).toFixed(1));
      const layer = depth > 0 ? front : behind;
      if (m.el.parentNode !== layer) layer.appendChild(m.el);
    }
    requestAnimationFrame(frame);
  };
  requestAnimationFrame(frame);
})();

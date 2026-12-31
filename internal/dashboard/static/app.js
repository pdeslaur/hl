// Dashboard client behaviors layered over Unpoly.
// Each behavior lives in its own initializer so new interactions (actions,
// confirmations, keyboard shortcuts) can be added independently.
(() => {
  'use strict';

  const SCROLL_SELECTOR = '.rail, .table-wrap, .svc-table-wrap';

  // initScrollPreservation keeps scroll offsets across Unpoly fragment swaps.
  // Unpoly's native viewport scroll restoration only tracks scrollTop (never
  // scrollLeft), so we preserve both axes here:
  // - Same-path refreshes (up-poll): restore every scrollable container so
  //   horizontal table scrolls never jump back to 0.
  // - Cross-page navigation: keep the sidebar (.rail) position while letting
  //   the new page's tables start at the top-left.
  function initScrollPreservation() {
    let saved = null;

    up.on('up:fragment:loaded', () => {
      saved = {
        path: location.pathname,
        offsets: Array.from(document.querySelectorAll(SCROLL_SELECTOR), (el) => ({
          left: el.scrollLeft,
          top: el.scrollTop,
        })),
      };
    });

    up.on('up:fragment:inserted', () => {
      if (!saved) return;
      const samePath = saved.path === location.pathname;
      document.querySelectorAll(SCROLL_SELECTOR).forEach((el, i) => {
        const offset = saved.offsets[i];
        if (!offset) return;
        if (samePath || el.classList.contains('rail')) {
          el.scrollLeft = offset.left;
          el.scrollTop = offset.top;
        }
      });
      saved = null;
    });
  }

  // initSignIn loads the whole page when a request Unpoly made in the
  // background, such as a refresh, finds the session over: it can't follow a
  // redirect to the issuer, which the browser can.
  function initSignIn() {
    up.on('up:fragment:loaded', (event) => {
      if (event.response.status !== 401) return;
      event.preventDefault();
      location.assign(event.request.url);
    });
  }

  function formatPercent(v) {
    if (v < 1) return '<1%';
    if (v < 10) return v.toFixed(1) + '%';
    return Math.round(v) + '%';
  }

  function formatBytes(n) {
    const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
    let u = 0;
    while (n >= 1024 && u < units.length - 1) {
      n /= 1024;
      u++;
    }
    return u === 0 ? `${Math.round(n)} B` : `${n.toFixed(1)} ${units[u]}`;
  }

  function formatClock(ms, withSeconds) {
    const d = new Date(ms);
    const pad = (n) => String(n).padStart(2, '0');
    const hm = `${pad(d.getHours())}:${pad(d.getMinutes())}`;
    return withSeconds ? `${hm}:${pad(d.getSeconds())}` : hm;
  }

  // initCharts localizes X-axis timestamps and wires hover/touch inspection
  // (crosshair, active point, and value+time tooltip) for .chart widgets.
  function initCharts() {
    up.compiler('.chart', (chart) => {
      chart.querySelectorAll('time[data-ts]').forEach((el) => {
        const ms = Number(el.dataset.ts);
        if (Number.isFinite(ms)) el.textContent = formatClock(ms, false);
      });

      let points;
      try {
        points = JSON.parse(chart.dataset.points || '[]');
      } catch {
        return;
      }
      if (points.length < 2) return;

      const unit = chart.dataset.unit;
      const yMax = Number(chart.dataset.max) || 1;
      const plot = chart.querySelector('.chart-plot');
      const crosshair = chart.querySelector('.chart-crosshair');
      const dot = chart.querySelector('.chart-dot');
      const tooltip = chart.querySelector('.chart-tooltip');
      if (!plot || !crosshair || !dot || !tooltip) return;

      const tStart = points[0][0];
      const tEnd = points[points.length - 1][0];
      const tSpan = tEnd - tStart;

      function nearestIndex(ratio) {
        if (tSpan <= 0) {
          return Math.max(0, Math.min(points.length - 1, Math.round(ratio * (points.length - 1))));
        }
        const target = tStart + ratio * tSpan;
        let lo = 0;
        let hi = points.length - 1;
        while (lo < hi) {
          const mid = (lo + hi) >> 1;
          if (points[mid][0] < target) lo = mid + 1;
          else hi = mid;
        }
        if (lo > 0 && Math.abs(points[lo - 1][0] - target) < Math.abs(points[lo][0] - target)) {
          return lo - 1;
        }
        return lo;
      }

      function show(clientX) {
        const rect = plot.getBoundingClientRect();
        if (rect.width <= 0) return;
        const ratio = Math.max(0, Math.min(1, (clientX - rect.left) / rect.width));
        const idx = nearestIndex(ratio);
        const [ts, val] = points[idx];
        const xPct = tSpan > 0 ? ((ts - tStart) / tSpan) * 100 : (idx / (points.length - 1)) * 100;
        const clamped = Math.max(0, Math.min(yMax, val));
        const yPct = 100 - (clamped / yMax) * 100;

        crosshair.style.left = `${xPct}%`;
        dot.style.left = `${xPct}%`;
        dot.style.top = `${yPct}%`;
        tooltip.textContent = `${unit === 'bytes' ? formatBytes(val) : formatPercent(val)} · ${formatClock(ts, true)}`;
        tooltip.style.left = `${xPct}%`;
        tooltip.classList.toggle('is-right', xPct > 72);
        tooltip.classList.toggle('is-left', xPct < 28);

        crosshair.hidden = false;
        dot.hidden = false;
        tooltip.hidden = false;
      }

      function hide() {
        crosshair.hidden = true;
        dot.hidden = true;
        tooltip.hidden = true;
      }

      plot.addEventListener('pointermove', (e) => show(e.clientX));
      plot.addEventListener('pointerdown', (e) => show(e.clientX));
      plot.addEventListener('pointerleave', hide);
    });
  }

  function init() {
    initSignIn();
    initScrollPreservation();
    initCharts();
  }

  init();
})();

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

  function init() {
    initScrollPreservation();
  }

  init();
})();

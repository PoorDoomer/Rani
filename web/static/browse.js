/* RANI — homepage feed sorting, catalog filtering/sorting. CSP-safe. */
(function () {
  'use strict';
  function num(el, attr) { return parseInt(el.getAttribute(attr) || '0', 10) || 0; }
  function sortItems(container, items, mode) {
    var sorted = items.slice();
    sorted.sort(function (a, b) {
      if (mode === 'replies') return num(b, 'data-replies') - num(a, 'data-replies') || num(b, 'data-bumped') - num(a, 'data-bumped');
      if (mode === 'new') return num(b, 'data-created') - num(a, 'data-created');
      return num(b, 'data-bumped') - num(a, 'data-bumped');
    });
    sorted.forEach(function (el) { container.appendChild(el); });
  }

  function initFeed() {
    var feed = document.querySelector('[data-feed]');
    if (!feed) return;
    var tabs = document.querySelectorAll('[data-feed-sort]');
    var items = Array.prototype.slice.call(feed.querySelectorAll('.feed-item'));
    Array.prototype.forEach.call(tabs, function (tab) {
      tab.addEventListener('click', function () {
        Array.prototype.forEach.call(tabs, function (t) { t.classList.remove('is-active'); t.setAttribute('aria-selected', 'false'); });
        tab.classList.add('is-active');
        tab.setAttribute('aria-selected', 'true');
        sortItems(feed, items, tab.getAttribute('data-feed-sort'));
      });
    });
  }

  function initCatalog() {
    var grid = document.querySelector('[data-catalog]');
    if (!grid) return;
    var filter = document.querySelector('[data-catalog-filter]');
    var sort = document.querySelector('[data-catalog-sort]');
    var empty = document.querySelector('[data-catalog-empty]');
    var cards = Array.prototype.slice.call(grid.querySelectorAll('.cat-card'));
    var mode = sort ? sort.value : 'bump';
    function refresh() {
      var q = filter ? filter.value.trim().toLowerCase() : '';
      var shown = 0;
      cards.forEach(function (c) {
        var hay = (c.getAttribute('data-search') || '').toLowerCase();
        var match = !q || hay.indexOf(q) !== -1;
        c.hidden = !match;
        if (match) shown++;
      });
      if (empty) empty.hidden = shown !== 0 || cards.length === 0;
      sortItems(grid, cards, mode);
    }
    if (filter) filter.addEventListener('input', refresh);
    if (sort) sort.addEventListener('change', function () { mode = sort.value; refresh(); });
    refresh();
  }

  function init() { initFeed(); initCatalog(); }
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init); else init();
})();

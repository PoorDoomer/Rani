/* RANI — theme, quoting, hiding, spoilers, lightbox. CSP-safe, no external calls. */
(function () {
  'use strict';
  var de = document.documentElement;
  de.classList.remove('no-js');

  /* Theme */
  function applyTheme(t) {
    t = t === 'light' ? 'light' : 'dark';
    de.setAttribute('data-theme', t);
    var meta = document.querySelector('meta[name="theme-color"]');
    if (meta) meta.setAttribute('content', t === 'light' ? '#F4F2EC' : '#0B0B0C');
  }
  var saved = null;
  try { saved = localStorage.getItem('rani-theme'); } catch (e) {}
  applyTheme(saved || 'dark');
  document.addEventListener('click', function (ev) {
    var b = ev.target && ev.target.closest ? ev.target.closest('[data-theme-toggle]') : null;
    if (!b) return;
    var next = de.getAttribute('data-theme') === 'light' ? 'dark' : 'light';
    applyTheme(next);
    try { localStorage.setItem('rani-theme', next); } catch (e) {}
  });

  /* Hide posts locally */
  function hiddenSet() {
    try { return new Set(JSON.parse(localStorage.getItem('rani-hidden') || '[]')); }
    catch (e) { return new Set(); }
  }
  function saveHidden(set) {
    try { localStorage.setItem('rani-hidden', JSON.stringify(Array.from(set))); } catch (e) {}
  }
  function applyHidden() {
    var set = hiddenSet();
    Array.prototype.forEach.call(document.querySelectorAll('[data-post-no]'), function (el) {
      if (set.has(String(el.getAttribute('data-post-no')))) el.classList.add('is-hidden');
    });
  }
  applyHidden();
  document.addEventListener('click', function (ev) {
    var b = ev.target && ev.target.closest ? ev.target.closest('[data-hide-post]') : null;
    if (!b) return;
    ev.preventDefault();
    var no = String(b.getAttribute('data-hide-post'));
    var set = hiddenSet();
    if (set.has(no)) set.delete(no); else set.add(no);
    saveHidden(set);
    Array.prototype.forEach.call(document.querySelectorAll('[data-post-no="' + no + '"]'), function (el) {
      el.classList.toggle('is-hidden', set.has(no));
    });
  });

  /* Reply textarea + quoting */
  function replyTextarea() {
    var f = document.querySelector('.reply-form');
    if (f) return f.querySelector('textarea[name="comment"]');
    var all = document.querySelectorAll('textarea[name="comment"]');
    return all.length ? all[all.length - 1] : null;
  }
  function appendQuote(num) {
    var ta = replyTextarea();
    if (!ta) return false;
    var val = ta.value || '';
    if (val.length && val.charAt(val.length - 1) !== '\n') val += '\n';
    ta.value = val + '>>' + num + '\n';
    ta.focus();
    try { ta.setSelectionRange(ta.value.length, ta.value.length); } catch (e) {}
    return true;
  }
  document.addEventListener('click', function (ev) {
    var t = ev.target;
    if (!t || !t.closest) return;
    var quoteEl = t.closest('[data-quote]');
    if (quoteEl) {
      var no = String(quoteEl.getAttribute('data-quote') || '').replace(/\D/g, '');
      if (no && appendQuote(no)) { ev.preventDefault(); return; }
    }
    var allBtn = t.closest('[data-quote-all]');
    if (allBtn) {
      ev.preventDefault();
      var nums = [];
      Array.prototype.forEach.call(document.querySelectorAll('#thread [data-post-no]'), function (p) {
        nums.push(p.getAttribute('data-post-no'));
      });
      nums.forEach(function (n) { appendQuote(n); });
    }
  });

  /* Hover quote preview */
  var pv = null, pvLink = null, pvTimer = 0;
  function hidePv() {
    if (pvTimer) { clearTimeout(pvTimer); pvTimer = 0; }
    pvLink = null;
    if (pv) pv.hidden = true;
  }
  function showPv(link) {
    var href = link.getAttribute('href') || '';
    var m = href.match(/^#p(\d+)$/);
    if (!m) return;
    var target = document.getElementById('p' + m[1]);
    if (!target || target === link) return;
    var body = target.querySelector('.post-body');
    if (!body) return;
    if (!pv) {
      pv = document.createElement('div');
      pv.className = 'quote-preview';
      pv.hidden = true;
      document.body.appendChild(pv);
    }
    pv.textContent = '';
    var head = document.createElement('div');
    head.className = 'qp-head';
    head.textContent = '>>' + m[1];
    var copy = document.createElement('div');
    copy.className = 'post-body';
    copy.dir = 'auto';
    copy.innerHTML = body.innerHTML;
    pv.appendChild(head);
    pv.appendChild(copy);
    pv.hidden = false;
    var r = link.getBoundingClientRect();
    var pw = pv.offsetWidth, ph = pv.offsetHeight;
    var vw = window.innerWidth, vh = window.innerHeight;
    var left = Math.min(Math.max(8, r.left), Math.max(8, vw - pw - 8));
    var top = r.bottom + 6;
    if (top + ph > vh - 8) top = Math.max(8, r.top - ph - 6);
    pv.style.left = Math.round(left) + 'px';
    pv.style.top = Math.round(top) + 'px';
  }
  document.addEventListener('mouseover', function (ev) {
    var t = ev.target;
    if (!t || !t.closest) return;
    var link = t.closest('a.quotelink[href^="#p"], .post-no[href^="#p"]');
    if (!link || link === pvLink) return;
    if (pvTimer) clearTimeout(pvTimer);
    pvLink = link;
    pvTimer = setTimeout(function () { pvTimer = 0; if (pvLink === link) showPv(link); }, 130);
  });
  document.addEventListener('mouseout', function (ev) {
    var t = ev.target;
    if (!t || !t.closest) return;
    var link = t.closest('a.quotelink[href^="#p"], .post-no[href^="#p"]');
    if (!link) return;
    if (ev.relatedTarget && link.contains(ev.relatedTarget)) return;
    hidePv();
  });
  window.addEventListener('scroll', hidePv, true);

  /* Spoilers (text + image) */
  document.addEventListener('click', function (ev) {
    var t = ev.target;
    if (!t || !t.closest) return;
    var cover = t.closest('[data-spoiler-reveal]');
    if (cover) {
      ev.preventDefault();
      var fig = cover.closest('.post-media');
      if (fig) {
        fig.classList.add('revealed');
        cover.hidden = true;
      }
      return;
    }
    var sp = t.closest('.spoiler');
    if (sp && !t.closest('a')) sp.classList.toggle('revealed');
  });

  /* Lightbox for images */
  var lb = null;
  function closeLb() { if (lb) { lb.remove(); lb = null; } }
  document.addEventListener('click', function (ev) {
    var t = ev.target;
    if (!t || !t.closest) return;
    if (lb && (t === lb || t.closest('.lb-close'))) { ev.preventDefault(); closeLb(); return; }
    var img = t.closest('.post-img[data-expandable]');
    if (!img) return;
    ev.preventDefault();
    lb = document.createElement('div');
    lb.className = 'lightbox';
    lb.setAttribute('role', 'dialog');
    lb.setAttribute('aria-modal', 'true');
    var big = document.createElement('img');
    big.src = img.getAttribute('data-full') || img.getAttribute('src');
    big.alt = img.getAttribute('alt') || '';
    var btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'lb-close';
    btn.setAttribute('aria-label', 'سد');
    btn.textContent = '×';
    lb.appendChild(big);
    lb.appendChild(btn);
    document.body.appendChild(lb);
  });
  document.addEventListener('keydown', function (ev) { if (ev.key === 'Escape') { closeLb(); hidePv(); } });

  /* Mark posts that have a delete cookie as "you" (server-rendered class) */
  Array.prototype.forEach.call(document.querySelectorAll('.reply-card:has(.you-tag:not([hidden])), .op-card:has(.you-tag:not([hidden]))'), function (el) {
    el.classList.add('is-mine');
  });
})();

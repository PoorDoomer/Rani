/* TSWIR.ORG front-end behaviours — vanilla ES2017+, CSP-safe, no eval, no external requests. */
(function () {
  'use strict';

  var DAYS = ['الأحد', 'الإثنين', 'الثلاثاء', 'الأربعاء', 'الخميس', 'الجمعة', 'السبت'];
  var MONTHS = ['يناير', 'فبراير', 'مارس', 'أبريل', 'ماي', 'يونيو', 'يوليوز', 'غشت', 'شتنبر', 'أكتوبر', 'نونبر', 'دجنبر'];

  function pad2(n) {
    return n < 10 ? '0' + n : String(n);
  }

  /* ------------------------------------------------------------------
   * 1. Arabic clock: السبت 24 ماي - 14:37
   * ------------------------------------------------------------------ */
  function initClock() {
    var el = document.getElementById('clock');
    if (!el) return;
    function tick() {
      var d = new Date();
      el.textContent = DAYS[d.getDay()] + ' ' + d.getDate() + ' ' + MONTHS[d.getMonth()] +
        ' - ' + pad2(d.getHours()) + ':' + pad2(d.getMinutes());
    }
    tick();
    window.setInterval(tick, 1000);
  }

  /* ------------------------------------------------------------------
   * 2. Proof-of-work solver (WebCrypto SHA-256)
   *    Finds the smallest nonce >= 0 such that hex(SHA-256(challenge + ":" + nonce))
   *    starts with `difficulty` zero hex nibbles.
   * ------------------------------------------------------------------ */
  function toHex(buf) {
    var bytes = new Uint8Array(buf);
    var out = '';
    for (var i = 0; i < bytes.length; i++) {
      var h = bytes[i].toString(16);
      out += h.length === 1 ? '0' + h : h;
    }
    return out;
  }

  function parseDifficulty(raw) {
    var s = String(raw == null ? '' : raw).trim().toLowerCase();
    if (!s) return 0;
    // Accept plain numbers ("3") as well as zero-strings ("000").
    if (/^0+$/.test(s)) return s.length;
    var n = parseInt(s, 10);
    if (!isFinite(n) || n < 0) return 0;
    return Math.min(n, 64);
  }

  function hasLeadingZeros(hex, count) {
    if (count <= 0) return true;
    if (hex.length < count) return false;
    for (var i = 0; i < count; i++) {
      if (hex.charAt(i) !== '0') return false;
    }
    return true;
  }

  function solvePow(challenge, difficulty, onProgress) {
    var enc = new TextEncoder();
    var subtle = window.crypto && window.crypto.subtle;
    var prefix = challenge + ':';
    var target = new Array(difficulty + 1).join('0');
    var nonce = 0;
    var started = Date.now();

    function attempt() {
      var nonceStr = String(nonce);
      var data = enc.encode(prefix + nonceStr);
      return subtle.digest('SHA-256', data).then(function (digest) {
        var hex = toHex(digest);
        if (difficulty === 0 || hex.slice(0, difficulty) === target) {
          return nonceStr;
        }
        nonce++;
        // Yield to the UI thread periodically so the page stays responsive.
        if ((nonce & 255) === 0 && Date.now() - started > 40) {
          started = Date.now();
          if (onProgress) onProgress(nonce);
          return new Promise(function (resolve) {
            window.setTimeout(resolve, 0);
          }).then(attempt);
        }
        return attempt();
      });
    }
    return attempt();
  }

  function initPow() {
    var forms = document.querySelectorAll('form');
    Array.prototype.forEach.call(forms, function (form) {
      var challengeEl = form.querySelector('[name="pow_challenge"]');
      if (!challengeEl) return;

      form.addEventListener('submit', function (ev) {
        var nonceEl = form.querySelector('[name="pow_nonce"]');
        if (!nonceEl) return;
        if (nonceEl.value !== '') return; // already solved -> let it post
        if (form.getAttribute('data-pow-bypass') === '1') return; // fallback: CAPTCHA only
        if (form.getAttribute('data-pow-busy') === '1') {
          ev.preventDefault();
          return;
        }

        // No WebCrypto: skip PoW and let the CAPTCHA path work server-side.
        var cryptoObj = window.crypto;
        if (!cryptoObj || !cryptoObj.subtle || typeof cryptoObj.subtle.digest !== 'function' ||
            typeof window.TextEncoder !== 'function') {
          return;
        }

        ev.preventDefault();

        var challenge = challengeEl.value || '';
        var diffEl = form.querySelector('[name="pow_difficulty"]');
        var difficulty = parseDifficulty(diffEl ? diffEl.value : '0');

        form.setAttribute('data-pow-busy', '1');
        var buttons = form.querySelectorAll('button[type="submit"], button:not([type]), input[type="submit"]');
        var saved = [];
        Array.prototype.forEach.call(buttons, function (b) {
          saved.push({ el: b, disabled: b.disabled, text: b.tagName === 'BUTTON' ? b.innerHTML : null });
          b.disabled = true;
          if (b.tagName === 'BUTTON') b.innerHTML = '⏳ كنحسبو…';
        });

        var note = form.querySelector('.pow-note');
        if (note) {
          note.classList.add('working');
          note.classList.remove('ok');
          note.textContent = 'كنحسبو إثبات العمل (PoW)… شوية ديال الصبر';
        }
        var submitter = ev.submitter || buttons[0] || null;

        solvePow(challenge, difficulty, function (tried) {
          if (note) note.textContent = 'كنحسبو إثبات العمل (PoW)… ' + tried + ' محاولة';
        }).then(function (nonce) {
          nonceEl.value = nonce;
          if (note) {
            note.classList.remove('working');
            note.classList.add('ok');
            note.textContent = '✅ تحلّ إثبات العمل. كنرسلو…';
          }
          form.removeAttribute('data-pow-busy');
          Array.prototype.forEach.call(buttons, function (b, i) {
            b.disabled = false; // keep enabled so the native submit includes the button value
            if (saved[i] && saved[i].text !== null) b.innerHTML = saved[i].text;
          });
          // Re-submit: the handler runs again, sees the filled nonce and lets it through.
          if (typeof form.requestSubmit === 'function') {
            try {
              if (submitter && submitter.form === form) {
                form.requestSubmit(submitter);
              } else {
                form.requestSubmit();
              }
              return;
            } catch (e) { /* fall through */ }
          }
          form.submit();
        }).catch(function () {
          // Solving failed (e.g. subtle unavailable/blocked): fall back to CAPTCHA-only submit.
          form.removeAttribute('data-pow-busy');
          form.setAttribute('data-pow-bypass', '1');
          Array.prototype.forEach.call(buttons, function (b, i) {
            b.disabled = saved[i] ? saved[i].disabled : false;
            if (saved[i] && saved[i].text !== null) b.innerHTML = saved[i].text;
          });
          if (note) {
            note.classList.remove('working');
            note.textContent = 'ما قدرناش نحلّو إثبات العمل، غادي نعتمدو على الكابتشا.';
          }
          if (typeof form.requestSubmit === 'function') {
            try { form.requestSubmit(submitter && submitter.form === form ? submitter : undefined); return; } catch (e2) { /* ignore */ }
          }
          form.submit();
        });
      });
    });
  }

  /* ------------------------------------------------------------------
   * 3. Quote insertion: click a[data-quote] -> append ">>N\n" to reply textarea
   * ------------------------------------------------------------------ */
  function findReplyForm() {
    return document.querySelector('.reply-form') ||
      document.querySelector('form[action*="/reply"]') ||
      document.getElementById('reply-form') ||
      null;
  }

  function findReplyTextarea() {
    var form = findReplyForm();
    var ta = form ? form.querySelector('textarea[name="comment"]') : null;
    if (ta) return ta;
    var all = document.querySelectorAll('textarea[name="comment"]');
    // On thread pages the reply form is the last comment box.
    return all.length ? all[all.length - 1] : null;
  }

  function quoteNumber(el) {
    var raw = el.getAttribute('data-quote') || '';
    var m = String(raw).match(/\d+/);
    if (m) return m[0];
    var href = el.getAttribute('href') || '';
    m = href.match(/#p?(\d+)/);
    return m ? m[1] : '';
  }

  function appendQuote(ta, num) {
    var snippet = '>>' + num + '\n';
    var val = ta.value || '';
    if (val.length && val.charAt(val.length - 1) !== '\n') val += '\n';
    ta.value = val + snippet;
    try {
      ta.focus({ preventScroll: false });
    } catch (e) {
      ta.focus();
    }
    var end = ta.value.length;
    try { ta.setSelectionRange(end, end); } catch (e) { /* ignore */ }
    ta.dispatchEvent(new Event('input', { bubbles: true }));
  }

  function initQuoting() {
    document.addEventListener('click', function (ev) {
      var target = ev.target;
      if (!target || typeof target.closest !== 'function') return;
      var btn = target.closest('a[data-quote]');
      if (!btn) return;
      var ta = findReplyTextarea();
      var num = quoteNumber(btn);
      if (!ta || !num) return;
      ev.preventDefault();
      appendQuote(ta, num);
    });
  }

  /* ------------------------------------------------------------------
   * 4. Spoiler toggle: .spoiler-btn reveals .spoiler-img
   * ------------------------------------------------------------------ */
  function initSpoilers() {
    document.addEventListener('click', function (ev) {
      var target = ev.target;
      if (!target || typeof target.closest !== 'function') return;

      var btn = target.closest('.spoiler-btn');
      if (btn) {
        ev.preventDefault();
        var scope = btn.closest('.post-media, .spoiler-wrap, .spoiler-box, .post, .thread-card, .media, .thumb') ||
          btn.parentElement || document;
        var imgs = scope.querySelectorAll('.spoiler-img');
        if (!imgs.length) imgs = document.querySelectorAll('.spoiler-img');
        var reveal = !btn.classList.contains('revealed');
        Array.prototype.forEach.call(imgs, function (img) {
          if (reveal) {
            if (img.hasAttribute('hidden')) img.removeAttribute('hidden');
            img.classList.add('revealed');
          } else {
            img.classList.remove('revealed');
            if (btn.hasAttribute('data-hide-attr')) img.setAttribute('hidden', '');
          }
        });
        btn.classList.toggle('revealed', reveal);
        btn.setAttribute('aria-pressed', reveal ? 'true' : 'false');
        return;
      }

      // Bonus: inline [spoiler] text spans reveal themselves on click.
      var sp = target.closest('.spoiler');
      if (sp && !target.closest('a')) {
        sp.classList.toggle('revealed');
      }
    });
  }

  /* ------------------------------------------------------------------
   * 5. Inline image expand: clicking .expand-btn toggles .expanded on media box
   * ------------------------------------------------------------------ */
  function initExpand() {
    document.addEventListener('click', function (ev) {
      var target = ev.target;
      if (!target || typeof target.closest !== 'function') return;
      var btn = target.closest('.expand-btn');
      if (!btn) return;
      var box = btn.closest('.post-media, .media-box, .thumb, .media') || btn.parentElement;
      if (!box) return;
      ev.preventDefault();
      var expanded = box.classList.toggle('expanded');
      btn.setAttribute('aria-expanded', expanded ? 'true' : 'false');
    });
  }

  /* ------------------------------------------------------------------
   * 6. Quick reply: [data-scroll-reply] scrolls to the reply form
   * ------------------------------------------------------------------ */
  function initQuickReply() {
    document.addEventListener('click', function (ev) {
      var target = ev.target;
      if (!target || typeof target.closest !== 'function') return;
      var btn = target.closest('[data-scroll-reply]');
      if (!btn) return;
      var form = findReplyForm();
      if (!form) return;
      // Let real links with a meaningful href navigate if there is no reply form.
      ev.preventDefault();
      try {
        form.scrollIntoView({ behavior: 'smooth', block: 'start' });
      } catch (e) {
        form.scrollIntoView();
      }
      var ta = form.querySelector('textarea[name="comment"]');
      if (ta) {
        window.setTimeout(function () {
          try { ta.focus({ preventScroll: true }); } catch (e) { ta.focus(); }
        }, 350);
      }
    });
  }

  /* ------------------------------------------------------------------
   * 7. Hover quote preview: hover a.quotelink[href^="#p"] -> floating preview
   * ------------------------------------------------------------------ */
  var previewEl = null;
  var previewLink = null;
  var previewTimer = 0;

  function ensurePreview() {
    if (previewEl && document.body.contains(previewEl)) return previewEl;
    previewEl = document.createElement('div');
    previewEl.className = 'quote-preview';
    previewEl.setAttribute('dir', 'rtl');
    previewEl.setAttribute('aria-hidden', 'true');
    previewEl.hidden = true;
    document.body.appendChild(previewEl);
    return previewEl;
  }

  function hidePreview() {
    if (previewTimer) {
      window.clearTimeout(previewTimer);
      previewTimer = 0;
    }
    previewLink = null;
    if (previewEl) previewEl.hidden = true;
  }

  function showPreview(link) {
    var href = link.getAttribute('href') || '';
    var m = href.match(/^#(p?\d+)$/);
    if (!m) return;
    var id = href.slice(1);
    var target = document.getElementById(id);
    if (!target || target === link) return;
    var body = target.classList.contains('post-body') ? target : target.querySelector('.post-body');
    if (!body) {
      // Sometimes the id sits on an inner anchor/heading; try the enclosing post.
      var holder = target.closest('.post, .thread-card, .reply');
      body = holder ? holder.querySelector('.post-body') : null;
    }
    if (!body) return;

    var el = ensurePreview();
    el.textContent = '';
    var head = document.createElement('div');
    head.className = 'qp-head';
    head.textContent = '>>' + id.replace(/^p/, '') + ' — معاينة سريعة';
    var clone = document.createElement('div');
    clone.className = 'post-body';
    clone.innerHTML = body.innerHTML;
    el.appendChild(head);
    el.appendChild(clone);

    el.hidden = false;
    el.style.left = '0px';
    el.style.top = '0px';

    var rect = link.getBoundingClientRect();
    var pr = el.getBoundingClientRect();
    var vw = window.innerWidth || document.documentElement.clientWidth;
    var vh = window.innerHeight || document.documentElement.clientHeight;
    var margin = 8;

    var left = rect.left;
    if (left + pr.width > vw - margin) left = vw - pr.width - margin;
    if (left < margin) left = margin;

    var top = rect.bottom + 6;
    if (top + pr.height > vh - margin) {
      top = rect.top - pr.height - 6;
      if (top < margin) top = Math.max(margin, vh - pr.height - margin);
    }
    el.style.left = Math.round(left) + 'px';
    el.style.top = Math.round(top) + 'px';
    previewLink = link;
  }

  function initQuotePreview() {
    document.addEventListener('mouseover', function (ev) {
      var target = ev.target;
      if (!target || typeof target.closest !== 'function') return;
      var link = target.closest('a.quotelink[href^="#p"]');
      if (!link || link === previewLink) return;
      if (previewTimer) {
        window.clearTimeout(previewTimer);
        previewTimer = 0;
      }
      previewLink = link;
      // Small delay so quickly sweeping the mouse across links doesn't flicker previews.
      previewTimer = window.setTimeout(function () {
        previewTimer = 0;
        if (previewLink === link) showPreview(link);
      }, 120);
    });

    document.addEventListener('mouseout', function (ev) {
      var target = ev.target;
      if (!target || typeof target.closest !== 'function') return;
      var link = target.closest('a.quotelink[href^="#p"]');
      if (!link) return;
      var to = ev.relatedTarget;
      if (to && typeof link.contains === 'function' && link.contains(to)) return;
      hidePreview();
    });

    window.addEventListener('scroll', hidePreview, true);
    window.addEventListener('resize', hidePreview);
    document.addEventListener('keydown', function (ev) {
      if (ev.key === 'Escape') hidePreview();
    });
  }

  /* ------------------------------------------------------------------
   * 8. SSE live updates on thread pages
   * ------------------------------------------------------------------ */
  function initLiveThread() {
    var thread = document.getElementById('thread');
    if (!thread) return;
    var url = thread.getAttribute('data-sse-url');
    if (!url || typeof window.EventSource !== 'function') return;

    var current = parseInt(thread.getAttribute('data-reply-count') || '0', 10);
    if (!isFinite(current)) current = 0;
    var reloading = false;
    var source;

    try {
      source = new EventSource(url);
    } catch (e) {
      return;
    }

    function reloadOnce() {
      if (reloading) return;
      reloading = true;
      try { source.close(); } catch (e) { /* ignore */ }
      // Debounced so a burst of update events triggers a single reload.
      window.setTimeout(function () {
        window.location.reload();
      }, 400);
    }

    source.addEventListener('update', function (ev) {
      var data;
      try {
        data = JSON.parse(ev.data);
      } catch (e) {
        return;
      }
      if (!data || typeof data.reply_count === 'undefined' || data.reply_count === null) return;
      var count = parseInt(data.reply_count, 10);
      if (!isFinite(count)) return;
      if (count !== current) reloadOnce();
    });

    // EventSource reconnects on its own; make sure a closed stream is not left dangling.
    window.addEventListener('beforeunload', function () {
      try { source.close(); } catch (e) { /* ignore */ }
    });
  }

  /* ------------------------------------------------------------------
   * Boot
   * ------------------------------------------------------------------ */
  function init() {
    initClock();
    initPow();
    initQuoting();
    initSpoilers();
    initExpand();
    initQuickReply();
    initQuotePreview();
    initLiveThread();
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();

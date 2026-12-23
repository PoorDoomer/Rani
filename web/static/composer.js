/* RANI — composer: PoW solving, drag/drop, clipboard paste, upload preview. CSP-safe. */
(function () {
  'use strict';

  function toHex(buf) {
    var b = new Uint8Array(buf), s = '';
    for (var i = 0; i < b.length; i++) { var h = b[i].toString(16); s += h.length === 1 ? '0' + h : h; }
    return s;
  }
  function parseDiff(raw) {
    var s = String(raw == null ? '' : raw).trim().toLowerCase();
    if (!s) return 0;
    if (/^0+$/.test(s)) return s.length;
    var n = parseInt(s, 10);
    return isFinite(n) && n >= 0 ? Math.min(n, 64) : 0;
  }
  function solvePow(challenge, difficulty, onProgress) {
    var subtle = window.crypto && window.crypto.subtle;
    var enc = new TextEncoder();
    var prefix = challenge + ':';
    var target = new Array(difficulty + 1).join('0');
    var nonce = 0, lastYield = Date.now();
    function attempt() {
      var n = String(nonce);
      return subtle.digest('SHA-256', enc.encode(prefix + n)).then(function (d) {
        var hex = toHex(d);
        if (difficulty === 0 || hex.slice(0, difficulty) === target) return n;
        nonce++;
        if ((nonce & 255) === 0 && Date.now() - lastYield > 50) {
          lastYield = Date.now();
          if (onProgress) onProgress(nonce);
          return new Promise(function (res) { setTimeout(res, 0); }).then(attempt);
        }
        return attempt();
      });
    }
    return attempt();
  }

  function formatSize(bytes) {
    if (bytes >= 1048576) return (bytes / 1048576).toFixed(1) + ' MB';
    return Math.max(1, Math.round(bytes / 1024)) + ' KB';
  }

  function setupDropzone(form) {
    var zone = form.querySelector('[data-dropzone]');
    var input = form.querySelector('[data-file-input]');
    var preview = form.querySelector('[data-drop-preview]');
    if (!zone || !input) return;
    var objUrl = null;

    function showFile() {
      var f = input.files && input.files[0];
      if (!preview) return;
      if (objUrl) { URL.revokeObjectURL(objUrl); objUrl = null; }
      preview.textContent = '';
      preview.hidden = true;
      zone.classList.remove('has-file');
      if (!f) return;
      zone.classList.add('has-file');
      preview.hidden = false;
      if (f.type && f.type.indexOf('image/') === 0) {
        var img = document.createElement('img');
        objUrl = URL.createObjectURL(f);
        img.src = objUrl;
        img.alt = '';
        preview.appendChild(img);
      }
      var meta = document.createElement('span');
      meta.className = 'drop-file';
      meta.textContent = (f.name || 'image') + ' · ' + formatSize(f.size);
      preview.appendChild(meta);
      var rm = document.createElement('button');
      rm.type = 'button';
      rm.className = 'drop-clear';
      rm.textContent = '×';
      rm.setAttribute('aria-label', 'حيد الصورة');
      rm.addEventListener('click', function (ev) {
        ev.preventDefault();
        ev.stopPropagation();
        input.value = '';
        showFile();
      });
      preview.appendChild(rm);
    }
    input.addEventListener('change', showFile);

    function acceptFiles(files) {
      if (!files || !files.length) return false;
      var dt = new DataTransfer();
      dt.items.add(files[0]);
      input.files = dt.files;
      showFile();
      return true;
    }
    ['dragenter', 'dragover'].forEach(function (t) {
      form.addEventListener(t, function (ev) { ev.preventDefault(); zone.classList.add('is-over'); });
    });
    ['dragleave', 'drop'].forEach(function (t) {
      form.addEventListener(t, function (ev) { if (t === 'drop') ev.preventDefault(); zone.classList.remove('is-over'); });
    });
    form.addEventListener('drop', function (ev) {
      ev.preventDefault();
      if (ev.dataTransfer && ev.dataTransfer.files && ev.dataTransfer.files.length) acceptFiles(ev.dataTransfer.files);
    });
    // Paste image anywhere in the composer or textarea
    form.addEventListener('paste', function (ev) {
      var items = ev.clipboardData && ev.clipboardData.items;
      if (!items) return;
      for (var i = 0; i < items.length; i++) {
        if (items[i].kind === 'file' && items[i].type.indexOf('image/') === 0) {
          var f = items[i].getAsFile();
          if (f && acceptFiles([f])) ev.preventDefault();
          return;
        }
      }
    });
  }

  function init() {
    var forms = document.querySelectorAll('form[data-composer]');
    Array.prototype.forEach.call(forms, function (form) {
      setupDropzone(form);
      var chEl = form.querySelector('[name="pow_challenge"]');
      var nonceEl = form.querySelector('[name="pow_nonce"]');
      var note = form.querySelector('[data-pow-note]');
      if (!chEl || !nonceEl) return;
      var busy = false;

      form.addEventListener('submit', function (ev) {
        if (busy) { ev.preventDefault(); return; }
        if (nonceEl.value !== '') return;
        var cap = form.querySelector('[name="captcha_answer"]');
        if (cap && cap.value.trim() !== '') return; // visitor chose manual verification
        var cryptoObj = window.crypto;
        if (!cryptoObj || !cryptoObj.subtle || typeof cryptoObj.subtle.digest !== 'function' || typeof window.TextEncoder !== 'function') {
          form.classList.add('show-captcha');
          if (note) note.textContent = 'JavaScript ما يقدرش يحل التحقق — جاوب على السؤال تحت.';
          if (cap) { cap.focus(); }
          ev.preventDefault();
          return;
        }
        ev.preventDefault();
        busy = true;
        form.setAttribute('data-busy', '1');
        var btn = form.querySelector('button[type="submit"]');
        var oldText = btn ? btn.innerHTML : '';
        if (btn) { btn.disabled = true; btn.textContent = 'كنحسبو التحقق…'; }
        if (note) note.textContent = 'تحقق ضد السبام…';
        var diff = parseDiff((form.querySelector('[name="pow_difficulty"]') || {}).value);
        solvePow(chEl.value || '', diff, function (tried) {
          if (note) note.textContent = 'تحقق ضد السبام… ' + tried;
        }).then(function (nonce) {
          nonceEl.value = nonce;
          busy = false;
          form.removeAttribute('data-busy');
          if (btn) { btn.disabled = false; btn.innerHTML = oldText; }
          if (note) note.textContent = '';
          // Submit natively (some Chromium versions ignore requestSubmit inside a microtask).
          HTMLFormElement.prototype.submit.call(form);
        }).catch(function () {
          busy = false;
          form.removeAttribute('data-busy');
          if (btn) { btn.disabled = false; btn.innerHTML = oldText; }
          form.classList.add('show-captcha');
          if (note) note.textContent = 'ما قدرناش نحلو التحقق تلقائياً — جاوب على السؤال تحت.';
          var c = form.querySelector('[name="captcha_answer"]');
          if (c) c.focus();
        });
      });
    });
  }
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init); else init();
})();

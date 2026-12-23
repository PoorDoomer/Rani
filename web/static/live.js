/* RANI — live thread updates via SSE + incremental reply append (no page reload). */
(function () {
  'use strict';
  function init() {
    var thread = document.getElementById('thread');
    if (!thread || typeof window.EventSource !== 'function') return;
    var sseUrl = thread.getAttribute('data-sse-url');
    var postsUrl = thread.getAttribute('data-posts-url');
    var replies = thread.querySelector('[data-replies]');
    var bar = thread.querySelector('[data-new-replies]');
    var indicator = document.querySelector('[data-live-indicator]');
    var count = parseInt(thread.getAttribute('data-reply-count') || '0', 10) || 0;
    var pending = 0;
    var syncing = false;

    function maxPostNo() {
      var max = 0;
      Array.prototype.forEach.call(thread.querySelectorAll('[data-post-no]'), function (el) {
        var n = parseInt(el.getAttribute('data-post-no'), 10) || 0;
        if (n > max) max = n;
      });
      return max;
    }
    function isNearBottom() {
      return (window.innerHeight + window.scrollY) >= (document.documentElement.scrollHeight - 260);
    }
    function updateMeta() {
      thread.setAttribute('data-reply-count', String(count));
      var meta = document.querySelector('.thread-submeta span');
      if (meta) meta.textContent = count + ' replies';
    }
    function appendHTML(html, postNo) {
      if (!html || !replies) return false;
      if (postNo) {
        var existing = document.getElementById('p' + postNo);
        if (existing) return false;
      }
      var tpl = document.createElement('template');
      tpl.innerHTML = html.trim();
      var node = tpl.content.firstElementChild;
      if (!node) return false;
      node.classList.add('is-new');
      var no = node.getAttribute('data-post-no');
      try {
        var hidden = JSON.parse(localStorage.getItem('rani-hidden') || '[]');
        if (hidden.indexOf(String(no)) !== -1) node.classList.add('is-hidden');
      } catch (e) {}
      replies.appendChild(node);
      return true;
    }
    function showBar(text, mode) {
      if (!bar) return;
      bar.textContent = text;
      bar.hidden = false;
      bar.setAttribute('data-mode', mode);
    }
    function syncPosts() {
      if (syncing || !postsUrl) return;
      syncing = true;
      var after = maxPostNo();
      fetch(postsUrl + '?after=' + encodeURIComponent(after), { credentials: 'same-origin', headers: { 'Accept': 'application/json' } })
        .then(function (r) { return r.ok ? r.json() : null; })
        .then(function (data) {
          syncing = false;
          if (!data) return;
          var added = 0;
          if (data.html) {
            var tpl = document.createElement('template');
            tpl.innerHTML = data.html;
            Array.prototype.forEach.call(tpl.content.children, function (node) {
              if (node.classList.contains('reply-card')) {
                if (appendHTML(node.outerHTML, node.getAttribute('data-post-no'))) added++;
              }
            });
          }
          if (typeof data.reply_count === 'number') { count = data.reply_count; updateMeta(); }
          if (added > 0 && isNearBottom()) {
            var last = replies.lastElementChild;
            if (last) last.scrollIntoView({ behavior: 'smooth', block: 'center' });
          }
        })
        .catch(function () { syncing = false; });
    }
    if (bar) {
      bar.addEventListener('click', function () {
        var mode = bar.getAttribute('data-mode');
        bar.hidden = true;
        pending = 0;
        if (mode === 'reload') { window.location.reload(); return; }
        syncPosts();
        window.setTimeout(function () {
          var last = replies.querySelector('.is-new:last-of-type');
          if (last) last.scrollIntoView({ behavior: 'smooth', block: 'center' });
        }, 250);
      });
    }
    if (!sseUrl) return;
    var src = new EventSource(sseUrl);
    src.addEventListener('open', function () { if (indicator) indicator.classList.add('is-live'); });
    src.addEventListener('error', function () { if (indicator) indicator.classList.remove('is-live'); });
    src.addEventListener('update', function (ev) {
      var data;
      try { data = JSON.parse(ev.data); } catch (e) { return; }
      if (!data) return;
      var newCount = typeof data.reply_count === 'number' ? data.reply_count : count;
      if (data.type === 'reply' && data.html) {
        if (newCount > count) count = newCount;
        if (appendHTML(data.html, data.post_no)) {
          updateMeta();
          if (isNearBottom()) {
            var last = replies.lastElementChild;
            if (last) last.scrollIntoView({ behavior: 'smooth', block: 'center' });
          } else {
            pending++;
            showBar('↓ ' + pending + ' رد جديد — شوف', 'append');
          }
        }
        return;
      }
      if (data.type === 'mod' || data.type === 'archived' || data.type === 'deleted') {
        showBar('تغيير فالموضوع — حدّث الصفحة', 'reload');
        return;
      }
      if (newCount !== count) {
        count = newCount;
        updateMeta();
        syncPosts();
      }
    });
    window.addEventListener('beforeunload', function () { try { src.close(); } catch (e) {} });
  }
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init); else init();
})();

/* hlas. progressive enhancement. ES5 on purpose: runs on old browsers.
   Everything here is optional; the site works without it. */
(function () {
  'use strict';
  if (!document.querySelector || !window.addEventListener) return;
  // capture phase: 'toggle' does not bubble
  var on = function (t, f) { document.addEventListener(t, f, true); };

  // Voting without reload. Any failure falls back to a normal form submit.
  if (window.fetch && window.FormData) on('click', function (e) {
    var b = e.target;
    if (!b || b.tagName !== 'BUTTON' || !b.form || !b.form.hasAttribute('data-vote')) return;
    e.preventDefault();
    var f = b.form, fd = new FormData(f);
    fd.append('v', b.value);
    // Fall back to a normal submit only if the request never reached the
    // server: re-sending a vote that did arrive would toggle it off again.
    fetch(f.action, { method: 'POST', body: fd, credentials: 'same-origin', headers: { Accept: 'application/json' } })
      .then(function (r) {
        return r.json().then(function (d) {
          if (!r.ok) { if (d && d.error) window.alert(d.error); return; }
          apply(d);
        }, function () {});
      }, function () {
        var h = document.createElement('input');
        h.type = 'hidden'; h.name = 'v'; h.value = b.value;
        f.appendChild(h); f.submit();
      });
    function apply(d) {
        f.querySelector('.up').setAttribute('aria-pressed', d.my === 1 ? 'true' : 'false');
        f.querySelector('.down').setAttribute('aria-pressed', d.my === -1 ? 'true' : 'false');
        if (d.public) {
          var s = f.querySelector('.sc');
          s.className = 'sc';
          s.removeAttribute('aria-label');
          s.textContent = d.score > 0 ? '+' + d.score : String(d.score);
          s.title = d.up + ' / ' + d.down;
        }
    }
  });

  // Share: native sheet, else copy the link.
  on('click', function (e) {
    var a = e.target;
    if (!a || a.tagName !== 'A' || !a.hasAttribute('data-share')) return;
    if (navigator.share) {
      e.preventDefault();
      navigator.share({ url: a.href }).catch(function () {});
    } else if (navigator.clipboard) {
      e.preventDefault();
      navigator.clipboard.writeText(a.href).then(function () { a.textContent = '✓'; });
    }
  });

  // Close an open "⋯" menu when clicking elsewhere.
  on('click', function (e) {
    var open = document.querySelectorAll('details.more[open]');
    for (var i = 0; i < open.length; i++) if (!open[i].contains(e.target)) open[i].removeAttribute('open');
  });

  // Focus the composer when it opens.
  on('toggle', function (e) {
    var d = e.target;
    if (d.classList && d.classList.contains('compose') && d.open) d.querySelector('textarea').focus();
  });

  // Character counter.
  on('input', function (e) {
    var t = e.target;
    if (!t.hasAttribute || !t.hasAttribute('data-count')) return;
    var c = t.form.querySelector('.count');
    if (c) c.textContent = t.value.length + '/' + t.maxLength;
  });

  // Confirm destructive actions.
  on('submit', function (e) {
    var m = e.target.getAttribute && e.target.getAttribute('data-confirm');
    if (m && !window.confirm(m)) e.preventDefault();
  });

  if ('serviceWorker' in navigator && location.protocol === 'https:') {
    navigator.serviceWorker.register('/sw.js').catch(function () {});
  }
})();

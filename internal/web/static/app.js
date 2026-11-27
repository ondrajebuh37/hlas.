/* hlas. progressive enhancement. ES5 on purpose: runs on old browsers;
   everything here is optional and the site works without it. */
(function () {
  'use strict';
  if (!document.querySelector || !window.addEventListener) return;

  // Voting without page reload. Falls back to normal form submit on any error.
  if (window.fetch && window.FormData) {
    document.addEventListener('click', function (e) {
      var b = e.target;
      if (!b || b.tagName !== 'BUTTON' || !b.form || !b.form.hasAttribute('data-vote')) return;
      e.preventDefault();
      var f = b.form, fd = new FormData(f);
      fd.append('v', b.value);
      f.setAttribute('aria-busy', 'true');
      fetch(f.action, { method: 'POST', body: fd, credentials: 'same-origin', headers: { Accept: 'application/json' } })
        .then(function (r) { if (!r.ok) throw r; return r.json(); })
        .then(function (d) {
          var up = f.querySelector('.up'), down = f.querySelector('.down'), s = f.querySelector('.score');
          up.setAttribute('aria-pressed', d.my === 1 ? 'true' : 'false');
          down.setAttribute('aria-pressed', d.my === -1 ? 'true' : 'false');
          if (d.public) {
            s.textContent = d.score > 0 ? '+' + d.score : String(d.score);
            s.title = d.up + ' pro, ' + d.down + ' proti';
          }
          f.removeAttribute('aria-busy');
        })
        .catch(function () {
          var h = document.createElement('input');
          h.type = 'hidden'; h.name = 'v'; h.value = b.value;
          f.appendChild(h); f.submit();
        });
    });
  }

  // Share: native share sheet where available, otherwise copy the link.
  document.addEventListener('click', function (e) {
    var a = e.target;
    if (!a || a.tagName !== 'A' || !a.hasAttribute('data-share')) return;
    var url = a.href;
    if (navigator.share) {
      e.preventDefault();
      navigator.share({ url: url }).catch(function () {});
    } else if (navigator.clipboard && navigator.clipboard.writeText) {
      e.preventDefault();
      navigator.clipboard.writeText(url).then(function () {
        var t = a.textContent; a.textContent = 'Odkaz zkopírován';
        setTimeout(function () { a.textContent = t; }, 2000);
      });
    }
  });

  // Confirm destructive actions.
  document.addEventListener('submit', function (e) {
    var m = e.target.getAttribute && e.target.getAttribute('data-confirm');
    if (m && !window.confirm(m)) e.preventDefault();
  });

  // Topic filter applies immediately.
  var sel = document.querySelector('[data-autosubmit]');
  if (sel) sel.addEventListener('change', function () { sel.form.submit(); });

  if ('serviceWorker' in navigator && location.protocol === 'https:') {
    navigator.serviceWorker.register('/sw.js').catch(function () {});
  }
})();

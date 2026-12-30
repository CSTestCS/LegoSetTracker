'use strict';
// Connects the interface to the Android app; elsewhere this file does nothing.
// Android lets the app answer page loads itself but hides the body of anything
// sent, so requests that change data go through the Android object instead.
if (window.Android) {
  const waiting = new Map(), native = window.fetch.bind(window);
  let last = 0;

  window.androidReply = (id, status, text) => {
    const done = waiting.get(id);
    waiting.delete(id);
    done(new Response(text, { status, headers: { 'Content-Type': 'application/json' } }));
  };

  const base64 = blob => new Promise((ok, bad) => {
    const r = new FileReader();
    r.onload = () => ok(r.result.slice(r.result.indexOf(',') + 1));
    r.onerror = () => bad(new Error('The file could not be read.'));
    r.readAsDataURL(blob);
  });

  window.fetch = async (path, o = {}) => {
    if ((o.method || 'GET') === 'GET') return native(path, o);
    const id = ++last, body = o.body instanceof Blob ? o.body : new Blob([o.body || '']);
    const PART = 768 * 1024; // divisible by 3, so the pieces of base64 fit together
    for (let i = 0; i < body.size; i += PART) {
      if (!Android.upload(id, await base64(body.slice(i, i + PART)))) throw new Error('The phone has no free space left.');
    }
    return new Promise(done => { waiting.set(id, done); Android.send(id, o.method, path); });
  };

  // Files are saved through Android's own "save as" screen.
  document.addEventListener('click', e => {
    const a = e.target.closest('a[download]');
    if (!a || !a.href) return;
    e.preventDefault();
    Android.save(a.getAttribute('href'), a.download || a.pathname.split('/').pop());
  });

  window.androidBack = () => {
    const d = document.querySelector('dialog[open]');
    if (d) d.close();
    return !!d;
  };

  // Spacing inside flexible rows needs a newer web component than some phones have.
  const probe = document.createElement('div');
  probe.style.cssText = 'display:flex;flex-direction:column;row-gap:1px;position:absolute';
  probe.append(document.createElement('i'), document.createElement('i'));
  document.body.append(probe);
  if (probe.scrollHeight !== 1) document.documentElement.classList.add('nogap');
  probe.remove();
}

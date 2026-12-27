'use strict';
const $ = id => document.getElementById(id);
const scenarios = {
  limit: ['429 · cooling down', '250 · accepted', $('result').textContent],
  ok: ['200 · accepted', 'Skipped', 'Pushover owns the emergency. It repeats until you acknowledge it or the alert resolves. The backup stays idle.'],
  slow: ['4s · timed out', '250 · accepted', 'Email takes over after the timeout. A lost push response can still produce a duplicate if the provider accepted the original request.'],
  down: ['503 · unavailable', '451 · unavailable', 'Delivery stays pending. Each provider backs off separately. The earliest eligible receiver gets another attempt.']
};
document.querySelectorAll('[data-case]').forEach(button => button.onclick = () => {
  const kind = button.dataset.case;
  const [first, second, result] = scenarios[kind];
  for (const item of document.querySelectorAll('[data-case]')) item.setAttribute('aria-pressed', String(item === button));
  $('first').className = kind === 'ok' ? '' : 'fail';
  $('second').className = kind === 'ok' ? 'skip' : kind === 'down' ? 'fail' : '';
  $('first').lastElementChild.textContent = first;
  $('second').lastElementChild.textContent = second;
  $('result').textContent = result;
});
function chart() {
  const cap = Number($('limit').value);
  $('bars').replaceChildren();
  for (let i=0; i<9; i++) {
    const t = Math.min(cap, 30 * 2 ** i);
    const col = document.createElement('div');
    col.textContent = t < 60 ? t + 's' : t / 60 + 'm';
    col.title = 'Failure ' + (i + 1) + ' · wait ' + col.textContent;
    const bar = document.createElement('i');
    bar.style.height = 150*t/cap + 'px';
    if (t === cap) bar.className = 'capped';
    col.append(bar);
    $('bars').append(col);
  }
}
$('limit').onchange = chart;
chart();
for (const btn of document.querySelectorAll('[data-copy]')) btn.onclick = async () => {
  const node = $(btn.dataset.copy);
  try { await navigator.clipboard.writeText(node.textContent); btn.textContent = 'Copied'; }
  catch { window.getSelection().selectAllChildren(node); btn.textContent = 'Selected'; }
  setTimeout(() => btn.textContent = 'Copy', 2000);
};
fetch('images.json').then(r=>r.json()).then(manifest => {
  if (/^\d+\.\d+\.\d+$/.test(manifest.version) && /^sha256:[0-9a-f]{64}$/.test(manifest.index)) {
    $('release').textContent = 'Download v' + manifest.version + ' ↗';
    $('release').href = 'https://github.com/alfanick/alertmanager-ng/releases/tag/v' + manifest.version;
    $('digest').textContent = manifest.image + '@' + manifest.index;
  }
}).catch(()=>{});

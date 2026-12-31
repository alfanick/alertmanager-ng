'use strict';

const $ = id => document.getElementById(id);
const scenarios = {
  limit: ['429 · Rate limited', '250 · Accepted', $('result').textContent],
  ok: ['200 · Accepted', 'Skipped', 'Pushover accepted the emergency and handles reminders. The backup stays idle.'],
  slow: ['4s · Timed out', '250 · Accepted', 'Email takes over after four seconds. If the push succeeded but its response was lost, both messages may arrive.'],
  down: ['503 · Unavailable', '451 · Unavailable', 'Delivery stays pending. Each receiver has its own retry schedule. The first one ready gets another attempt.']
};
const choices = document.querySelectorAll('[data-case]');
choices.forEach(button => button.onclick = () => {
  const kind = button.dataset.case;
  const [first, second, result] = scenarios[kind];
  for (const item of choices) item.setAttribute('aria-pressed', String(item === button));
  $('first').lastElementChild.className = 'chip ' + (kind === 'ok' ? 'success' : kind === 'down' ? 'failed' : 'warning');
  $('second').lastElementChild.className = 'chip ' + (kind === 'ok' ? 'skipped' : kind === 'down' ? 'failed' : 'success');
  $('first').lastElementChild.textContent = first;
  $('second').lastElementChild.textContent = second;
  $('result').textContent = result;
});

function chart() {
  const cap = Number($('limit').value);
  const bars = [];
  for (let i = 0; i < 9; i++) {
    const wait = Math.min(cap, 30 * 2 ** i);
    const time = wait < 60 ? '30s' : wait === 3600 ? '1h' : wait / 60 + 'm';
    const height = Math.max(2, Math.round(wait * 148 / cap));
    bars.push(`<li class="${wait === cap ? 'at-cap' : ''}" title="Failure ${i+1} · wait ${time}">
      <span class="sr">Wait after failure ${i+1}</span><b>${time}</b>
      <svg viewBox="0 0 30 150" preserveAspectRatio="none" aria-hidden="true">
        <rect x="0" y="${150-height}" width="30" height="${height}" rx="2" fill="currentColor"/>
      </svg><span aria-hidden="true">${i+1}</span></li>`);
  }
  $('bars').innerHTML = bars.join('');
}
$('limit').onchange = chart;
chart();

for (const btn of document.querySelectorAll('[data-copy]')) btn.onclick = async () => {
  const node = $(btn.dataset.copy);
  try { await navigator.clipboard.writeText(node.textContent); btn.textContent = 'Copied'; }
  catch { window.getSelection().selectAllChildren(node); btn.textContent = 'Selected'; }
  setTimeout(() => btn.textContent = 'Copy', 2000);
};

function showSection() {
  for (const link of document.querySelectorAll('nav a')) {
    if (link.hash === (location.hash || '#overview')) link.setAttribute('aria-current', 'location');
    else link.removeAttribute('aria-current');
  }
}
showSection();
window.addEventListener('hashchange', showSection);

// Pages adds the signed manifest to the site during publication. A local
// checkout or a failed request keeps the generic release and manifest links.
if (location.protocol !== 'file:') fetch('images.json').then(r => r.json()).then(manifest => {
  if (manifest.image === 'ghcr.io/alfanick/alertmanager-ng' &&
      /^\d+\.\d+\.\d+$/.test(manifest.version) && /^sha256:[0-9a-f]{64}$/.test(manifest.index)) {
    $('release').textContent = 'Download v' + manifest.version + ' ↗';
    $('release').href = 'https://github.com/alfanick/alertmanager-ng/releases/tag/v' + manifest.version;
    $('digest').textContent = manifest.image + '@' + manifest.index;
  }
}).catch(() => {});

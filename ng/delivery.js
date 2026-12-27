// Copyright The Alertmanager NG Authors · Apache-2.0
'use strict';
const el = id => document.getElementById(id);
async function api(action, token) {
  const options = token ? {method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify({token})} : {};
  const response = await fetch('api/' + action, {...options, cache:'no-store', redirect:'error'});
  if (!response.ok) throw Error('Request failed');
  return response.json();
}
async function confirmAlarm() {
  const token = location.hash.slice(1);
  history.replaceState(null,'',location.pathname);
  el('ack').hidden = false;
  const message = el('review');
  const button = el('confirm');
  const expired = 'This link has expired or the alarms have already been acknowledged or resolved.';
  if (!token) { message.textContent = expired; return; }
  try {
    const {count} = await api('preview',token);
    if (!count) { message.textContent = expired; return; }
    message.textContent = 'Stop reminders for ' + count + ' active alarm' + (count === 1 ? '' : 's') + ' from this notification? These alarms will stay visible until resolved.';
    button.hidden = false;
    button.onclick = async () => {
      button.disabled = true;
      try {
        const result = await api('ack',token);
        button.hidden = true;
        message.textContent = result.acknowledged ? 'Acknowledged. Reminders stopped for this notification.' : expired;
      } catch {message.textContent = 'Unable to confirm. Please retry.'; button.disabled = false;}
    };
  } catch {message.textContent = 'Cannot check this link. Reopen the original message and try again.';}
}
function rows(target,data,width) {
  if (!data.length) data = [['No recorded activity']];
  el(target).replaceChildren(...data.map(row => {
    const tr = document.createElement('tr');
    row.forEach(value => {
      const td = document.createElement('td');
      td.textContent = value === 0 ? '0' : value || '—';
      if (row.length === 1) td.colSpan = width;
      if (value === 'Blocked' || value === 'Cooldown') td.className = 'warn';
      tr.append(td);
    });
    return tr;
  }));
}
const stamp = x => x ? new Date(x).toLocaleString() : '';
async function refresh() {
  try {
    const s = await api('status');
    const cooling = r => r.blocked || Date.parse(r.next_retry) > Date.now();
    el('pending').textContent = s.pending_notifications;
    el('unack').textContent = s.pending_acknowledgements;
    el('cool').textContent = s.receivers.filter(cooling).length;
    rows('receivers',s.receivers.map(r=>[r.receiver,r.blocked?'Blocked':cooling(r)?'Cooldown':'Ready',r.consecutive_failures,stamp(r.last_success),stamp(r.next_retry),r.reason]),6);
    rows('events',s.history.map(e=>[stamp(e.time),e.chain,e.receiver,e.action,e.reason,e.count]),6);
    el('updated').textContent='Updated ' + stamp(new Date()) + ' · Refreshes every 15 seconds';
  } catch {el('updated').textContent='Live delivery data unavailable. Persistent delivery requires single-instance mode.';}
  setTimeout(refresh,15000);
}
if (location.pathname.endsWith('/ack')) confirmAlarm();
else {el('dashboard').hidden = false; refresh();}

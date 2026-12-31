// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0
'use strict';

const el = id => document.getElementById(id);

async function api(action, token) {
  const request = token ? {
    method: 'POST',
    headers: {'Content-Type': 'application/json'},
    body: JSON.stringify({token}),
  } : {};
  const response = await fetch('api/' + action, {...request, cache: 'no-store', redirect: 'error'});
  if (!response.ok) {
    const error = new Error('Delivery request failed');
    error.invalidLink = response.status === 400;
    error.cluster = response.status === 503 &&
      (await response.text()).trim() === 'Persistent delivery is disabled in cluster mode.';
    throw error;
  }
  return response.json();
}

function receipt() {
  // Keep the capability in this closure only. A preview never confirms a receipt.
  const token = location.hash.slice(1);
  history.replaceState(null, '', location.pathname);
  document.querySelector('ng-header').setAttribute('section', 'ack');
  document.title = 'Notification receipt · Alertmanager NG';
  el('ack').hidden = false;

  const confirm = el('confirm');
  const retry = el('retry');
  function show(view, label, title, description, detail) {
    el('ack').dataset.view = view;
    const icon = view === 'expired' ? 'clock' : view === 'error' ? 'mail' : 'receipt';
    el('receipt-icon').src = 'assets/icons/' + icon + '.svg';
    el('receipt-label').textContent = label;
    el('receipt-title').textContent = title;
    el('review').textContent = description;
    el('detail').textContent = detail;
    confirm.hidden = view !== 'review';
    retry.hidden = view !== 'error';
    el('view-delivery').hidden = view !== 'success';
  }

  function expired() {
    show('expired', 'Inactive link', 'Link unavailable',
      'This link is invalid, has expired, or someone already acknowledged or resolved the alerts.',
      'Check the current alerts for any outstanding work.');
  }

  async function check() {
    if (!token) return expired();
    retry.disabled = true;
    try {
      const {count} = await api('preview', token);
      if (!Number.isSafeInteger(count) || count < 0) throw new Error('Invalid preview');
      if (!count) return expired();
      const alerts = count === 1 ? 'the active alert' : `the ${count} active alerts`;
      confirm.textContent = `Acknowledge ${count} alert${count === 1 ? '' : 's'}`;
      show('review', 'Notification receipt', 'Stop reminders?',
        `Confirm to stop reminders for ${alerts} in this notification.`,
        'Alerts stay visible until they resolve. New alerts can still notify you.');
    } catch (error) {
      if (error.invalidLink) return expired();
      show('error', 'Connection error', 'Unable to check the link',
        'Alertmanager could not check this notification.', 'Try again to review the alerts.');
    } finally {
      retry.disabled = false;
    }
  }

  retry.addEventListener('click', async () => {
    await check();
    el('receipt-title').focus();
  });
  confirm.addEventListener('click', async () => {
    confirm.disabled = true;
    try {
      const {acknowledged} = await api('ack', token);
      if (acknowledged === true) {
        show('success', 'Acknowledged', 'Reminders stopped',
          'You’ve acknowledged the active alerts in this notification.',
          'New alerts can still notify you.');
      } else if (acknowledged === false) {
        expired();
      } else {
        throw new Error('Invalid confirmation');
      }
    } catch {
      // The request may have succeeded. Check again before offering another confirmation.
      show('error', 'Connection error', 'Confirmation unavailable',
        'We couldn’t verify the acknowledgement.', 'Try again to check whether reminders are still active.');
    } finally {
      confirm.disabled = false;
      el('receipt-title').focus();
    }
  });
  check();
}

function timestamp(value) {
  if (!value) return '—';
  const time = document.createElement('time');
  time.dateTime = time.title = value;
  time.textContent = new Date(value).toLocaleString();
  return time;
}

function chip(value) {
  const badge = document.createElement('span');
  badge.className = 'chip';
  if (['ready', 'accepted', 'acknowledged', 'recovered', 'resolved'].includes(value)) badge.classList.add('good');
  if (['cooldown', 'expired'].includes(value)) badge.classList.add('warning');
  if (['failed', 'blocked'].includes(value)) badge.classList.add('danger');
  if (value === 'reminded') badge.classList.add('info');
  badge.textContent = value;
  return badge;
}

function rows(id, values, empty) {
  const body = el(id);
  const headers = body.closest('table').tHead.rows[0].cells;
  body.replaceChildren();
  if (!values.length) {
    const cell = body.insertRow().insertCell();
    cell.colSpan = headers.length;
    cell.textContent = empty;
    return;
  }
  for (const fields of values) {
    const row = body.insertRow();
    fields.forEach((value, i) => {
      const cell = row.insertCell();
      cell.dataset.label = headers[i].textContent;
      cell.append(value === 0 ? '0' : value || '—');
    });
  }
}

function dashboard() {
  el('dashboard').hidden = false;
  el('timezone').textContent = Intl.DateTimeFormat().resolvedOptions().timeZone || 'your local time zone';
  const filter = el('history-filter');
  const button = el('refresh');
  let events = [];
  let timer;

  function activity() {
    const visible = events.filter(event => !filter.value || event.receiver === filter.value);
    rows('events', visible.map(event => [
      timestamp(event.time), event.chain, event.receiver, chip(event.action), event.reason, event.count,
    ]), filter.value ? 'No recent events for this receiver.' : 'No recorded activity.');
  }

  function render(status) {
    const {pending_notifications: pending, pending_acknowledgements: unack, receivers} = status;
    const now = Date.now();
    const cooling = receiver => !receiver.blocked && Date.parse(receiver.next_retry) > now;
    const blocked = receivers.filter(receiver => receiver.blocked).length;
    const cooldown = receivers.filter(cooling).length;
    el('pending').textContent = pending;
    el('pending-note').textContent = pending ? 'Alerts pending a delivery attempt.' : 'No deliveries pending.';
    el('unack').textContent = unack;
    el('unack-note').textContent = unack ? 'Acknowledge from the notification.' : 'No acknowledgements pending.';
    el('cool').textContent = blocked + cooldown;
    el('cool-note').textContent = blocked + cooldown ? `${cooldown} in cooldown · ${blocked} blocked` :
      receivers.length ? 'All receivers available.' : 'No receiver activity yet.';

    el('destinations').textContent = `${receivers.length} destination${receivers.length === 1 ? '' : 's'}`;
    rows('receivers', receivers.map(receiver => [
      receiver.receiver, chip(receiver.blocked ? 'blocked' : cooling(receiver) ? 'cooldown' : 'ready'),
      receiver.consecutive_failures, timestamp(receiver.last_success), timestamp(receiver.next_retry), receiver.reason,
    ]), 'No receiver activity yet.');

    events = status.history;
    const selected = filter.value;
    const names = new Set([...receivers, ...events].map(item => item.receiver).filter(Boolean));
    if (selected) names.add(selected);
    const sorted = Array.from(names).sort();
    if (filter.length !== sorted.length + 1 || sorted.some((name, i) => filter.options[i + 1].value !== name)) {
      filter.replaceChildren(new Option('All receivers', ''), ...sorted.map(name => new Option(name, name)));
      filter.value = selected;
    }
    activity();
  }

  async function refresh() {
    clearTimeout(timer);
    button.disabled = true;
    try {
      render(await api('status'));
      el('unavailable').hidden = true;
      el('journal').hidden = false;
      el('updated').textContent = 'Updated ' + new Date().toLocaleTimeString() + ' · Refreshes every 15 seconds';
    } catch (error) {
      el('journal').hidden = true;
      el('unavailable').hidden = false;
      el('view-status').hidden = !error.cluster;
      el('problem').textContent = error.cluster ? 'Delivery history is disabled' : 'Journal unavailable';
      el('explanation').textContent = error.cluster ? 'Persistent delivery requires single-instance mode.' :
        'The delivery journal could not be read. Refresh to try again.';
      el('updated').textContent = el('problem').textContent + ' · Retrying in 15 seconds';
    } finally {
      button.disabled = false;
      timer = setTimeout(refresh, 15000);
    }
  }

  filter.addEventListener('change', activity);
  button.addEventListener('click', refresh);
  refresh();
}

if (location.pathname.endsWith('/ack')) receipt();
else dashboard();

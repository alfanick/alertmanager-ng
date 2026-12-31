// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0
import { defaults, eventRange, explore, preferences, source } from './grafana.mjs';

const key = 'alertmanager-ng.grafana:' + location.pathname;
const api = 'ng/api/grafana';
let override;
try { override = JSON.parse(localStorage.getItem(key)); } catch {}
const config = fetch(api, { signal: AbortSignal.timeout(4000) })
    .then(res => res.ok ? res.json() : defaults)
    .then(server => ({ ...defaults, ...server }))
    .catch(() => defaults);

function current(server) {
    try { return preferences(server, override); } catch { return server; }
}

function anchor(href, label) {
    const link = document.createElement('a');
    link.target = '_blank';
    link.rel = 'noopener noreferrer';
    link.href = href;
    link.textContent = label;
    return link;
}

const snapshots = new Map();

// A group's thumbnail and the expanded alert share the same in-flight fetch.
// Browser object URLs belong to elements and are released on disconnection.
function imageFor(path, refresh) {
    const previous = snapshots.get(path);
    if (previous?.until > Date.now()) return previous.promise;
    if (snapshots.size >= 64) snapshots.delete(snapshots.keys().next().value);
    const entry = { until: Date.now() + refresh };
    entry.promise = fetch(path).then(async response => {
        if (!response.ok || response.headers.get('Content-Type') !== 'image/png') throw new Error();
        const from = Number(response.headers.get('X-Graph-From'));
        const to = Number(response.headers.get('X-Graph-To'));
        const captured = Number(response.headers.get('X-Graph-Captured'));
        if (!(from < to && captured > 0)) throw new Error();
        entry.until = Math.max(Date.now() + 60000, captured + refresh);
        return { blob: await response.blob(), from, to, captured };
    }).catch(() => {
        entry.until = Date.now() + 60000;
        return null;
    });
    snapshots.set(path, entry);
    return entry.promise;
}

const visible = new IntersectionObserver(entries => {
    for (const entry of entries) {
        if (entry.isIntersecting) {
            visible.unobserve(entry.target);
            entry.target.load();
        }
    }
}, { rootMargin: '250px' });

class AlertElement extends HTMLElement {
    static observedAttributes = ['fingerprint', 'generator', 'start', 'updated', 'end', 'instance', 'variant'];

    attributeChangedCallback() {
        if (this.isConnected) this.connectedCallback();
    }

    async connectedCallback() {
        const version = this.version = Symbol();
        const settings = current(await config);
        if (!this.isConnected || this.version !== version) return;
        const origin = source(this.getAttribute('generator'), settings);
        const start = Number(this.getAttribute('start'));
        const fp = this.getAttribute('fingerprint');
        const range = eventRange(start, Number(this.getAttribute('updated')), Number(this.getAttribute('end')), settings.buffer);
        this.replaceChildren();
        this.settings = settings;
        this.range = range;
        this.origin = origin;
        this.path = `${api}/${fp}/${start}.png`;
        this.update();
    }

    href(range) {
        return this.settings.url && this.origin.expr
            ? explore(this.settings, this.origin.expr, range) : this.origin.href;
    }
}

customElements.define('ng-source', class extends AlertElement {
    update() {
        if (!this.origin) return;
        const link = anchor(this.href(this.range), this.origin.expr && this.settings.url ? 'Source · Grafana ↗' : 'Source ↗');
        link.className = 'btn btn-link';
        this.replaceChildren(link);
        const version = this.version;
        if (this.settings.images && this.origin.expr) {
            snapshots.get(this.path)?.promise.then(image => {
                if (image && version === this.version) link.href = this.href(image);
            });
        }
    }
});

function timestamp(ms) {
    return new Date(ms).toISOString().slice(11, 16);
}

customElements.define('ng-graph', class extends AlertElement {
    disconnectedCallback() {
        visible.unobserve(this);
        if (this.objectURL) URL.revokeObjectURL(this.objectURL);
    }

    update() {
        this.disconnectedCallback();
        if (!this.settings.images || !this.origin?.expr) return;
        this.placeholder('Loading graph…');
        visible.observe(this);
    }

    placeholder(label) {
        const wrapper = document.createElement('span');
        const frame = document.createElement('span');
        frame.className = 'ng-graph-frame';
        frame.textContent = label;
        const caption = document.createElement('span');
        caption.setAttribute('aria-hidden', 'true');
        caption.textContent = '\u00a0';
        wrapper.append(frame, caption);
        this.replaceChildren(wrapper);
    }

    async load() {
        if (!this.isConnected || !this.origin?.expr || !this.settings.images) return;
        const version = this.version;
        const image = await imageFor(this.path, this.settings.refresh);
        if (!this.isConnected || this.version !== version) return;
        if (!image) {
            this.placeholder('Graph unavailable');
            return;
        }
        const { blob, from, to, captured } = image;
        const group = this.getAttribute('variant') === 'group';
        const instance = this.getAttribute('instance');
        const href = this.href(image);
        const wrapper = group ? document.createElement('span') : anchor(href, '');
        const frame = document.createElement('span');
        frame.className = 'ng-graph-frame';
        const img = document.createElement('img');
        img.alt = '';
        img.src = this.objectURL = URL.createObjectURL(blob);
        img.onerror = () => this.placeholder('Graph unavailable');
        const width = to - from;
        const percent = delta => Math.min(100, Math.max(0, 100 * delta / width)) + '%';
        frame.style.setProperty('--before', percent(Number(this.getAttribute('start')) - from));
        frame.style.setProperty('--after', percent(this.settings.buffer));
        frame.append(img);
        const caption = document.createElement('span');
        const multiDay = new Date(from).toISOString().slice(0,10) !== new Date(to).toISOString().slice(0,10);
        const label = ms => multiDay ? new Date(ms).toISOString().slice(5,16).replace('T',' ') : timestamp(ms);
        caption.textContent = (group && instance ? instance + ' · ' : '') + label(from) + '–' + label(to) + ' UTC';
        wrapper.title = 'Grafana snapshot · ' + new Date(captured).toISOString();
        if (!group) wrapper.setAttribute('aria-label', 'Open alert graph in Grafana · ' + caption.textContent);
        wrapper.append(frame, caption);
        this.replaceChildren(wrapper);
        const link = this.closest('.ng-alert')?.querySelector('ng-source a');
        if (link) link.href = href;
    }
});

customElements.define('ng-graph-settings', class extends HTMLElement {
    async connectedCallback() {
        const server = await config;
        const active = current(server);
        this.innerHTML = `<form>
            <label>Grafana URL<input class="form-control" type="url" name="url" autocomplete="off" placeholder="https://grafana.example.org"></label>
            <label>Prometheus data source UID<input class="form-control" name="uid" autocomplete="off" maxlength="40"></label>
            <span class="ng-meta">Clear the URL to use Prometheus. Links open in a new tab.</span>
            <label class="ng-show-images"><input type="checkbox" name="images"> Show cached alert graphs</label>
            <p class="ng-meta" data-note></p>
            <div class="ng-settings-buttons">
                <button type="submit" class="btn btn-primary">Save Grafana settings</button>
                <button type="button" class="btn btn-outline-secondary">Use server defaults</button>
                <span role="status" aria-live="polite"></span>
            </div></form>`;
        const form = this.querySelector('form');
        const { url, uid, images } = form.elements;
        const status = form.querySelector('[role=status]');
        const note = form.querySelector('[data-note]');
        const sync = () => {
            images.disabled = !server.images || url.value.replace(/\/+$/, '') !== server.url || uid.value.trim() !== server.uid;
            note.textContent = !server.images ? 'The server has no image renderer configured.' :
                images.disabled ? 'Images are available for the server’s configured Grafana data source only.' :
                'Images use a fixed event window. Reopening an alert reuses the cached graph.';
        };
        const fill = values => {
            url.value = values.url;
            uid.value = values.uid;
            images.checked = !!values.images;
            sync();
        };
        fill(active);
        form.oninput = () => { sync(); status.textContent = ''; };
        const save = values => {
            try {
                const result = preferences(server, values);
                override = values && { url: result.url, uid: result.uid, images: result.images };
                fill(result);
                try {
                    if (override) localStorage.setItem(key, JSON.stringify(override));
                    else localStorage.removeItem(key);
                    status.textContent = 'Saved in this browser.';
                } catch { status.textContent = 'Saved for this page only. Browser storage is unavailable.'; }
            } catch (error) {
                status.textContent = error.message;
            }
        };
        form.onsubmit = event => {
            event.preventDefault();
            save({ url: url.value.trim(), uid: uid.value.trim(), images: images.checked });
        };
        form.querySelector('button[type=button]').onclick = () => save(null);
    }
});

window.addEventListener('storage', event => {
    if (event.key !== key && event.key !== null) return;
    try { override = JSON.parse(event.newValue); } catch { return; }
    document.querySelectorAll('ng-source,ng-graph,ng-graph-settings').forEach(el => el.connectedCallback());
});

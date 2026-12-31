// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0

export const defaults = {
    url: '', uid: '', prometheus: '', images: false,
    buffer: 5 * 60000, refresh: 15 * 60000,
};

export function baseURL(value) {
    if (!value) return '';
    const url = new URL(value);
    const loopback = ['localhost', '127.0.0.1', '[::1]'].includes(url.hostname);
    if ((url.protocol !== 'https:' && !(loopback && url.protocol === 'http:')) ||
        url.username || url.password || /[?#\\]/.test(value)) {
        throw new Error('Use HTTPS without credentials, query or fragment.');
    }
    return url.href.replace(/\/+$/, '');
}

export function preferences(server, override) {
    if (!override) return server;
    const url = baseURL(override.url);
    const uid = String(override.uid || '').trim();
    if (url && !/^[a-zA-Z0-9_-]{1,40}$/.test(uid)) {
        throw new Error('Enter the Prometheus data source UID.');
    }
    // Browser overrides may change links only. They never redirect the
    // renderer or pair an image with a different data source.
    const images = server.images && override.images && !!url && url === server.url && uid === server.uid;
    return { ...server, url, uid, images };
}

export function source(generator, settings) {
    let url;
    try { url = new URL(generator); } catch { return null; }
    if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password) return null;
    const [expr, extra] = url.searchParams.getAll('g0.expr');
    const page = url.pathname.split('/').pop();
    if (!expr?.trim() || extra !== undefined || !['graph','query'].includes(page)) {
        return { href: url.href };
    }
    const href = settings.prometheus ? `${settings.prometheus}/${page}${url.search}${url.hash}` : url.href;
    return { href, expr };
}

export function eventRange(start, updated, end, buffer, now = Date.now()) {
    // A firing alert's endsAt is a future renewal deadline.
    const last = end >= start && end <= now ? end : Math.max(start, updated);
    return { from: start - buffer, to: last + buffer };
}

export function explore(settings, expr, range) {
    const { url, uid } = settings;
    const pane = {
        datasource: uid,
        queries: [{
            refId: 'A', expr, range: true, instant: false, editorMode: 'code',
            datasource: { type: 'prometheus', uid },
        }],
        range: { from: String(range.from), to: String(range.to) },
    };
    return url + '/explore?' + new URLSearchParams({
        schemaVersion: '1', panes: JSON.stringify({ a: pane }),
    });
}

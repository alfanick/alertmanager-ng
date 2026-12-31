// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0
import assert from 'node:assert/strict';
import test from 'node:test';
import { baseURL, defaults, eventRange, explore, preferences, source } from '../../src/grafana.mjs';

const settings = {
    ...defaults, url: 'https://grafana.example.org/charts', uid: 'metrics-production',
    prometheus: 'https://prometheus.example.org/metrics', images: true,
};

test('browser overrides only change links and can disable images', () => {
    assert.equal(preferences(settings, null), settings);
    assert.deepEqual(preferences(settings, { ...settings, url: settings.url + '///' }), settings);
    assert.equal(preferences(settings, { ...settings, images: false }).images, false);
    assert.equal(preferences(settings, { ...settings, uid: 'other' }).images, false);
    assert.equal(preferences(settings, { ...settings, url: 'https://other.example.org' }).images, false);
    assert.equal(preferences(defaults, settings).images, false);
    const disabled = preferences(settings, { url: '', uid: '', images: true });
    assert.equal(disabled.images, false);
    assert.equal(disabled.prometheus, settings.prometheus);
    assert.throws(() => preferences(defaults, { url: 'https://grafana.example.org', uid: '../other' }));
    assert.throws(() => preferences(defaults, { url: 'https://grafana.example.org', uid: '' }));
    assert.equal(baseURL('http://127.0.0.1:3000/'), 'http://127.0.0.1:3000');
    for (const bad of ['javascript:1', 'http://example.org', 'https://user:pass@example.org', '//example.org', 'https://example.org?token=secret', 'https://example.org/#id']) {
        assert.throws(() => baseURL(bad));
    }
});

test('Prometheus query and graph links preserve encoded operators, spaces, and annotations', () => {
    const expr = 'rate(api_requests_total{status=~"5..",path="a+b & 20%"}[5m]) > 1';
    const query = new URLSearchParams({ 'g0.expr': expr, 'g0.tab': '1' });
    for (const page of ['graph', 'query']) {
        const path = '/' + page + '?' + query + '#section';
        const raw = 'http://container.invalid:9090/prometheus' + path;
        assert.deepEqual(source(raw, settings), { href: settings.prometheus + path, expr });
        assert.deepEqual(source(raw, defaults), { href: raw, expr });
    }
    const url = new URL(explore(settings, expr, { from: 1000, to: 2000 }));
    assert.equal(url.origin + url.pathname, settings.url + '/explore');
    assert.equal(url.searchParams.get('schemaVersion'), '1');
    const { a } = JSON.parse(url.searchParams.get('panes'));
    assert.equal(a.datasource, settings.uid);
    assert.deepEqual(a.range, { from: '1000', to: '2000' });
    assert.deepEqual(a.queries, [{
        refId: 'A', expr, range: true, instant: false, editorMode: 'code',
        datasource: { type: 'prometheus', uid: settings.uid },
    }]);
});

test('other generators keep their own safe destinations', () => {
    for (const path of ['d/dashboard?g0.expr=up', 'graph?g0.expr=up&g0.expr=bad', 'query?g0.expr=', 'org/123']) {
        const href = 'https://example.org/' + path;
        assert.deepEqual(source(href, settings), { href });
    }
    for (const bad of ['', null, '/graph', 'data:text/html,hi', 'javascript:1', 'file:///path', 'https://user:pass@host/']) {
        assert.equal(source(bad, settings), null);
    }
});

test('the event range follows observations, ignores lease renewal and freezes on resolution', () => {
    assert.deepEqual(eventRange(100, 160, 300, 10, 170), { from: 90, to: 170 });
    assert.deepEqual(eventRange(100, 160, 420, 10, 290), { from: 90, to: 170 });
    assert.deepEqual(eventRange(100, 160, 180, 10, 200), { from: 90, to: 190 });
    assert.deepEqual(eventRange(100, 0, 0, 10, 200), { from: 90, to: 110 });
});

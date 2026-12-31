// Modified by Alertmanager NG for shared navigation and appearance.
import '@mantine/core/styles.layer.css';
import '@mantine/code-highlight/styles.layer.css';

import { Suspense, useEffect, useSyncExternalStore } from 'react';

import { TransportProvider } from '@connectrpc/connect-query';
import { CodeHighlightAdapterProvider, createHighlightJsAdapter } from '@mantine/code-highlight';
import { MantineProvider } from '@mantine/core';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import hljs from 'highlight.js/lib/core';
import yamlLang from 'highlight.js/lib/languages/yaml';
import { HashRouter, Route, Routes, useLocation } from 'react-router-dom';

import ErrorBoundary from './components/ErrorBoundary';
import { Header } from './components/Header';
import { apiTransport } from './data/connect';
import { ConfigPage } from './pages/Config.page';
import { StatusPage } from './pages/Status.page';
import { theme } from './theme';

import './highlightjs.css';
import './status.css';

hljs.registerLanguage('yaml', yamlLang);
const highlightJsAdapter = createHighlightJsAdapter(hljs);
const queryClient = new QueryClient();

function observeAppearance(onChange: () => void) {
  const observer = new MutationObserver(onChange);
  observer.observe(document.documentElement, { attributeFilter: ['data-theme'] });
  return () => observer.disconnect();
}

// Preserve the original hash verbatim. Alert filters and silence matchers may
// contain encoded quotes, regexes, slashes, and repeated query parameters.
export function operationalURL(current: URL) {
  const target = new URL('../', current);
  target.search = current.search;
  target.hash = /^#\/(alerts|silences)(?:[/?]|$)/.test(current.hash) ? current.hash : '#/alerts';
  return target.href;
}

function OperationalRedirect() {
  const { pathname } = useLocation();
  const target = operationalURL(new URL(window.location.href));
  useEffect(() => {
    if (target !== window.location.href) window.location.replace(target);
  }, [target]);

  return <a href={target}>Open {pathname.startsWith('/silences') ? 'silences' : 'alerts'}</a>;
}

function StatusView({ section }: { section: 'status' | 'config' }) {
  return (
    <>
      <Header section={section} />
      <main id="main" tabIndex={-1}>
        <ErrorBoundary>
          <Suspense
            fallback={
              <p role="status">Loading {section === 'config' ? 'configuration' : 'status'}…</p>
            }
          >
            {section === 'config' ? <ConfigPage /> : <StatusPage />}
          </Suspense>
        </ErrorBoundary>
      </main>
    </>
  );
}

export default function App() {
  const scheme = useSyncExternalStore(observeAppearance, () =>
    document.documentElement.dataset.theme === 'dark' ? 'dark' : 'light'
  );
  return (
    <HashRouter>
      <MantineProvider theme={theme} forceColorScheme={scheme}>
        <CodeHighlightAdapterProvider adapter={highlightJsAdapter}>
          <QueryClientProvider client={queryClient}>
            <TransportProvider transport={apiTransport}>
              <Routes>
                <Route path="/status" element={<StatusView section="status" />} />
                <Route path="/config" element={<StatusView section="config" />} />
                <Route path="*" element={<OperationalRedirect />} />
              </Routes>
            </TransportProvider>
          </QueryClientProvider>
        </CodeHighlightAdapterProvider>
      </MantineProvider>
    </HashRouter>
  );
}

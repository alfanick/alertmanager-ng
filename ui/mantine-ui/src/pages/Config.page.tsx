// Modified by Alertmanager NG for the active configuration view.
import { CodeHighlight } from '@mantine/code-highlight';
import { useClipboard } from '@mantine/hooks';

import { useStatus } from '@/data/status';

export function ConfigPage() {
  const { data } = useStatus();
  const clipboard = useClipboard();
  const yaml = data.config.original;
  return (
    <section className="status-panel status-config">
      <div>
        <h2>YAML</h2>
        <button
          type="button"
          disabled={!yaml}
          onClick={() => clipboard.copy(yaml)}
          aria-live="polite"
        >
          {clipboard.copied ? 'Copied' : 'Copy'}
        </button>
      </div>
      {clipboard.error && (
        <p role="alert">Clipboard unavailable. Select the YAML and copy it manually.</p>
      )}
      {!yaml && <p>No configuration returned.</p>}
      {yaml && (
        <CodeHighlight
          language="yaml"
          code={yaml}
          withCopyButton={false}
          background="var(--tint)"
          radius="sm"
        />
      )}
    </section>
  );
}

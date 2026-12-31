// Modified by Alertmanager NG for the runtime, version and cluster summaries.
import { timestampDate } from '@bufbuild/protobuf/wkt';

import InfoPageCard from '@/components/InfoPageCard';
import { formatClusterState, useStatus } from '@/data/status';

export function StatusPage() {
  const { data } = useStatus();
  const { cluster, versionInfo } = data;
  const state = formatClusterState(cluster.state);
  const started = timestampDate(data.startTime).toISOString();
  const buildFields = [
    ['Alertmanager NG', import.meta.env.NG_VERSION],
    ['Upstream', versionInfo.version],
    ['Revision', versionInfo.revision],
    ['Branch', versionInfo.branch],
    ['Go version', versionInfo.goVersion],
    ['Build user', versionInfo.buildUser],
    ['Build date', versionInfo.buildDate],
  ];
  return (
    <>
      <div className="status-grid">
        <InfoPageCard title="Runtime" icon="clock">
          <tr>
            <th scope="row">Start time</th>
            <td>
              <time dateTime={started}>{started}</time>
            </td>
          </tr>
          <tr>
            <th scope="row">Cluster name</th>
            <td>{cluster.name || '—'}</td>
          </tr>
          <tr>
            <th scope="row">Cluster status</th>
            <td>
              <span className="status-chip" data-state={state}>
                {state}
              </span>
            </td>
          </tr>
          <tr>
            <th scope="row">Number of peers</th>
            <td>{cluster.peers.length}</td>
          </tr>
          <tr>
            <th scope="row">Delivery</th>
            <td>
              {state === 'ready' || state === 'settling' ? (
                'Journal disabled in cluster mode'
              ) : (
                <a href="../ng/delivery">Delivery journal →</a>
              )}
            </td>
          </tr>
        </InfoPageCard>
        <InfoPageCard title="Build information" icon="gear">
          {buildFields.map(([key, value]) => (
            <tr key={key}>
              <th scope="row">{key}</th>
              <td>{value || '—'}</td>
            </tr>
          ))}
        </InfoPageCard>
      </div>
      <section className="status-peers">
        <h2>Cluster peers</h2>
        {cluster.peers.length ? (
          <div className="status-panel">
            <table aria-label="Cluster peers">
              <thead>
                <tr>
                  <th scope="col">Peer name</th>
                  <th scope="col">Address</th>
                </tr>
              </thead>
              <tbody>
                {cluster.peers.map((peer) => (
                  <tr key={peer.name}>
                    <td>{peer.name}</td>
                    <td>{peer.address}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : (
          <p>
            {state === 'disabled'
              ? 'This instance runs with clustering disabled.'
              : 'No cluster peers reported.'}
          </p>
        )}
      </section>
    </>
  );
}

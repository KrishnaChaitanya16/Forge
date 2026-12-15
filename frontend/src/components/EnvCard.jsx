import StateBadge from './StateBadge';
import { deleteEnv } from '../api';
import { useMutation, useQueryClient } from '@tanstack/react-query';

function timeAgo(iso) {
  if (!iso) return '—';
  const diff = Date.now() - new Date(iso).getTime();
  if (diff < 60000) return `${Math.round(diff / 1000)}s ago`;
  if (diff < 3600000) return `${Math.round(diff / 60000)}m ago`;
  return `${Math.round(diff / 3600000)}h ago`;
}

export default function EnvCard({ env }) {
  const qc = useQueryClient();
  const { spec = {}, status = {}, metadata = {} } = env;
  const name = metadata.name || '—';

  const del = useMutation({
    mutationFn: () => deleteEnv(name),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['envs'] }),
  });

  const drift = status.drift;
  const stale = drift?.stale;
  const behind = drift?.commitsBehind ?? 0;

  return (
    <div style={{
      background: 'var(--surface)',
      border: '1px solid var(--border)',
      borderRadius: 10,
      padding: '16px 18px',
      display: 'flex',
      flexDirection: 'column',
      gap: 12,
      transition: 'border-color .15s',
    }}
    onMouseEnter={e => e.currentTarget.style.borderColor = 'var(--border2)'}
    onMouseLeave={e => e.currentTarget.style.borderColor = 'var(--border)'}
    >
      {/* Header */}
      <div style={{ display: 'flex', alignItems: 'flex-start', justifyContent: 'space-between', gap: 8 }}>
        <div>
          <div style={{ fontWeight: 600, fontSize: 15, fontFamily: 'var(--mono)', marginBottom: 3 }}>
            {name}
          </div>
          <div style={{ color: 'var(--muted)', fontSize: 12 }}>
            {spec.repository || '—'} &nbsp;·&nbsp; PR #{spec.pullRequest || '—'} &nbsp;·&nbsp; @{spec.owner || '—'}
          </div>
        </div>
        <StateBadge state={status.lifecycleState} />
      </div>

      {/* Meta row */}
      <div style={{ display: 'flex', gap: 16, flexWrap: 'wrap' }}>
        <Meta label="Image" value={spec.image ? `${spec.image.repository}:${spec.image.tag}` : null} mono />
        <Meta label="Priority" value={spec.lifecycle?.priority || 'normal'} />
        <Meta label="Last activity" value={timeAgo(status.lastActivityAt)} />
        {status.expiresAt && (
          <Meta label="Expires" value={new Date(status.expiresAt).toLocaleString()} />
        )}
      </div>

      {/* Drift */}
      {drift && (
        <div style={{
          display: 'flex', alignItems: 'center', gap: 8,
          padding: '7px 10px', borderRadius: 6,
          background: stale ? 'var(--red-dim)' : 'var(--green-dim)',
          border: `1px solid ${stale ? '#ef444422' : '#22c55e22'}`,
          fontSize: 12,
        }}>
          <span style={{ color: stale ? 'var(--red)' : 'var(--green)', fontSize: 14 }}>
            {stale ? '⚠' : '✓'}
          </span>
          <span style={{ color: stale ? 'var(--red)' : 'var(--green)', fontWeight: 500 }}>
            {stale ? `Stale — ${behind} commits behind base` : `Up to date (${behind} commits behind)`}
          </span>
          {drift.policy && (
            <span style={{ color: 'var(--muted)', marginLeft: 'auto' }}>policy: {drift.policy}</span>
          )}
        </div>
      )}

      {/* Footer */}
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
        {status.previewURL ? (
          <a href={`http://${status.previewURL}`} target="_blank" rel="noreferrer"
            style={{ fontSize: 12, fontFamily: 'var(--mono)', color: 'var(--accent)' }}>
            {status.previewURL} ↗
          </a>
        ) : (
          <span style={{ fontSize: 12, color: 'var(--muted)' }}>no preview URL yet</span>
        )}
        <button
          onClick={() => del.mutate()}
          disabled={del.isPending}
          style={{
            background: 'transparent', border: '1px solid var(--border2)',
            color: del.isPending ? 'var(--muted)' : 'var(--red)',
            padding: '4px 10px', borderRadius: 5, fontSize: 11,
            transition: 'all .15s',
          }}
        >
          {del.isPending ? 'Deleting…' : 'Delete'}
        </button>
      </div>

      {status.message && (
        <div style={{ fontSize: 11, color: 'var(--muted)', fontStyle: 'italic' }}>
          {status.message}
        </div>
      )}
    </div>
  );
}

function Meta({ label, value, mono }) {
  return (
    <div>
      <div style={{ fontSize: 10, color: 'var(--muted)', textTransform: 'uppercase', letterSpacing: '.06em', marginBottom: 2 }}>
        {label}
      </div>
      <div style={{ fontSize: 12, fontFamily: mono ? 'var(--mono)' : 'inherit', color: 'var(--muted2)' }}>
        {value || '—'}
      </div>
    </div>
  );
}

import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { fetchEnvs } from './api';
import StateBadge from './components/StateBadge';
import EnvCard from './components/EnvCard';
import HealthBar from './components/HealthBar';
import CreateModal from './components/CreateModal';

const STATES = ['ACTIVE','PROVISIONING','RESTORING','WARM_HIBERNATED','DEEP_HIBERNATED','TERMINATED','PROVISIONING_FAILED','RESTORATION_FAILED'];

function Logo() {
  return (
    <svg width="28" height="28" viewBox="0 0 28 28" fill="none">
      <polygon points="14,2 25,8 25,20 14,26 3,20 3,8"
        stroke="#6366f1" strokeWidth="1.8" fill="rgba(99,102,241,.08)" />
      <circle cx="14" cy="14" r="4" fill="#6366f1" />
      <circle cx="14" cy="5" r="2" fill="#818cf8" />
      <circle cx="22.5" cy="19.5" r="2" fill="#818cf8" />
      <circle cx="5.5" cy="19.5" r="2" fill="#818cf8" />
    </svg>
  );
}

function StatCard({ label, value, color }) {
  return (
    <div style={{
      background: 'var(--surface)', border: '1px solid var(--border)',
      borderRadius: 10, padding: '16px 20px', flex: '1 1 120px',
    }}>
      <div style={{ fontSize: 11, color: 'var(--muted)', textTransform: 'uppercase', letterSpacing: '.06em', marginBottom: 6 }}>
        {label}
      </div>
      <div style={{ fontSize: 32, fontWeight: 700, color: color || 'var(--text)' }}>
        {value}
      </div>
    </div>
  );
}

export default function App() {
  const [modal, setModal] = useState(false);
  const [filter, setFilter] = useState('all');
  const [view, setView] = useState('cards');
  const qc = useQueryClient();

  const { data: envs = [], isLoading, isError, dataUpdatedAt } = useQuery({
    queryKey: ['envs'],
    queryFn: fetchEnvs,
    refetchInterval: 5000,
    retry: false,
  });

  const filtered = filter === 'all' ? envs : envs.filter(e => e.status?.lifecycleState === filter);

  const counts = {
    total: envs.length,
    active: envs.filter(e => e.status?.lifecycleState === 'ACTIVE').length,
    hibernated: envs.filter(e => ['WARM_HIBERNATED','DEEP_HIBERNATED'].includes(e.status?.lifecycleState)).length,
    provisioning: envs.filter(e => ['PROVISIONING','RESTORING'].includes(e.status?.lifecycleState)).length,
    failed: envs.filter(e => e.status?.lifecycleState?.includes('FAILED')).length,
    stale: envs.filter(e => e.status?.drift?.stale).length,
  };

  const lastUpdated = dataUpdatedAt ? new Date(dataUpdatedAt).toLocaleTimeString() : '—';

  return (
    <div style={{ minHeight: '100vh', display: 'flex', flexDirection: 'column' }}>
      {/* Nav */}
      <nav style={{
        display: 'flex', alignItems: 'center', gap: 12,
        padding: '0 24px', height: 56,
        background: 'var(--bg2)', borderBottom: '1px solid var(--border)',
        position: 'sticky', top: 0, zIndex: 10,
      }}>
        <Logo />
        <span style={{ fontWeight: 700, fontSize: 17, letterSpacing: '-.01em' }}>Forge</span>
        <span style={{
          marginLeft: 4, padding: '2px 8px', borderRadius: 5,
          background: 'var(--accent-dim)', color: 'var(--accent)',
          fontSize: 11, fontWeight: 600,
        }}>Preview Environments</span>

        <div style={{ marginLeft: 'auto', display: 'flex', alignItems: 'center', gap: 12 }}>
          <span style={{ fontSize: 11, color: 'var(--muted)' }}>
            Updated {lastUpdated}
          </span>
          <button
            onClick={() => qc.invalidateQueries({ queryKey: ['envs'] })}
            style={{
              background: 'transparent', border: '1px solid var(--border2)',
              color: 'var(--muted2)', padding: '5px 10px', borderRadius: 6, fontSize: 12,
            }}
          >⟳ Refresh</button>
          <button
            onClick={() => setModal(true)}
            style={{
              background: 'var(--accent)', border: 'none',
              color: 'white', padding: '7px 16px', borderRadius: 7, fontSize: 13, fontWeight: 500,
            }}
          >+ New Environment</button>
        </div>
      </nav>

      <main style={{ padding: '24px', maxWidth: 1200, margin: '0 auto', width: '100%', flex: 1 }}>
        {/* Health */}
        <Section title="Service Health">
          <HealthBar />
        </Section>

        {/* Stats */}
        <Section title="Overview">
          <div style={{ display: 'flex', gap: 12, flexWrap: 'wrap' }}>
            <StatCard label="Total"       value={counts.total}       />
            <StatCard label="Active"      value={counts.active}      color="var(--green)"  />
            <StatCard label="Hibernated"  value={counts.hibernated}  color="var(--yellow)" />
            <StatCard label="Provisioning"value={counts.provisioning}color="var(--blue)"   />
            <StatCard label="Failed"      value={counts.failed}      color="var(--red)"    />
            <StatCard label="Stale"       value={counts.stale}       color="var(--orange)" />
          </div>
        </Section>

        {/* Environments */}
        <Section
          title="Environments"
          right={
            <div style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
              {/* Filter pills */}
              <div style={{ display: 'flex', gap: 4 }}>
                {['all', ...STATES].map(s => (
                  <button key={s} onClick={() => setFilter(s)} style={{
                    padding: '3px 10px', borderRadius: 999, fontSize: 11, fontWeight: 500,
                    border: '1px solid var(--border2)',
                    background: filter === s ? 'var(--accent)' : 'transparent',
                    color: filter === s ? 'white' : 'var(--muted)',
                    cursor: 'pointer',
                  }}>
                    {s === 'all' ? 'All' : s.replace(/_/g, ' ')}
                  </button>
                ))}
              </div>
              {/* View toggle */}
              <div style={{ display: 'flex', gap: 2, background: 'var(--surface)', borderRadius: 6, padding: 2, border: '1px solid var(--border)' }}>
                {[['cards','⊞'],['table','≡']].map(([v, icon]) => (
                  <button key={v} onClick={() => setView(v)} style={{
                    padding: '3px 8px', borderRadius: 4, fontSize: 14, border: 'none',
                    background: view === v ? 'var(--border2)' : 'transparent',
                    color: view === v ? 'var(--text)' : 'var(--muted)',
                  }}>{icon}</button>
                ))}
              </div>
            </div>
          }
        >
          {isError && (
            <div style={{ padding: '32px', textAlign: 'center', color: 'var(--red)', background: 'var(--red-dim)', borderRadius: 10, border: '1px solid #ef444422' }}>
              Cannot reach Forge API at <code>localhost:8080</code>. <br/>
              <span style={{ color: 'var(--muted)', fontSize: 12 }}>Run: kubectl port-forward svc/forge-api 8080:8080 -n forge-system</span>
            </div>
          )}
          {isLoading && (
            <div style={{ padding: '48px', textAlign: 'center', color: 'var(--muted)' }}>Loading environments…</div>
          )}
          {!isLoading && !isError && filtered.length === 0 && (
            <div style={{ padding: '48px', textAlign: 'center', color: 'var(--muted)', background: 'var(--surface)', borderRadius: 10, border: '1px solid var(--border)' }}>
              No environments {filter !== 'all' ? `in state "${filter.replace(/_/g,' ')}"` : 'yet'}.<br/>
              <span style={{ fontSize: 12 }}>Click <strong style={{ color: 'var(--accent)' }}>+ New Environment</strong> to create one.</span>
            </div>
          )}
          {!isLoading && !isError && filtered.length > 0 && view === 'cards' && (
            <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(380px, 1fr))', gap: 14 }}>
              {filtered.map(env => <EnvCard key={env.metadata?.name} env={env} />)}
            </div>
          )}
          {!isLoading && !isError && filtered.length > 0 && view === 'table' && (
            <EnvTable envs={filtered} />
          )}
        </Section>
      </main>

      {modal && <CreateModal onClose={() => setModal(false)} />}

      <style>{`
        @keyframes pulse { 0%,100%{opacity:1} 50%{opacity:.35} }
      `}</style>
    </div>
  );
}

function Section({ title, children, right }) {
  return (
    <div style={{ marginBottom: 28 }}>
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: 12 }}>
        <h2 style={{ fontSize: 11, textTransform: 'uppercase', letterSpacing: '.08em', color: 'var(--muted)', fontWeight: 600 }}>
          {title}
        </h2>
        {right}
      </div>
      {children}
    </div>
  );
}

function EnvTable({ envs }) {
  return (
    <div style={{ background: 'var(--surface)', border: '1px solid var(--border)', borderRadius: 10, overflow: 'hidden' }}>
      <table style={{ width: '100%', borderCollapse: 'collapse' }}>
        <thead>
          <tr style={{ borderBottom: '1px solid var(--border)' }}>
            {['Name','Repo / PR','State','Priority','Drift','Preview URL','Last Activity'].map(h => (
              <th key={h} style={{ padding: '10px 14px', textAlign: 'left', fontSize: 11, textTransform: 'uppercase', letterSpacing: '.05em', color: 'var(--muted)', fontWeight: 600 }}>{h}</th>
            ))}
          </tr>
        </thead>
        <tbody>
          {envs.map(env => {
            const { spec = {}, status = {}, metadata = {} } = env;
            const drift = status.drift;
            return (
              <tr key={metadata.name} style={{ borderBottom: '1px solid var(--border)' }}>
                <td style={{ padding: '10px 14px', fontFamily: 'JetBrains Mono', fontSize: 13, fontWeight: 500 }}>{metadata.name}</td>
                <td style={{ padding: '10px 14px', color: 'var(--muted2)', fontSize: 13 }}>{spec.repository} / #{spec.pullRequest}</td>
                <td style={{ padding: '10px 14px' }}><StateBadge state={status.lifecycleState} /></td>
                <td style={{ padding: '10px 14px', color: 'var(--muted2)', fontSize: 12 }}>{spec.lifecycle?.priority || 'normal'}</td>
                <td style={{ padding: '10px 14px', fontSize: 12 }}>
                  {drift ? (
                    <span style={{ color: drift.stale ? 'var(--red)' : 'var(--green)' }}>
                      {drift.stale ? '⚠ stale' : `✓ ${drift.commitsBehind || 0} behind`}
                    </span>
                  ) : <span style={{ color: 'var(--muted)' }}>—</span>}
                </td>
                <td style={{ padding: '10px 14px', fontSize: 12 }}>
                  {status.previewURL
                    ? <a href={`http://${status.previewURL}`} target="_blank" rel="noreferrer" style={{ fontFamily: 'JetBrains Mono', color: 'var(--accent)' }}>{status.previewURL}</a>
                    : <span style={{ color: 'var(--muted)' }}>—</span>}
                </td>
                <td style={{ padding: '10px 14px', color: 'var(--muted)', fontSize: 12 }}>
                  {status.lastActivityAt ? new Date(status.lastActivityAt).toLocaleTimeString() : '—'}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

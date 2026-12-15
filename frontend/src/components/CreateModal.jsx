import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { createEnv } from '../api';

export default function CreateModal({ onClose }) {
  const qc = useQueryClient();
  const [form, setForm] = useState({
    repo: 'payments', pr: '42', owner: 'dev',
    image: 'nginx', tag: 'latest', priority: 'normal', policy: 'warn',
  });
  const [err, setErr] = useState('');

  const mut = useMutation({
    mutationFn: () => createEnv({
      metadata: { name: `${form.repo}-pr-${form.pr}` },
      spec: {
        repository: form.repo,
        pullRequest: parseInt(form.pr),
        owner: form.owner,
        image: { repository: form.image, tag: form.tag, port: 8080 },
        lifecycle: { priority: form.priority },
        drift: { policy: form.policy },
      },
    }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['envs'] }); onClose(); },
    onError: (e) => setErr(e.response?.data || e.message),
  });

  const set = (k) => (e) => setForm(f => ({ ...f, [k]: e.target.value }));

  return (
    <div style={{
      position: 'fixed', inset: 0, background: 'rgba(0,0,0,.7)',
      display: 'flex', alignItems: 'center', justifyContent: 'center',
      zIndex: 100, backdropFilter: 'blur(4px)',
    }} onClick={e => e.target === e.currentTarget && onClose()}>
      <div style={{
        background: 'var(--surface)', border: '1px solid var(--border2)',
        borderRadius: 12, padding: 28, width: 440, maxWidth: '95vw',
      }}>
        <div style={{ display: 'flex', justifyContent: 'space-between', marginBottom: 20 }}>
          <h2 style={{ fontSize: 16, fontWeight: 600 }}>Create Environment</h2>
          <button onClick={onClose} style={{ background: 'none', border: 'none', color: 'var(--muted)', fontSize: 20 }}>×</button>
        </div>

        <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
          <Row label="Repository" value={form.repo} onChange={set('repo')} placeholder="payments" />
          <Row label="PR Number" value={form.pr} onChange={set('pr')} placeholder="42" type="number" />
          <Row label="GitHub Owner" value={form.owner} onChange={set('owner')} placeholder="github-login" />
          <Row label="Image Repository" value={form.image} onChange={set('image')} placeholder="nginx" mono />
          <Row label="Image Tag" value={form.tag} onChange={set('tag')} placeholder="pr-42-abc123" mono />

          <div style={{ display: 'flex', gap: 12 }}>
            <div style={{ flex: 1 }}>
              <Label>Priority</Label>
              <Select value={form.priority} onChange={set('priority')}>
                {['pinned','high','normal','low'].map(v => <option key={v} value={v}>{v}</option>)}
              </Select>
            </div>
            <div style={{ flex: 1 }}>
              <Label>Drift Policy</Label>
              <Select value={form.policy} onChange={set('policy')}>
                {['warn','auto-rebuild','block','off'].map(v => <option key={v} value={v}>{v}</option>)}
              </Select>
            </div>
          </div>
        </div>

        {err && (
          <div style={{ marginTop: 12, padding: '8px 12px', background: 'var(--red-dim)', border: '1px solid #ef444422', borderRadius: 6, fontSize: 12, color: 'var(--red)' }}>
            {err}
          </div>
        )}

        <div style={{ display: 'flex', gap: 10, marginTop: 20, justifyContent: 'flex-end' }}>
          <button onClick={onClose} style={{ padding: '8px 16px', borderRadius: 7, background: 'transparent', border: '1px solid var(--border2)', color: 'var(--muted2)', fontSize: 13 }}>
            Cancel
          </button>
          <button
            onClick={() => mut.mutate()}
            disabled={mut.isPending}
            style={{ padding: '8px 20px', borderRadius: 7, background: 'var(--accent)', border: 'none', color: 'white', fontSize: 13, fontWeight: 500 }}
          >
            {mut.isPending ? 'Creating…' : 'Create Environment'}
          </button>
        </div>
      </div>
    </div>
  );
}

function Label({ children }) {
  return <div style={{ fontSize: 11, color: 'var(--muted)', textTransform: 'uppercase', letterSpacing: '.05em', marginBottom: 5 }}>{children}</div>;
}

function Row({ label, value, onChange, placeholder, type = 'text', mono }) {
  return (
    <div>
      <Label>{label}</Label>
      <input
        type={type}
        value={value}
        onChange={onChange}
        placeholder={placeholder}
        style={{
          width: '100%', background: 'var(--bg2)', border: '1px solid var(--border2)',
          color: 'var(--text)', padding: '8px 10px', borderRadius: 6, fontSize: 13,
          fontFamily: mono ? 'JetBrains Mono' : 'inherit',
          outline: 'none',
        }}
      />
    </div>
  );
}

function Select({ value, onChange, children }) {
  return (
    <select
      value={value}
      onChange={onChange}
      style={{
        width: '100%', background: 'var(--bg2)', border: '1px solid var(--border2)',
        color: 'var(--text)', padding: '8px 10px', borderRadius: 6, fontSize: 13,
        outline: 'none',
      }}
    >
      {children}
    </select>
  );
}

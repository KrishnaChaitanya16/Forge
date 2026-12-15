const STATE_CONFIG = {
  ACTIVE:               { color: '#22c55e', bg: 'rgba(34,197,94,.12)',   dot: true  },
  PROVISIONING:         { color: '#3b82f6', bg: 'rgba(59,130,246,.12)',  dot: true  },
  RESTORING:            { color: '#60a5fa', bg: 'rgba(96,165,250,.12)',  dot: true  },
  WARM_HIBERNATED:      { color: '#f59e0b', bg: 'rgba(245,158,11,.12)',  dot: false },
  DEEP_HIBERNATED:      { color: '#f97316', bg: 'rgba(249,115,22,.12)',  dot: false },
  TERMINATING:          { color: '#ef4444', bg: 'rgba(239,68,68,.12)',   dot: true  },
  TERMINATED:           { color: '#64748b', bg: 'rgba(100,116,139,.1)',  dot: false },
  PROVISIONING_FAILED:  { color: '#ef4444', bg: 'rgba(239,68,68,.15)',   dot: false },
  RESTORATION_FAILED:   { color: '#ef4444', bg: 'rgba(239,68,68,.15)',   dot: false },
};

export default function StateBadge({ state }) {
  const cfg = STATE_CONFIG[state] || { color: '#94a3b8', bg: 'rgba(148,163,184,.1)', dot: false };
  const label = state?.replace(/_/g, ' ') || '—';
  return (
    <span style={{
      display: 'inline-flex', alignItems: 'center', gap: 5,
      padding: '3px 9px', borderRadius: 999,
      background: cfg.bg, color: cfg.color,
      fontSize: 11, fontWeight: 600, letterSpacing: '.02em',
      border: `1px solid ${cfg.color}22`,
    }}>
      {cfg.dot && (
        <span style={{
          width: 6, height: 6, borderRadius: '50%',
          background: cfg.color,
          boxShadow: `0 0 6px ${cfg.color}`,
          animation: 'pulse 1.5s infinite',
          flexShrink: 0,
        }} />
      )}
      {label}
    </span>
  );
}

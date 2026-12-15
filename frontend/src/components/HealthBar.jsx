import { useQuery } from '@tanstack/react-query';
import { checkHealth } from '../api';

const SERVICES = [
  { name: 'API',        url: '/healthz' },
  { name: 'Gateway',    url: 'http://localhost:8090/healthz' },
  { name: 'Webhook',    url: 'http://localhost:8082/healthz' },
  { name: 'Prometheus', url: 'http://localhost:9090/-/ready' },
  { name: 'Grafana',    url: 'http://localhost:3000/api/health' },
];

function Svc({ name, url }) {
  const { data: ok, isLoading } = useQuery({
    queryKey: ['health', name],
    queryFn: () => checkHealth(url),
    refetchInterval: 10000,
    retry: false,
  });

  const color = isLoading ? '#f59e0b' : ok ? '#22c55e' : '#ef4444';
  const label = isLoading ? 'checking' : ok ? 'up' : 'down';

  return (
    <div style={{
      display: 'flex', alignItems: 'center', gap: 7,
      background: 'var(--surface)', border: '1px solid var(--border)',
      borderRadius: 7, padding: '6px 12px', fontSize: 12,
    }}>
      <span style={{
        width: 7, height: 7, borderRadius: '50%', background: color, flexShrink: 0,
        boxShadow: ok ? `0 0 7px ${color}` : 'none',
        animation: isLoading ? 'pulse 1s infinite' : 'none',
      }} />
      <span style={{ fontWeight: 500 }}>{name}</span>
      <span style={{ color: 'var(--muted)', fontSize: 11 }}>{label}</span>
    </div>
  );
}

export default function HealthBar() {
  return (
    <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
      {SERVICES.map(s => <Svc key={s.name} {...s} />)}
    </div>
  );
}

import axios from 'axios';

const client = axios.create({ baseURL: '' });

function normalize(e) {
  if (e.metadata) return e; // already Kubernetes-shaped
  return {
    metadata: { name: e.name },
    spec: {
      repository: e.repository,
      pullRequest: e.pullRequest,
      owner: e.owner,
      priority: e.priority,
      image: e.image || { repository: e.repository, tag: 'latest', port: 8080 },
    },
    status: {
      lifecycleState: e.state,
      namespaceName: e.namespace,
      lastActivityAt: e.lastActivityAt,
      drift: e.drift,
    },
  };
}

export const fetchEnvs = async () => {
  const { data } = await client.get('/api/v1/environments');
  const list = Array.isArray(data) ? data : (data.items || []);
  return list.map(normalize);
};

export const fetchEnv = async (name) => {
  const { data } = await client.get(`/api/v1/environments/${name}`);
  return data;
};

export const createEnv = async (body) => {
  const { data } = await client.post('/api/v1/environments', body);
  return data;
};

export const deleteEnv = async (name) => {
  await client.delete(`/api/v1/environments/${name}`);
};

export const checkHealth = async (url) => {
  try {
    await axios.get(url, { timeout: 2000 });
    return true;
  } catch {
    return false;
  }
};

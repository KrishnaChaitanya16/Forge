import axios from 'axios';

const client = axios.create({ baseURL: '' });

// The API returns a flat summary; the components read a Kubernetes-shaped object.
function normalize(e) {
  if (e.metadata) return e; // already Kubernetes-shaped
  return {
    metadata: { name: e.name },
    spec: {
      repository: e.repository,
      pullRequest: e.pullRequest,
      owner: e.owner,
      image: e.image,
      lifecycle: { priority: e.priority },
    },
    status: {
      lifecycleState: e.state,
      namespaceName: e.namespace,
      previewURL: e.previewURL,
      lastActivityAt: e.lastActivityAt,
      expiresAt: e.expiresAt,
      message: e.message,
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

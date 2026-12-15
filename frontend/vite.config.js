import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

export default defineConfig({
  plugins: [react()],
  server: {
    port: 3001,
    proxy: {
      '/api': { target: 'http://localhost:8085', changeOrigin: true },
      '/healthz': { target: 'http://localhost:8085', changeOrigin: true },
      // Needs: kubectl port-forward -n forge-system svc/forge-gateway 8090:80
      '/health/gateway': { target: 'http://localhost:8090', changeOrigin: true, rewrite: () => '/healthz' },
      // Needs: kubectl port-forward -n forge-system svc/forge-webhook 8092:80
      '/health/webhook': { target: 'http://localhost:8092', changeOrigin: true, rewrite: () => '/healthz' },
    },
  },
});

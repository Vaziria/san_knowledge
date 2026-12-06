import react from '@vitejs/plugin-react';
import { defineConfig } from 'vite';

// The build is embedded in the san_piano binary (../server, go:embed). File
// names are fixed rather than hashed: the server sends no-cache, and a rebuild
// overwrites the same files instead of piling up old ones. The output dir is
// not emptied, so dist/.gitkeep (which lets go:embed compile before the first
// build) survives.
export default defineConfig({
  plugins: [react()],
  base: '/',
  build: {
    outDir: '../server/dist',
    emptyOutDir: false,
    chunkSizeWarningLimit: 4000,
    rollupOptions: {
      output: {
        entryFileNames: 'assets/[name].js',
        chunkFileNames: 'assets/[name].js',
        assetFileNames: 'assets/[name][extname]',
      },
    },
  },
  // `npm run dev` serves the page with hot reload and passes /api on to a
  // running `san_piano serve`.
  server: {
    proxy: { '/api': 'http://127.0.0.1:7490' },
  },
});

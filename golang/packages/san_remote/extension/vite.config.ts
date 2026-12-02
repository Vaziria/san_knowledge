import react from '@vitejs/plugin-react';
import { defineConfig } from 'vite';

// dist/ is the unpacked extension: public/manifest.json, popup.html, the
// debug side panel and the service worker. The manifest names background.js,
// so entry names are fixed, not hashed.
export default defineConfig({
  plugins: [react()],
  base: './',
  // One copy of Connect and protobuf in the bundle. While
  // @wargasipil/connectrpc-service-worker comes from the submodule folder
  // (a file: dependency), its imports would otherwise resolve to the
  // submodule's own node_modules.
  resolve: { dedupe: ['@connectrpc/connect', '@bufbuild/protobuf'] },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    chunkSizeWarningLimit: 2000,
    rollupOptions: {
      input: {
        popup: 'popup.html',
        sidepanel: 'sidepanel.html',
        background: 'src/background/index.ts',
      },
      output: {
        entryFileNames: '[name].js',
        chunkFileNames: 'assets/[name].js',
        assetFileNames: 'assets/[name][extname]',
      },
    },
  },
});

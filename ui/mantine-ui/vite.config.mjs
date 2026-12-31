// Modified by Alertmanager NG to use the distribution version and shared UI assets.
import { readFileSync } from 'node:fs';
import path from 'node:path';

import react from '@vitejs/plugin-react';
import license from 'rollup-plugin-license';
import { defineConfig } from 'vite';
import { compression, defineAlgorithm } from 'vite-plugin-compression2';

const licenseFile = path.resolve(
  import.meta.dirname,
  'node_modules/.cache/alertmanager-third-party-licenses.txt'
);

export default defineConfig({
  base: './',
  define: {
    'import.meta.env.NG_VERSION': JSON.stringify(
      readFileSync(path.resolve(import.meta.dirname, '../../ng/VERSION'), 'utf8').trim()
    ),
  },
  // Kept in sync with `compilerOptions.paths` in tsconfig.json, which only
  // teaches tsc about these.
  resolve: {
    alias: {
      '@': path.resolve(import.meta.dirname, 'src'),
      '@test-utils': path.resolve(import.meta.dirname, 'test-utils'),
    },
  },
  build: {
    outDir: '../app/dist/mantine',
    emptyOutDir: true,
  },
  plugins: [
    react(),
    license({
      thirdParty: {
        includePrivate: false,
        output: {
          file: licenseFile,
        },
      },
    }),
    compression({
      include: [/\.(css|html|js|txt)$/],
      artifacts: () => [
        {
          src: licenseFile,
          replace: (destination) => path.join(destination, 'assets/third-party-licenses.txt'),
        },
      ],
      threshold: 0,
      deleteOriginalAssets: true,
      skipIfLargerOrEqual: false,
      algorithms: [
        defineAlgorithm('gzip', { level: 9 }),
        defineAlgorithm('brotliCompress', {
          params: { 1: 11 },
        }),
      ],
    }),
  ],
  test: {
    globals: true,
    environment: 'jsdom',
    setupFiles: './vitest.setup.mjs',
  },
  server: {
    proxy: {
      '/ng/assets': {
        target: 'http://127.0.0.1:9093',
      },
      '/api': {
        target: 'http://127.0.0.1:9093',
      },
    },
  },
});

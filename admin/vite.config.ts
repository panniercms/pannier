import tailwindcss from '@tailwindcss/vite';
import react from '@vitejs/plugin-react';
import { fileURLToPath } from 'node:url';
import { defineConfig } from 'vite-plus';

import { catalogues } from './scripts/catalogues';

const base = '/vendor/pannier/';

// The admin is built like a Laravel Go package's assets: fixed file names
// (app.js, app.css) under dist/, embedded into the Go binary and served at
// /vendor/pannier/. See admin/admin.go. The catalogues of the languages other
// than English are written beside them as locales/<tag>.json and fetched on
// demand (scripts/catalogues.ts, ADR 0036).
export default defineConfig({
    lint: {
        ignorePatterns: ['dist/**'],
        options: { denyWarnings: true, typeAware: true, typeCheck: true },
    },
    fmt: {
        printWidth: 120,
        tabWidth: 4,
        singleQuote: true,
        ignorePatterns: ['**/*.md', 'dist/**'],
    },
    base,
    plugins: [react(), tailwindcss(), catalogues(base)],
    resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
    build: {
        outDir: 'dist',
        emptyOutDir: true,
        cssCodeSplit: false,
        rolldownOptions: {
            input: 'src/app.tsx',
            output: {
                entryFileNames: 'app.js',
                assetFileNames: (asset) =>
                    asset.names.some((name) => name.endsWith('.css')) ? 'app.css' : '[name][extname]',
                codeSplitting: false,
            },
        },
    },
    server: {
        host: 'localhost',
        port: 5173,
        strictPort: true,
        origin: 'http://localhost:5173',
        cors: { origin: /^http:\/\/(localhost|127\.0\.0\.1):\d+$/ },
    },
});

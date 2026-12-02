import { defineConfig, lazyPlugins } from 'vite-plus'
import react from '@vitejs/plugin-react'

// Dev: `make web-dev` (webplug runs on :3030, Vite proxies to it). Build: output to dist/, which Go embeds.
export default defineConfig({
  fmt: {},
  lint: {"jsPlugins":[{"name":"vite-plus","specifier":"vite-plus/oxlint-plugin"}],"rules":{"vite-plus/prefer-vite-plus-imports":"error"},"options":{"typeAware":true,"typeCheck":true}},
  plugins: lazyPlugins(() => [react()]),
  server: { proxy: { '/v1': 'http://127.0.0.1:3030' } },
  build: { outDir: 'dist', emptyOutDir: true },
})

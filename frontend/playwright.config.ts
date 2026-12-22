import { defineConfig } from '@playwright/test';

// UI-level E2E: the API journey lives in scripts/e2e-journey.sh (CI).
// This spec drives the React shell against a running stack:
//   central :8080 + `pnpm dev` (vite proxy /api -> :8080).
export default defineConfig({
  testDir: '../tests/e2e',
  timeout: 30_000,
  use: {
    baseURL: process.env.VESPER_E2E_BASE_URL ?? 'http://localhost:5173',
  },
});